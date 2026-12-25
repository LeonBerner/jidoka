package jobstore

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
)

// JobsWithOpenPRs includes failed and cancelled jobs.
func (s *Store) JobsWithOpenPRs(ctx context.Context) ([]Job, error) {
	return toJobs(s.pool.ListOpenPRJobs(ctx, sqlitedb.ListOpenPRJobsParams{
		PrReady: string(jobs.PRReady), Failed: string(jobs.Failed), Cancelled: string(jobs.Cancelled), PrOpen: string(jobs.PROpen),
	}))
}

func (t Job) HasOpenPR() bool {
	switch t.State {
	case jobs.PRReady, jobs.Failed, jobs.Cancelled:
		return t.PRNumber > 0 && (t.PRState == "" || t.PRState == jobs.PROpen)
	}
	return false
}

func (s *Store) LiveJobs(ctx context.Context) ([]string, error) {
	var live []Job
	for _, state := range []jobs.State{jobs.Working, jobs.Waiting} {
		listed, err := toJobs(s.pool.ListJobsInState(ctx, string(state)))
		if err != nil {
			return nil, err
		}
		live = append(live, listed...)
	}
	open, err := s.JobsWithOpenPRs(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(live)+len(open))
	for _, job := range append(live, open...) {
		ids = append(ids, job.ID)
	}
	return ids, nil
}

type PRUpdate struct {
	Number        int
	State         jobs.PRState
	At            time.Time
	OpenedAt      time.Time
	Reviews       *jobs.Reviews
	PeopleCommits *int
	Triggers      []Trigger
}

// SetPRState leaves alone a job that changed since it was listed. The job it
// returns carries any new pr_state_at, so a later SetShipping matches it.
func (s *Store) SetPRState(ctx context.Context, listed Job, update PRUpdate) (Job, bool, error) {
	event := jobs.PRSeen{
		Listed: listed.Generation(), Number: update.Number, State: update.State, At: update.At, OpenedAt: update.OpenedAt,
		Reviews: update.Reviews, PeopleCommits: update.PeopleCommits, MergeTriggers: len(update.Triggers) > 0,
	}
	return s.watch(ctx, listed.ID, event, linked{onMerge: update.Triggers}, true)
}

// With unchanged, watch counts an event that changes nothing as taken.
func (s *Store) watch(ctx context.Context, jobID string, event jobs.Event, with linked, unchanged bool) (Job, bool, error) {
	var current Job
	var taken bool
	err := s.inTx(ctx, func(tx transaction) error {
		job, err := loadJobForUpdate(ctx, tx, jobID)
		if err != nil {
			return err
		}
		current, err = s.decide(ctx, tx, job, event, with, s.now())
		var illegal *jobs.IllegalError
		if errors.As(err, &illegal) {
			current, taken = job, unchanged && errors.Is(err, jobs.ErrNoChange)
			return nil
		}
		taken = err == nil
		return err
	})
	if err != nil {
		return Job{}, false, err
	}
	return current, taken, nil
}

type Shipped struct {
	Shipping string
	Merged   bool
	Failed   bool
	At       time.Time
	Message  string
	Reviews  *jobs.Reviews
	Triggers []Trigger
	// Awaits, with the job's own Shipping, says the checks passed and the
	// merge waits for that job to merge.
	Awaits string
}

func (s *Store) SetShipping(ctx context.Context, listed Job, shipped Shipped) (Job, bool, error) {
	event := jobs.ChecksSeen{
		Listed: listed.Generation(), Watch: shipped.Shipping, Merged: shipped.Merged, Failed: shipped.Failed, At: shipped.At,
		Message: shipped.Message, Reviews: shipped.Reviews, MergeTriggers: len(shipped.Triggers) > 0, Awaits: shipped.Awaits,
	}
	return s.watch(ctx, listed.ID, event, linked{onMerge: shipped.Triggers}, false)
}

// RecordMerge moves nothing: the job moves when Jidoka sees the merge, as after
// a merge on the forge.
func (s *Store) RecordMerge(ctx context.Context, jobID, by, user, login string, number int, head string) (Job, error) {
	event := jobs.Merged{By: strings.TrimSpace(by), User: user, Login: login, Number: number, Head: head}
	return s.applyLocked(ctx, jobID, s.now(), func(transaction, Job) (jobs.Event, error) { return event, nil })
}

// RecordMergeSent keeps a person's merge on the job before it goes to the
// forge.
func (s *Store) RecordMergeSent(ctx context.Context, jobID, by, user, login string, number int, head string) (Job, error) {
	event := jobs.MergeSent{By: strings.TrimSpace(by), User: user, Login: login, Number: number, Head: head}
	return s.applyLocked(ctx, jobID, s.now(), func(transaction, Job) (jobs.Event, error) { return event, nil })
}

type StewardRequeueRequest struct {
	Retry  jobs.RetryPolicy
	Prompt string
	Check  *jobs.FixingCheck
}

// StewardRequeue records no human touch.
func (s *Store) StewardRequeue(ctx context.Context, listed Job, request StewardRequeueRequest) (Job, bool, error) {
	var current Job
	var requeued bool
	err := s.inTx(ctx, func(tx transaction) error {
		job, err := loadJobForUpdate(ctx, tx, listed.ID)
		if err != nil {
			return err
		}
		event := jobs.StewardRequeue{Listed: listed.Generation(), Retry: request.Retry, Prompt: request.Prompt, Check: request.Check}
		if event.Busy, err = s.busy(ctx, tx, job); err != nil {
			return err
		}
		current, err = s.decide(ctx, tx, job, event, linked{}, s.now())
		var illegal *jobs.IllegalError
		if errors.As(err, &illegal) {
			current = job
			return nil
		}
		requeued = err == nil
		return err
	})
	if err != nil {
		if isScheduleActiveUniqueViolation(err) {
			current, loadErr := s.Job(ctx, listed.ID)
			if loadErr != nil {
				return Job{}, false, nil
			}
			return current, false, nil
		}
		return Job{}, false, err
	}
	return current, requeued, nil
}

// When ActOnPRComments returns false, the comments stay to be read.
func (s *Store) ActOnPRComments(ctx context.Context, listed Job, batch jobs.CommentBatch) (Job, bool, error) {
	event := jobs.PRComments{Listed: listed.Generation(), CommentBatch: batch}
	job, err := s.applyLocked(ctx, listed.ID, s.now(), func(tx transaction, job Job) (jobs.Event, error) {
		if event.Act == jobs.PRStop {
			return event, nil
		}
		if err := checkIssueFree(ctx, tx, job); err != nil {
			return nil, err
		}
		var err error
		event.Busy, err = s.busy(ctx, tx, job)
		return event, err
	})
	switch {
	case err == nil:
		return job, true, nil
	case errors.Is(err, jobs.ErrStale) || errors.Is(err, jobs.ErrNoChange):
		return listed, false, nil
	case isScheduleActiveUniqueViolation(err):
		return listed, false, jobs.ErrStillWorking
	case isIssueActiveUniqueViolation(err):
		return listed, false, s.issueTaken(ctx, listed.ID)
	}
	return listed, false, err
}

// The control plane calls StillShipping right before a merge or a branch
// update. So the forge does not change a job that was cancelled or run again
// while the checks were fetched.
func (s *Store) StillShipping(ctx context.Context, listed Job) (bool, error) {
	var ok bool
	err := s.inTx(ctx, func(tx transaction) error {
		job, err := loadJob(ctx, tx, listed.ID)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				return nil
			}
			return err
		}
		ok = job.State == jobs.PRReady && job.Shipping != "" && job.SamePRState(listed)
		return nil
	})
	return ok, err
}

// SamePRState says that the pull request state of both jobs dates from the same
// time.
func (j Job) SamePRState(other Job) bool {
	if j.PRStateAt == nil || other.PRStateAt == nil {
		return j.PRStateAt == nil && other.PRStateAt == nil
	}
	return j.PRStateAt.Equal(*other.PRStateAt)
}

// JobsOfPRs finds the jobs of a repository, named in any case, that recorded one
// of the pull requests. A job that ran again and opened another pull request
// also counts for its last merged or closed one. The oldest job comes first.
func (s *Store) JobsOfPRs(ctx context.Context, repo string, numbers []int) ([]Job, error) {
	if len(numbers) == 0 {
		return nil, nil
	}
	array, err := json.Marshal(numbers)
	if err != nil {
		return nil, err
	}
	return toJobs(s.pool.ListPRJobs(ctx, sqlitedb.ListPRJobsParams{Repo: repo, Numbers: string(array)}))
}
