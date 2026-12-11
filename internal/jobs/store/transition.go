package jobstore

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
)

// linked is what a job's effects need besides the job: the run that just
// ended, and the linked jobs it may start.
type linked struct {
	run     string
	step    []Trigger
	onMerge []Trigger
}

// decide asks jobs.Decide what event makes of job, records the answer,
// and returns the job as it now stands.
func (s *Store) decide(ctx context.Context, tx transaction, job Job, event jobs.Event, with linked, now time.Time) (Job, error) {
	next, effects, err := jobs.Decide(job.Job, event, now)
	if err != nil {
		return job, err
	}
	if err := s.record(ctx, tx, job, next, effects, with, now); err != nil {
		return job, err
	}
	return loadJob(ctx, tx, job.ID)
}

// record carries out the effects of a move from job to next. With the event jobs.Decide
// returned, it saves next and appends the event last, whatever the order of the effects, so
// its snapshot holds what they wrote. Without one, as jobs.OutOfTurn returns, the job stays
// as it is. The messages the effects send outside Jidoka are outbox rows, written after the
// event so that its seq is part of their keys. A message with no event carries its own key.
func (s *Store) record(ctx context.Context, tx transaction, job Job, next jobs.Job, effects []jobs.Effect, with linked, now time.Time) error {
	var logged *jobs.Append
	var owed []outbound
	for i, effect := range effects {
		var err error
		switch effect := effect.(type) {
		case jobs.Append:
			logged = &effect
		case jobs.Post:
			err = insertEntry(ctx, tx, job.ID, EntryMessage, authorJidoka, effect.Body, "", now)
			if job.IssueNumber != 0 {
				owed = append(owed, outbound{effect: i, kind: DeliverMessage, payload: IssueMessage{Repo: job.Repo, Number: job.IssueNumber, Body: effect.Body}})
			}
		case jobs.Report:
			err = insertEntry(ctx, tx, job.ID, EntryReport, job.Agent, effect.Body, "", now)
		case jobs.Log:
			err = insertEntry(ctx, tx, job.ID, effect.Input.Kind, effect.Input.By, effect.Input.Body, effect.Input.Key, now)
		case jobs.Note:
			err = insertEntry(ctx, tx, job.ID, EntryComment, effect.By, effect.Comment.Body, effect.Comment.Key, now)
		case jobs.Prompt:
			err = insertEntry(ctx, tx, job.ID, EntryCI, authorJidoka, effect.Body, "", now)
		case jobs.StopRuns:
			err = s.runs.StopForJob(ctx, tx.Tx, job.ID, now)
		case jobs.DropCheckpoints:
			keep := ""
			if effect.KeepRun {
				keep = with.run
			}
			err = s.runs.DropCheckpoints(ctx, tx.Tx, job.ID, keep)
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
				owed = append(owed, outbound{effect: i, kind: DeliverTrigger, key: trigger.SourceKey, payload: trigger})
			}
		case jobs.Tell:
			var message *TrackerMessage
			if message, err = trackerMessage(ctx, tx, job, effect.Milestone, effect.PR, effect.Text); err == nil && message != nil {
				owed = append(owed, outbound{effect: i, kind: DeliverTracker, payload: message})
			}
		case jobs.Trace:
			message, key := TraceMessage{TraceID: job.TraceID, Run: effect.Run}, ""
			if effect.Run == "" {
				message.State, message.At = next.State, now
			} else {
				// A run ends once, so its subtree is owed once, whether or not its job took the end.
				key = job.ID + ":" + DeliverTrace + ":" + effect.Run
			}
			owed = append(owed, outbound{effect: i, kind: DeliverTrace, key: key, payload: message})
		case jobs.Notify:
			owed = append(owed, outbound{effect: i, kind: DeliverWebhook, payload: notice(job, next, effect.Reason)})
		case jobs.DropScreenshots:
			owed = append(owed, outbound{effect: i, kind: DeliverScreenshots, payload: ScreenshotsMessage{Repo: job.Repo}})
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
	return writeOutbox(ctx, tx, job.ID, owed, now)
}

// Cancel ends a job. A queued run stops here. A running run is marked, and
// told to stop by its next heartbeat. The mark keeps it cancelled even if the
// job runs again before then, so its result never lands on the new run.
// It returns jobs.ErrEnded when the job has already ended.
func (s *Store) Cancel(ctx context.Context, jobID, by string) (Job, error) {
	return s.applyLocked(ctx, jobID, s.now(), func(transaction, Job) (jobs.Event, error) { return jobs.Cancel{By: by}, nil })
}

// applyLocked loads a job for update, builds the event it takes from it,
// and records what jobs.Decide makes of it.
func (s *Store) applyLocked(ctx context.Context, jobID string, now time.Time, eventFor func(transaction, Job) (jobs.Event, error)) (Job, error) {
	var job Job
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
		return Job{}, err
	}
	return job, nil
}

// Apply records what jobs.Decide makes of event on a job. It returns the
// job as it now stands, and false when the job could not take the event
// in its state, so nothing changed.
func (s *Store) Apply(ctx context.Context, jobID string, event jobs.Event) (Job, bool, error) {
	return s.applyAt(ctx, jobID, event, s.now())
}

func (s *Store) applyAt(ctx context.Context, jobID string, event jobs.Event, now time.Time) (Job, bool, error) {
	job, err := s.applyLocked(ctx, jobID, now, func(transaction, Job) (jobs.Event, error) { return event, nil })
	var illegal *jobs.IllegalError
	if errors.As(err, &illegal) {
		current, err := s.Job(ctx, jobID)
		return current, false, err
	}
	return job, err == nil, err
}
