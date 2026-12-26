package jobstore

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/jobs/record"
	"github.com/LeonBerner/tsune/internal/jobs/store/internal/sqlitedb"
	"github.com/LeonBerner/tsune/internal/runs"
)

// LatestCheckpoint returns jobs.ErrNoCheckpoint when no new run can resume
// from the job's latest run.
func (s *Store) LatestCheckpoint(ctx context.Context, jobID string) (string, *runnerv1.Checkpoint, error) {
	latest, ok, err := latestCheckpoint(ctx, s.pool, jobID)
	if err != nil {
		return "", nil, err
	}
	if !ok {
		return "", nil, jobs.ErrNoCheckpoint
	}
	return latest.RunID, latest.Checkpoint, nil
}

// AwaitsRun reads the job and its runs in one snapshot.
func (s *Store) AwaitsRun(ctx context.Context, jobID string) (bool, error) {
	awaits := false
	err := s.inTxReadOnly(ctx, func(tx transaction) error {
		job, err := loadJob(ctx, tx, jobID)
		if err != nil || job.State != jobs.Working {
			return err
		}
		active, err := countActiveRuns(ctx, tx, jobID)
		awaits = active == 0
		return err
	})
	return awaits, err
}

// QueueRun asks Job.MayQueueRun in the same transaction, so a job that was
// cancelled or got its run a moment ago gets none. The same transaction stores the
// snapshot, or marks it as used, so a prune can never delete it from under the
// run.
func (s *Store) QueueRun(ctx context.Context, jobID, harness string, snapshot record.Snapshot, queueTimeout time.Duration) (record.Run, error) {
	var run record.Run
	err := s.inTx(ctx, func(tx transaction) error {
		job, err := loadJobForUpdate(ctx, tx, jobID)
		if err != nil {
			return err
		}
		now := s.now()
		if err := mayQueueRun(ctx, tx, job, now); err != nil {
			return err
		}
		hash, err := keep(ctx, tx, snapshot)
		if err != nil {
			return err
		}
		run, err = enqueueRun(ctx, tx, newRun{
			JobID:           jobID,
			Harness:         harness,
			ResumeFromStep:  job.ResumeFromStep,
			CheckpointRunID: job.ResumeCheckpointRun,
			FactorySnapshot: hash,
			Head:            job.MergeGateHead,
			QueueTimeout:    queueTimeout,
		}, now)
		if err == nil {
			tx.changed(jobID, run.ID)
		}
		return err
	})
	return run, err
}

// claimPage is a variable so that a test can page through a short queue.
var claimPage = 50

func (s *Store) ClaimRun(ctx context.Context, runner string, harnesses []string, leaseUntil time.Time, accept func(record.Run, record.Job) bool, caps record.ProjectCaps) (*record.Claim, error) {
	claims, err := s.ClaimRuns(ctx, runner, harnesses, leaseUntil, accept, caps, 1)
	if err != nil || len(claims) == 0 {
		return nil, err
	}
	return &claims[0], nil
}

// ClaimRuns can return fewer than most runs while more are queued, so the
// caller asks again for the rest.
//
// A claim counts the places of at most one project, under a lock on its jobs.
// So two claims at once never both take a project's last place, and never wait
// for each other. A claim locks only the jobs that no other transaction holds,
// so no claim waits behind another.
func (s *Store) ClaimRuns(ctx context.Context, runner string, harnesses []string, leaseUntil time.Time, accept func(record.Run, record.Job) bool, caps record.ProjectCaps, most int) ([]record.Claim, error) {
	if len(harnesses) == 0 || most < 1 {
		return nil, nil
	}
	// Page through the queue, so runs this runner cannot take never hide a
	// run it can behind them.
	for offset := 0; ; {
		queued, err := s.queuedRuns(ctx, harnesses, claimPage, offset)
		if err != nil {
			return nil, err
		}
		offset += claimPage
		candidates, err := s.accepted(ctx, queued, accept)
		if err != nil {
			return nil, err
		}
		claims, err := s.claim(ctx, candidates, runner, leaseUntil, caps, most)
		switch {
		case errors.Is(err, errAllHeld):
		case errors.Is(err, errContended):
			offset = 0
			continue
		default:
			return claims, err
		}
		if len(queued) < claimPage {
			return nil, nil
		}
	}
}

type candidate struct {
	run record.Run
	job record.Job
}

func (s *Store) accepted(ctx context.Context, queued []record.Run, accept func(record.Run, record.Job) bool) ([]candidate, error) {
	if len(queued) == 0 {
		return nil, nil
	}
	ids := make([]string, len(queued))
	for i, run := range queued {
		ids[i] = run.JobID
	}
	found, err := toJobs(s.pool.ListJobsByID(ctx, names(ids)))
	if err != nil {
		return nil, err
	}
	byID := make(map[string]record.Job, len(found))
	for _, job := range found {
		byID[job.ID] = job
	}
	var allowed []candidate
	for _, run := range queued {
		if job, ok := byID[run.JobID]; ok && (accept == nil || accept(run, job)) {
			allowed = append(allowed, candidate{run: run, job: job})
		}
	}
	return allowed, nil
}

var (
	errAllHeld   = errors.New("every job held by another transaction")
	errContended = errors.New("claim contended")
)

func (s *Store) claim(ctx context.Context, candidates []candidate, runner string, leaseUntil time.Time, caps record.ProjectCaps, most int) ([]record.Claim, error) {
	var claims []record.Claim
	err := s.inTx(ctx, func(tx transaction) error {
		claims = nil
		left := slices.Clone(candidates)
		counted, contended := "", false
		for len(claims) < most && len(left) > 0 {
			ids := make([]string, len(left))
			for i, c := range left {
				ids[i] = c.run.JobID
			}
			// Global lock order: jobs FOR UPDATE, then the project's places, then runs.
			// Locking a job never waits, so a batch may lock one after a run.
			locked, err := toJob(tx.LockJobToClaim(ctx, names(ids)))
			if errors.Is(err, record.ErrNotFound) {
				break
			}
			if err != nil {
				return err
			}
			index := slices.Index(ids, locked.ID)
			run := left[index].run
			left = slices.Delete(left, index, index+1)
			if _, capped := caps.Of(locked.Repo); capped && !locked.HoldsPlace {
				if counted != "" && !strings.EqualFold(counted, locked.Repo) {
					continue
				}
				err := makeRoom(ctx, tx, locked, caps)
				var full projectFull
				if errors.As(err, &full) {
					left = slices.DeleteFunc(left, func(c candidate) bool {
						return !c.job.HoldsPlace && strings.EqualFold(c.job.Repo, full.repo)
					})
					continue
				}
				if err != nil {
					return err
				}
				counted = locked.Repo
			}
			claim, err := s.claimOne(ctx, tx, locked, run, runner, leaseUntil)
			if errors.Is(err, errContended) {
				contended = true
				continue
			}
			if err != nil {
				return err
			}
			claims = append(claims, claim)
		}
		switch {
		case len(claims) > 0:
			return nil
		case contended:
			return errContended
		}
		return errAllHeld
	})
	return claims, err
}

func (s *Store) claimOne(ctx context.Context, tx transaction, locked record.Job, candidate record.Run, runner string, leaseUntil time.Time) (record.Claim, error) {
	now := s.now()
	if err := claimQueuedRun(ctx, tx, candidate.ID, runner, leaseUntil, now); err != nil {
		return record.Claim{}, err
	}
	tx.changed(candidate.JobID, candidate.ID)
	// The job moves from queued to running, so it changed, and it takes one
	// of its project's places. A job that is no longer working did not
	// change, and still hands over the run.
	job, err := s.decide(ctx, tx, locked, jobs.RunStarted{Run: candidate.ID}, linked{}, now)
	var illegal *jobs.IllegalError
	if err != nil && !errors.As(err, &illegal) {
		return record.Claim{}, err
	}
	// A merge gate run reads no log, so a reply that waits stays unread.
	if candidate.Kind == record.KindAgent && candidate.Head == "" {
		if err = tx.MarkInputRead(ctx, sqlitedb.MarkInputReadParams{
			Run: some(candidate.ID), JobID: candidate.JobID, Request: record.EntryRequest, Comment: record.EntryComment, Review: record.EntryReview, Ci: record.EntryCI,
		}); err != nil {
			return record.Claim{}, err
		}
	}
	run, err := getRun(ctx, tx, candidate.ID)
	if err != nil {
		return record.Claim{}, err
	}
	entries, err := loadEntries(ctx, tx, candidate.JobID)
	if err != nil {
		return record.Claim{}, err
	}
	return record.Claim{Run: run, Job: job, Entries: entries}, nil
}

func lockJobOf(ctx context.Context, tx transaction, runID string) (record.Job, error) {
	jobID, err := jobOfRun(ctx, tx, runID)
	if err != nil {
		return record.Job{}, err
	}
	return loadJobForUpdate(ctx, tx, jobID)
}

// Global lock order: jobs FOR UPDATE -> runs FOR UPDATE.
func lockJobAndRun(ctx context.Context, tx transaction, runID string) (record.Job, runs.Run, error) {
	job, err := lockJobOf(ctx, tx, runID)
	if err != nil {
		return record.Job{}, runs.Run{}, err
	}
	run, err := lockRunning(ctx, tx, runID)
	return job, run, err
}

// TimeOutQueue takes the job's row first, as a claim does. So a run claimed a
// moment before its timeout passed runs on, and TimeOutQueue returns
// ErrNotQueued.
func (s *Store) TimeOutQueue(ctx context.Context, runID string, waited time.Duration, reason string, now time.Time) (record.Job, error) {
	var updated record.Job
	err := s.inTx(ctx, func(tx transaction) error {
		job, err := lockJobOf(ctx, tx, runID)
		if err != nil {
			return err
		}
		if err = timeOutRun(ctx, tx, runID, now); err != nil {
			return err
		}
		tx.changed(job.ID, runID)
		updated, err = s.decide(ctx, tx, job, jobs.QueueTimedOut{Run: runID, Timeout: waited, Reason: reason}, linked{run: runID}, now)
		return err
	})
	return updated, err
}

func (s *Store) RenewLease(ctx context.Context, runID string, leaseUntil time.Time) (bool, error) {
	cancel := false
	err := s.inTx(ctx, func(tx transaction) error {
		job, run, err := lockJobAndRun(ctx, tx, runID)
		if err != nil {
			return err
		}
		cancel = run.ShouldStop(job.State == jobs.Working)
		return renewRun(ctx, tx, runID, leaseUntil)
	})
	return cancel, err
}

// When CompleteRun returns false, the job stayed as it was, and the job that it returns is empty.
func (s *Store) CompleteRun(ctx context.Context, completion record.Completion, ending jobs.Ending, triggers, onMerge []record.Trigger) (record.Job, bool, error) {
	var updated record.Job
	var transitioned bool
	err := s.inTx(ctx, func(tx transaction) error {
		job, run, err := lockJobAndRun(ctx, tx, completion.RunID)
		if err != nil {
			return err
		}
		final, err := runs.Decide(run, runs.Ended{Reported: completion.Status, Turn: job.State == jobs.Working})
		if err != nil {
			return err
		}
		status, failedStep, checkpoint := final.State, completion.FailedStep, completion.Checkpoint
		if run.CancelRequested {
			// Someone cancelled this run. Its checkpoint is no use to anyone.
			checkpoint = nil
		}

		// A cancelled run never moves its job, which may already run again.
		isTurn := job.State == jobs.Working && !run.CancelRequested
		now := s.now()
		var next jobs.Job
		var effects []jobs.Effect
		if isTurn {
			ended := jobs.RunEnded{Run: completion.RunID, Status: status, Ending: ending}
			if next, effects, err = jobs.Decide(job.Job, ended, now); err != nil {
				return err
			}
			for _, effect := range effects {
				if failed, ok := effect.(jobs.FailRun); ok {
					status, failedStep, checkpoint = runs.Failed, failed.Step, nil
				}
			}
		}

		finished := completion
		finished.Status, finished.FailedStep, finished.Checkpoint = status, failedStep, checkpoint
		if err = finishRun(ctx, tx, finished, now); err != nil {
			return err
		}
		if err = s.runEnded(ctx, tx, job, completion.RunID, completion.Stages); err != nil {
			return err
		}
		tx.changed(job.ID, completion.RunID)
		if !isTurn {
			return s.record(ctx, tx, job, job.Job, jobs.OutOfTurn(job.Job, completion.RunID), linked{run: completion.RunID}, now)
		}
		if err = s.record(ctx, tx, job, next, effects, linked{run: completion.RunID, step: triggers, onMerge: onMerge}, now); err != nil {
			return err
		}
		updated, err = loadJob(ctx, tx, job.ID)
		transitioned = err == nil
		return err
	})
	if err != nil {
		return record.Job{}, false, err
	}
	return updated, transitioned, nil
}

// ExpireLease returns ErrNotActive when the run ended or its runner
// renewed the lease meanwhile.
func (s *Store) ExpireLease(ctx context.Context, runID string, ending jobs.Ending) (record.Job, bool, error) {
	var updated record.Job
	var moved bool
	err := s.inTx(ctx, func(tx transaction) error {
		job, run, err := lockJobAndRun(ctx, tx, runID)
		if err != nil {
			return err
		}
		lost, err := runs.Decide(run, runs.LeaseLost{})
		if err != nil {
			return err
		}
		now := s.now()
		if err = expireRun(ctx, tx, runID, lost.State, now); err != nil {
			return err
		}
		if err = s.runEnded(ctx, tx, job, runID, nil); err != nil {
			return err
		}
		tx.changed(job.ID, runID)
		// A cancelled run never moves its job, which may already run again.
		if job.State != jobs.Working || run.CancelRequested {
			return s.record(ctx, tx, job, job.Job, jobs.OutOfTurn(job.Job, runID), linked{run: runID}, now)
		}
		ended := jobs.RunEnded{Run: runID, Status: lost.State, Ending: ending}
		next, effects, err := jobs.Decide(job.Job, ended, now)
		if err != nil {
			return err
		}
		if err = s.record(ctx, tx, job, next, effects, linked{run: runID}, now); err != nil {
			return err
		}
		updated, err = loadJob(ctx, tx, job.ID)
		moved = err == nil
		return err
	})
	if err != nil {
		return record.Job{}, false, err
	}
	return updated, moved, nil
}

func (s *Store) JobsByID(ctx context.Context, ids []string) ([]record.Job, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	return toJobs(s.pool.ListJobsByID(ctx, names(ids)))
}
