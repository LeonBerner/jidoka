package jobstore

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/LeonBerner/tsune/internal/database"
	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/jobs/record"
	"github.com/LeonBerner/tsune/internal/jobs/store/internal/sqlitedb"
)

type linked struct {
	run     string
	step    []record.Trigger
	onMerge []record.Trigger
}

func (s *Store) decide(ctx context.Context, tx transaction, job record.Job, event jobs.Event, with linked, now time.Time) (record.Job, error) {
	next, effects, err := jobs.Decide(job.Job, event, now)
	if err != nil {
		return job, err
	}
	if err := s.record(ctx, tx, job, next, effects, with, now); err != nil {
		return job, err
	}
	return loadJob(ctx, tx, job.ID)
}

// The outbox rows come after the event, so that its seq is part of their keys.
func (s *Store) record(ctx context.Context, tx transaction, job record.Job, next jobs.Job, effects []jobs.Effect, with linked, now time.Time) error {
	var logged *jobs.Append
	var owed []outbound
	for i, effect := range effects {
		var err error
		switch effect := effect.(type) {
		case jobs.Append:
			logged = &effect
		case jobs.Post:
			err = insertEntry(ctx, tx, job.ID, record.EntryMessage, authorTsune, effect.Body, "", now)
			if job.IssueNumber != 0 {
				owed = append(owed, outbound{effect: i, kind: record.DeliverMessage, payload: record.IssueMessage{Repo: job.Repo, Number: job.IssueNumber, Body: effect.Body}})
			}
		case jobs.PRComment:
			if job.PRNumber != 0 {
				owed = append(owed, outbound{effect: i, kind: record.DeliverMessage, payload: record.IssueMessage{Repo: job.Repo, Number: job.PRNumber, Body: effect.Body}})
			}
		case jobs.Report:
			err = insertEntry(ctx, tx, job.ID, record.EntryReport, job.Agent, effect.Body, "", now)
		case jobs.Note:
			err = insertEntry(ctx, tx, job.ID, record.EntryComment, effect.By, effect.Comment.Body, effect.Comment.Key, now)
		case jobs.Prompt:
			err = insertEntry(ctx, tx, job.ID, record.EntryCI, authorTsune, effect.Body, "", now)
		case jobs.StopRuns:
			err = stopRuns(ctx, tx, job.ID, now)
		case jobs.DropCheckpoints:
			keep := ""
			if effect.KeepRun {
				keep = with.run
			}
			err = dropCheckpoints(ctx, tx, job.ID, keep)
		case jobs.FailRun:
			// CompleteRun records the run as failed before it records the job.
		case jobs.StartLinked:
			triggers := with.step
			if effect.OnMerge {
				triggers = with.onMerge
			}
			for _, trigger := range triggers {
				if trigger.SourceKey == "" || trigger.Pipeline == "" {
					err = errors.New("a trigger needs a source key and a pipeline")
					break
				}
				owed = append(owed, outbound{effect: i, kind: record.DeliverTrigger, key: trigger.SourceKey, payload: trigger})
			}
		case jobs.Tell:
			var message *record.TrackerMessage
			if message, err = trackerMessage(ctx, tx, job, effect.Milestone, effect.PR, effect.Text); err == nil && message != nil {
				owed = append(owed, outbound{effect: i, kind: record.DeliverTracker, payload: message})
			}
		case jobs.Trace:
			message, key := record.TraceMessage{TraceID: job.TraceID, Run: effect.Run}, ""
			if effect.Run == "" {
				message.State, message.At = next.State, now
			} else {
				// A run ends once, so its subtree is owed once, whether or not its job took the end.
				key = job.ID + ":" + record.DeliverTrace + ":" + effect.Run
			}
			owed = append(owed, outbound{effect: i, kind: record.DeliverTrace, key: key, payload: message})
		case jobs.Notify:
			owed = append(owed, outbound{effect: i, kind: record.DeliverWebhook, payload: notice(job, next, effect.Reason)})
		case jobs.RecordTouch:
			err = tx.InsertTouch(ctx, sqlitedb.InsertTouchParams{JobID: job.ID, Kind: string(effect.Touch), Author: effect.By, At: database.Stamp(now)})
		case jobs.ForgetTouches:
			err = tx.DeleteTouches(ctx, job.ID)
		default:
			err = fmt.Errorf("jobs: unknown effect %T", effect)
		}
		if err != nil {
			return err
		}
	}
	if job.ParentJobID != "" && job.MergedAt == nil && next.MergedAt != nil && !job.Eval {
		owed = append(owed, workMerged(job))
	}
	if logged == nil {
		if slices.ContainsFunc(owed, func(row outbound) bool { return row.key == "" }) {
			return fmt.Errorf("jobs: effects of job %s send messages without an event", job.ID)
		}
		return writeOutbox(ctx, tx, job.ID, owed, now)
	}
	if err := saveJob(ctx, tx, job.ID, next); err != nil {
		return err
	}
	if err := appendEvent(ctx, tx, job.ID, logged.Actor, logged.Body, now); err != nil {
		return err
	}
	s.moved(tx, job, next, now)
	return writeOutbox(ctx, tx, job.ID, owed, now)
}

func (s *Store) Cancel(ctx context.Context, jobID, by string) (record.Job, error) {
	return s.applyLocked(ctx, jobID, s.now(), func(transaction, record.Job) (jobs.Event, error) { return jobs.Cancel{By: by}, nil })
}

func (s *Store) applyLocked(ctx context.Context, jobID string, now time.Time, eventFor func(transaction, record.Job) (jobs.Event, error)) (record.Job, error) {
	var job record.Job
	err := s.inTx(ctx, func(tx transaction) error {
		var err error
		if job, err = loadJobForUpdate(ctx, tx, jobID); err != nil {
			return err
		}
		event, err := eventFor(tx, job)
		if err != nil {
			return err
		}
		job, err = s.decide(ctx, tx, job, event, linked{}, now)
		return err
	})
	if err != nil {
		return record.Job{}, err
	}
	return job, nil
}

// CannotRun changes nothing when another server queued the job's run first.
func (s *Store) CannotRun(ctx context.Context, jobID, reason string) error {
	now := s.now()
	_, err := s.applyLocked(ctx, jobID, now, func(tx transaction, job record.Job) (jobs.Event, error) {
		return jobs.CannotRun{Reason: reason}, mayQueueRun(ctx, tx, job, now)
	})
	if errors.Is(err, jobs.ErrNotWorking) || errors.Is(err, jobs.ErrNoRunDue) {
		return nil
	}
	return err
}

func (s *Store) applyAt(ctx context.Context, jobID string, event jobs.Event, now time.Time) (record.Job, bool, error) {
	job, err := s.applyLocked(ctx, jobID, now, func(transaction, record.Job) (jobs.Event, error) { return event, nil })
	var illegal *jobs.IllegalError
	if errors.As(err, &illegal) {
		current, err := s.Job(ctx, jobID)
		return current, false, err
	}
	return job, err == nil, err
}
