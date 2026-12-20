package jobstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	eventsv1 "github.com/LeonBerner/jidoka/api/events/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/harness"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
)

// SourceKey makes a NewJob idempotent.
type NewJob struct {
	Source string
	// Origin is where the job came from, such as web or linear. Empty works
	// it out from Source and SourceKey.
	Origin string
	// SourceURL links to the original issue or message. Anything but an http
	// or https URL is dropped.
	SourceURL   string
	Repo        string
	BaseBranch  string
	IssueNumber int
	Title       string
	Body        string
	Agent       string
	harness.Override
	RunsOn      []string
	Vars        map[string]string
	ParentJobID string
	MergeSHA    string
	CreatedBy   string
	// ActsFor is who the job acts for. CreatedBy only names them.
	ActsFor   jobs.ActsFor
	SourceKey string
	// Snapshot, when set, is the factory snapshot every run of the job is
	// queued with, and BaseSHA the commit every run starts from. An eval job
	// has both, and no other job has either.
	Snapshot Snapshot
	BaseSHA  string
	// ReplayOf is the job an eval job replays, and Trial which of its eval's
	// replays of that job it is, from 1.
	ReplayOf string
	Trial    int
	// Later are the linked jobs the job starts when its pull request opens or
	// merges.
	Later Later
	// Budget is the job's budget in place of its pipeline's, unit by unit,
	// such as the one its automation sets. Nil leaves the pipeline's.
	Budget *jobs.Budget
}

func jobForSourceKey(ctx context.Context, q queries, key string) (Job, error) {
	id, err := q.GetKeyedEntryJob(ctx, key)
	if errors.Is(err, sql.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	if err != nil {
		return Job{}, err
	}
	return loadJob(ctx, q, id)
}

func findExistingJob(ctx context.Context, q queries, request NewJob) (Job, error) {
	existing, err := jobForSourceKey(ctx, q, request.SourceKey)
	if err == nil || !errors.Is(err, ErrNotFound) {
		return existing, err
	}
	if request.IssueNumber != 0 {
		existing, err = toJob(q.FindActiveIssueJob(ctx, sqlitedb.FindActiveIssueJobParams{Repo: request.Repo, IssueNumber: int64(request.IssueNumber)}))
		if err == nil || !errors.Is(err, ErrNotFound) {
			return existing, err
		}
	}
	if strings.HasPrefix(request.Source, sourceSchedulePrefix) {
		// An automation runs one job at a time. An open pull request does not hold
		// the schedule.
		existing, err = toJob(q.FindActiveScheduleJob(ctx, sqlitedb.FindActiveScheduleJobParams{Source: request.Source, Working: string(jobs.Working), Waiting: string(jobs.Waiting)}))
		if err == nil || !errors.Is(err, ErrNotFound) {
			return existing, err
		}
	}
	return Job{}, ErrNotFound
}

// CreateJob returns the existing job for a repeated source key or for an
// issue that already has an active job. The bool reports whether it created one.
func (s *Store) CreateJob(ctx context.Context, request NewJob) (Job, bool, error) {
	if request.Source == "" || request.Repo == "" || request.Body == "" || request.Agent == "" || request.SourceKey == "" {
		return Job{}, false, errors.New("source, repo, body, agent and source key are required")
	}
	if err := runnerv1.ValidateBaseBranch(request.BaseBranch); err != nil {
		return Job{}, false, err
	}
	if err := runnerv1.ValidateBaseSHA(request.BaseSHA); err != nil {
		return Job{}, false, err
	}
	eval := request.Source == OriginEval
	if eval != (request.Snapshot != nil) || eval != (request.BaseSHA != "") || eval != (request.ReplayOf != "") || eval != (request.Trial > 0) {
		return Job{}, false, errors.New("an eval job, and only an eval job, replays a job as a trial from 1 and keeps a factory snapshot and a base commit")
	}
	if eval && request.IssueNumber != 0 {
		return Job{}, false, errors.New("an eval job has no issue to post on")
	}
	runsOn, err := config.NormalizeLabels(request.RunsOn)
	if err != nil {
		return Job{}, false, fmt.Errorf("runs_on: %w", err)
	}
	encodedVars, err := encodeVars(request.Vars)
	if err != nil {
		return Job{}, false, err
	}
	if eval && !request.Later.IsZero() {
		return Job{}, false, errors.New("an eval job starts no linked job")
	}
	encodedLater, err := encodeLater(request.Later)
	if err != nil {
		return Job{}, false, err
	}
	id, err := randomHex(8)
	if err != nil {
		return Job{}, false, err
	}
	id = "j_" + id
	traceID := ""
	if s.tracing {
		if traceID, err = randomHex(16); err != nil {
			return Job{}, false, err
		}
	}
	var job Job
	created := false
	err = s.inTx(ctx, func(tx transaction) error {
		existing, err := findExistingJob(ctx, tx, request)
		if err == nil {
			job = existing
			return nil
		}
		if !errors.Is(err, ErrNotFound) {
			return err
		}
		now := s.now()
		origin := request.Origin
		if origin == "" {
			origin = originOf(request.Source, request.SourceKey)
		}
		budget, err := encodeOptional(request.Budget)
		if err != nil {
			return err
		}
		snapshot := ""
		if request.Snapshot != nil {
			// Stored or marked as used in this transaction, so a prune cannot delete it
			// before the job that keeps it exists.
			if err = request.Snapshot.Keep(ctx, tx.Tx); err != nil {
				return err
			}
			snapshot = request.Snapshot.Hash()
		}
		if err = tx.InsertJob(ctx, sqlitedb.InsertJobParams{
			ID:              id,
			Source:          request.Source,
			Origin:          origin,
			SourceUrl:       SourceURL(request.SourceURL),
			Repo:            request.Repo,
			BaseBranch:      request.BaseBranch,
			IssueNumber:     nullInt(request.IssueNumber),
			Title:           request.Title,
			State:           string(jobs.Working),
			Agent:           request.Agent,
			Harness:         request.Harness,
			Model:           request.Model,
			Effort:          request.Effort,
			Advisor:         request.Advisor,
			RunsOn:          strings.Join(runsOn, ","),
			Vars:            encodedVars,
			ParentJobID:     request.ParentJobID,
			MergeSha:        request.MergeSHA,
			TraceID:         traceID,
			FactorySnapshot: snapshot,
			BaseSha:         request.BaseSHA,
			ReplayOf:        request.ReplayOf,
			Trial:           int64(request.Trial),
			CreatedBy:       request.CreatedBy,
			ActsFor:         string(request.ActsFor),
			LaterJobs:       encodedLater,
			Budget:          budget,
			CreatedAt:       database.Stamp(now),
		}); err != nil {
			return err
		}
		if err = insertEntry(ctx, tx, id, EntryRequest, request.CreatedBy, request.Body, request.SourceKey, now); err != nil {
			return err
		}
		greeting := "Working on this as job " + id + "."
		if request.IssueNumber != 0 {
			if err = insertEntry(ctx, tx, id, EntryMessage, authorJidoka, greeting, "", now); err != nil {
				return err
			}
		}
		// The job is new, so no other transaction can append to it yet.
		if err = appendEvent(ctx, tx, id, createdActor(request.CreatedBy), eventsv1.Created{
			Move:   eventsv1.Move{To: string(jobs.Working)},
			Source: request.Source, Origin: origin, Repo: request.Repo, BaseBranch: request.BaseBranch,
			IssueNumber: request.IssueNumber, ParentJobID: request.ParentJobID, ActsFor: string(request.ActsFor),
			FactorySnapshot: snapshot, BaseSHA: request.BaseSHA, ReplayOf: request.ReplayOf, Trial: request.Trial,
			Budget: createdBudget(request.Budget),
		}, now); err != nil {
			return err
		}
		// A job from a tracker tells its issue that it started. A job that runs again does
		// it through jobs.Decide, so creation, which is not an event Decide takes, does it here.
		var owed []outbound
		if request.IssueNumber != 0 {
			owed = append(owed, outbound{kind: DeliverMessage, payload: IssueMessage{Repo: request.Repo, Number: request.IssueNumber, Body: greeting}})
		}
		started, err := trackerMessage(ctx, tx, Job{ID: id, Source: request.Source, Origin: origin, Repo: request.Repo}, jobs.MilestoneStarted, 0, "")
		if err != nil {
			return err
		}
		if started != nil {
			owed = append(owed, outbound{kind: DeliverTracker, payload: started})
		}
		if err = writeOutbox(ctx, tx, id, owed, now); err != nil {
			return err
		}
		created = true
		job, err = loadJob(ctx, tx, id)
		return err
	})
	if err != nil && database.IsUniqueViolation(err) {
		if existing, lookupErr := findExistingJob(ctx, s.pool, request); lookupErr == nil {
			return existing, false, nil
		}
	}
	return job, created, err
}

func hasOtherWorkingScheduleJob(ctx context.Context, q queries, job Job) (bool, error) {
	if !job.Automation {
		return false, nil
	}
	otherWorking, err := q.CountOtherScheduleJobs(ctx, sqlitedb.CountOtherScheduleJobsParams{
		Source: job.Source, Working: string(jobs.Working), Waiting: string(jobs.Waiting), ID: job.ID,
	})
	return otherWorking > 0, err
}

// busy reports whether a run of the job, or another job of its
// automation, is active, so the job cannot run again yet.
func (s *Store) busy(ctx context.Context, tx transaction, job Job) (bool, error) {
	if otherWorking, err := hasOtherWorkingScheduleJob(ctx, tx, job); err != nil || otherWorking {
		return otherWorking, err
	}
	active, err := s.runs.ActiveCount(ctx, tx.Tx, job.ID)
	return active > 0, err
}

// checkIssueFree returns jobs.ErrIssueTaken, naming the job, when another job
// holds the job's issue. The index allows one job in an active state per
// issue, so the job could not move to working beside it. It reads the same
// states as the index, through FindActiveIssueJob.
func checkIssueFree(ctx context.Context, q queries, job Job) error {
	if job.IssueNumber == 0 {
		return nil
	}
	holder, err := toJob(q.FindActiveIssueJob(ctx, sqlitedb.FindActiveIssueJobParams{Repo: job.Repo, IssueNumber: int64(job.IssueNumber)}))
	if errors.Is(err, ErrNotFound) || (err == nil && holder.ID == job.ID) {
		return nil
	}
	if err != nil {
		return err
	}
	return &jobs.IssueTakenError{JobID: holder.ID, Repo: holder.Repo, IssueNumber: holder.IssueNumber}
}

// issueTaken turns the index's refusal into jobs.ErrIssueTaken naming the
// job that holds the issue, which it looks up after the write rolled back.
func (s *Store) issueTaken(ctx context.Context, jobID string) error {
	job, err := s.Job(ctx, jobID)
	if err != nil {
		return err
	}
	if err := checkIssueFree(ctx, s.pool, job); err != nil {
		return err
	}
	return jobs.ErrIssueTaken
}

func (s *Store) JobBySourceKey(ctx context.Context, key string) (Job, error) {
	return jobForSourceKey(ctx, s.pool, key)
}

func (s *Store) LatestJobBySource(ctx context.Context, source string) (Job, error) {
	return toJob(s.pool.GetLatestSourceJob(ctx, source))
}

// The number is an issue's or a pull request's.
func (s *Store) ActiveJobFor(ctx context.Context, repo string, number int) (Job, error) {
	return toJob(s.pool.GetActiveNumberJob(ctx, sqlitedb.GetActiveNumberJobParams{
		Repo: repo, Number: int64(number), Working: string(jobs.Working), Waiting: string(jobs.Waiting), PrReady: string(jobs.PRReady),
	}))
}

func createdBudget(budget *jobs.Budget) *eventsv1.Budget {
	if budget == nil {
		return nil
	}
	return &eventsv1.Budget{Tokens: budget.Tokens, USD: budget.USD}
}
