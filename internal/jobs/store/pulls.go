package jobstore

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
)

// JobsWithOpenPRs lists the jobs whose pull request was open when
// Jidoka last looked, including failed and cancelled jobs whose pull
// request has not yet merged or closed. Once it merges or closes, the job
// leaves this list.
func (s *Store) JobsWithOpenPRs(ctx context.Context) ([]Job, error) {
	return toJobs(s.pool.ListOpenPRJobs(ctx, sqlitedb.ListOpenPRJobsParams{
		PrReady: string(jobs.PRReady), Failed: string(jobs.Failed), Cancelled: string(jobs.Cancelled), PrOpen: string(jobs.PROpen),
	}))
}

// HasOpenPR reports whether JobsWithOpenPRs lists the job: it is pr_ready,
// failed or cancelled, and its pull request was open when Jidoka last looked.
func (t Job) HasOpenPR() bool {
	switch t.State {
	case jobs.PRReady, jobs.Failed, jobs.Cancelled:
		return t.PRNumber > 0 && (t.PRState == "" || t.PRState == jobs.PROpen)
	}
	return false
}

// LiveJobs lists the IDs of the jobs an orchestrator still moves: those
// working, those waiting at a gate, and those JobsWithOpenPRs lists.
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

// PRUpdate is what GitHub says about a job's pull request.
type PRUpdate struct {
	Number int
	State  jobs.PRState
	// At is when the pull request merged or closed, or now while it is open.
	At time.Time
	// OpenedAt is when the pull request was opened. Zero means GitHub did not say.
	OpenedAt time.Time
	// Reviews, when set, are the people's reviews. Jidoka reads them once,
	// when the pull request merges.
	Reviews *jobs.Reviews
	// Triggers, when set on a jobs.PRMerged update for a non-cancelled job, are
	// persisted in the same transaction for durable child-job creation.
	Triggers []Trigger
}

// SetPRState records what GitHub says about a job's pull request. listed is
// the job as JobsWithOpenPRs returned it. For a pr_ready job, a merged or
// closed pull request ends the job as done. For a failed job, a merged pull
// request transitions the job to done, while a closed pull request keeps it
// failed and marks pr_state closed. For a cancelled job, a merged or closed
// pull request updates pr_state (and merged_at/reviews if merged) while
// keeping the job cancelled. A job that has changed since it was listed, such
// as one cancelled or run again meanwhile, is left alone: every new pull
// request result sets pr_state_at, so it marks the generation.
//
// It returns the job as it now stands, and false when the job had changed,
// so the caller acts on nothing it listed. The job returned carries any new
// pr_state_at, so a later SetShipping matches it.
func (s *Store) SetPRState(ctx context.Context, listed Job, update PRUpdate) (Job, bool, error) {
	event := jobs.PRSeen{
		Listed: listed.Generation(), Number: update.Number, State: update.State, At: update.At, OpenedAt: update.OpenedAt,
		Reviews: update.Reviews, MergeTriggers: len(update.Triggers) > 0,
	}
	return s.watch(ctx, listed.ID, event, linked{onMerge: update.Triggers}, true)
}

// watch records what jobs.Decide makes of an event from the pull request
// watcher. It returns the job as it now stands, and false when the job could
// not take the event, as when it changed since it was listed. With
// unchanged, an event that changes nothing still counts as taken.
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

// Shipped is what one look at a job's waiting pull request changed.
type Shipped struct {
	// Shipping is what to keep for the next look, or empty when the wait is
	// over.
	Shipping string
	// Merged ends the job done, with its pull request merged at At.
	Merged bool
	// Failed ends the job failed, because a check failed.
	Failed bool
	At     time.Time
	// Message, when set, tells the person what happened.
	Message string
	// Reviews, when set, are the people's reviews of a pull request that merged.
	Reviews *jobs.Reviews
	// Triggers, when set on a Merged update, are persisted in the same
	// transaction for durable child-job creation.
	Triggers []Trigger
}

// SetShipping records a look at the pull request of a job that waits for its
// checks. listed is the job as JobsWithOpenPRs returned it. A job that has
// changed since, such as one that ran again meanwhile, is left alone, as in
// SetPRState. It returns the updated job and true if the job changed.
func (s *Store) SetShipping(ctx context.Context, listed Job, shipped Shipped) (Job, bool, error) {
	event := jobs.ChecksSeen{
		Listed: listed.Generation(), Watch: shipped.Shipping, Merged: shipped.Merged, Failed: shipped.Failed, At: shipped.At,
		Message: shipped.Message, Reviews: shipped.Reviews, MergeTriggers: len(shipped.Triggers) > 0,
	}
	return s.watch(ctx, listed.ID, event, linked{onMerge: shipped.Triggers}, false)
}

// RecordMerge records that by, acting for the team member user, merged the
// job's pull request, number, from Jidoka at head, and comments on the pull
// request that they did. It moves nothing: the job moves when Jidoka sees the
// merge, as after a merge on the forge. It returns jobs.ErrNotItsPR when the job's pull request is another.
func (s *Store) RecordMerge(ctx context.Context, jobID, by, user string, number int, head string) (Job, error) {
	event := jobs.Merged{By: strings.TrimSpace(by), User: user, Number: number, Head: head}
	return s.applyLocked(ctx, jobID, s.now(), func(transaction, Job) (jobs.Event, error) { return event, nil })
}

// StewardRequeueRequest describes an automatic PR Steward requeue after a
// failing CI check or merge conflict.
type StewardRequeueRequest struct {
	// Retry is how often, and after how long, PR Steward runs the job again.
	Retry jobs.RetryPolicy
	// Prompt is the system timeline and follow-up instructions entry added as
	// EntryCI so the next run sees what failed and how to fix it.
	Prompt string
}

// StewardRequeue clears a waiting pull request's shipping watch, increments
// its persisted steward_retries count, appends the steward timeline/prompt
// entry, and returns the job to working on the same branch, to run once
// request.Retry's backoff has passed, without recording a human touch
// (jobs.TouchRerun). It returns false without modifying the job when the job
// has changed since listed, already has an active run, has retried as often as
// request.Retry allows, or another job for the same schedule is currently working.
func (s *Store) StewardRequeue(ctx context.Context, listed Job, request StewardRequeueRequest) (Job, bool, error) {
	var current Job
	var requeued bool
	err := s.inTx(ctx, func(tx transaction) error {
		job, err := loadJobForUpdate(ctx, tx, listed.ID)
		if err != nil {
			return err
		}
		event := jobs.StewardRequeue{Listed: listed.Generation(), Retry: request.Retry, Prompt: request.Prompt}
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

// ActOnPRComments records comments on listed's pull request and does what they
// ask. It fills in whether the job is busy. It returns false, with the job
// unchanged and the comments still to be read, when the job has changed since
// listed, and jobs.ErrStillWorking or jobs.ErrIssueTaken when it cannot run
// again yet.
func (s *Store) ActOnPRComments(ctx context.Context, listed Job, event jobs.PRComments) (Job, bool, error) {
	event.Listed = listed.Generation()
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

// StillShipping reports whether listed is still waiting to ship on the same
// pull request generation. It lets the control plane re-check right before a
// GitHub merge or branch update, so a job cancelled or rerun while checks were
// fetched is not mutated on GitHub.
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
		ok = job.State == jobs.PRReady && job.Shipping != "" && sameTime(job.PRStateAt, listed.PRStateAt)
		return nil
	})
	return ok, err
}

func sameTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(*b)
}
