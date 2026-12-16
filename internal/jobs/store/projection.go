package jobstore

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
)

// A job's event log is the source of truth for what the board, the job page and the
// stats read: the `jobs` table and `human_touches`. Each event carries the job it left,
// as a snapshot, and the projection of a job is the snapshot of its last event. Retention
// empties the snapshots of a job's older events (retention.go), since none is read again. The store
// takes a snapshot by reading the row and its touches back inside the transaction that
// appended the event, after every write for it, so a snapshot is the live state by
// construction and no field-by-field mapping can drift. Decide is not replayed, so a later
// change to it cannot rewrite what a job went through.

// snapshot is a job as an event left it: its row, without the seq the table numbers its
// rows with, and its human touches in a fixed order. It is the jobs store's storage, not
// part of the public event contract in api/events/v1.
type snapshot struct {
	Job     sqlitedb.Job          `json:"job"`
	Touches []sqlitedb.HumanTouch `json:"touches"`
}

// errNoSnapshot is the error of a job whose newest event has no snapshot: its log predates
// projections.
var errNoSnapshot = errors.New("its newest event has no snapshot, so its log predates projections")

// takeSnapshot reads the job's row and touches as the transaction q now sees them, encoded
// as appendEvent stores them. It is ErrNotFound when the job has no row.
func takeSnapshot(ctx context.Context, q queries, jobID string) (string, error) {
	snap, err := readSnapshot(ctx, q, jobID)
	if err != nil {
		return "", err
	}
	return snap.encode()
}

func readSnapshot(ctx context.Context, q queries, jobID string) (snapshot, error) {
	row, err := q.GetJob(ctx, jobID)
	if errors.Is(err, sql.ErrNoRows) {
		return snapshot{}, ErrNotFound
	}
	if err != nil {
		return snapshot{}, err
	}
	touches, err := q.ListJobTouches(ctx, jobID)
	if err != nil {
		return snapshot{}, err
	}
	row.Seq = 0
	return snapshot{Job: row, Touches: append([]sqlitedb.HumanTouch{}, touches...)}, nil
}

func (s snapshot) encode() (string, error) {
	encoded, err := json.Marshal(s)
	if err != nil {
		return "", fmt.Errorf("encode job snapshot: %w", err)
	}
	return string(encoded), nil
}

// decodeSnapshot reads a stored snapshot. A field it does not know fails it, so a column
// that a later migration renames or drops cannot be lost from the projection unseen.
func decodeSnapshot(raw string) (snapshot, error) {
	var snap snapshot
	decoder := json.NewDecoder(bytes.NewReader([]byte(raw)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snap); err != nil {
		return snapshot{}, fmt.Errorf("decode job snapshot: %w", err)
	}
	return snap, nil
}

// project is the job a log leaves: the snapshot of its last event. It returns
// errNoSnapshot when that event has none. A log with no event projects to nothing.
func project(events []sqlitedb.JobEvent) (snapshot, error) {
	if len(events) == 0 {
		return snapshot{}, errors.New("a job with no events has no projection")
	}
	last := events[len(events)-1]
	if last.Job == "" {
		return snapshot{}, fmt.Errorf("job %s: %w", last.JobID, errNoSnapshot)
	}
	snap, err := decodeSnapshot(last.Job)
	if err != nil {
		return snapshot{}, fmt.Errorf("job %s event %d: %w", last.JobID, last.Seq, err)
	}
	return snap, nil
}

// Rebuilt is what RebuildProjections did.
type Rebuilt struct {
	// Jobs is how many jobs have events.
	Jobs int
	// Changed is how many of them had a row or touches that differed from their log, and
	// were written to match it.
	Changed int
	// Skipped is how many were left alone, because their log predates projections.
	Skipped int
}

// RebuildProjections makes every job's row and human touches match its event log. A job
// that has no row gets one. A job whose log predates projections is left alone and
// counted. It changes nothing a second run would change again, and it is safe while the
// control plane runs: each job is rebuilt in a transaction that holds its row, as every
// append does.
func (s *Store) RebuildProjections(ctx context.Context) (Rebuilt, error) {
	ids, err := s.pool.ListJobsWithEvents(ctx)
	if err != nil {
		return Rebuilt{}, err
	}
	rebuilt := Rebuilt{Jobs: len(ids)}
	for _, id := range ids {
		changed, err := s.rebuildJob(ctx, id)
		switch {
		case errors.Is(err, errNoSnapshot):
			rebuilt.Skipped++
		case err != nil:
			return rebuilt, err
		case changed:
			rebuilt.Changed++
		}
	}
	return rebuilt, nil
}

// rebuildJob writes the job's projection when the live row or touches differ from it.
func (s *Store) rebuildJob(ctx context.Context, id string) (changed bool, err error) {
	err = s.inTx(ctx, func(tx transaction) error {
		// Appends hold the row, so the log read below is complete. A job whose row is
		// gone has nothing to hold, and no append can race with it.
		if _, err := loadJobForUpdate(ctx, tx, id); err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		changed, err = writeProjection(ctx, tx, id)
		return err
	})
	return changed, err
}

// writeProjection makes the job's row and touches the projection of its log as q sees
// them, and reports whether they differed. The caller holds the job's row, if it has one.
func writeProjection(ctx context.Context, q queries, id string) (changed bool, err error) {
	events, err := q.ListJobEvents(ctx, id)
	if err != nil {
		return false, err
	}
	want, err := project(events)
	if err != nil {
		return false, err
	}
	wantEncoded, err := want.encode()
	if err != nil {
		return false, err
	}
	haveEncoded, err := takeSnapshot(ctx, q, id)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return false, err
	}
	if haveEncoded == wantEncoded {
		return false, nil
	}
	return true, restore(ctx, q, want)
}

// restore writes a snapshot's row and touches over the live ones.
func restore(ctx context.Context, q queries, snap snapshot) error {
	j := snap.Job
	if err := q.RestoreJob(ctx, sqlitedb.RestoreJobParams{
		ID: j.ID, Source: j.Source, Origin: j.Origin, SourceUrl: j.SourceUrl, Repo: j.Repo, BaseBranch: j.BaseBranch,
		IssueNumber: j.IssueNumber, Title: j.Title, State: j.State, Agent: j.Agent, Harness: j.Harness, Model: j.Model,
		RunsOn: j.RunsOn, Vars: j.Vars, PrNumber: j.PrNumber, PreviousPrNumber: j.PreviousPrNumber, CreatedBy: j.CreatedBy,
		HumanCommits: j.HumanCommits, MergedAt: j.MergedAt, MergedBy: j.MergedBy, MergedByUser: j.MergedByUser, CreatedAt: j.CreatedAt, UpdatedAt: j.UpdatedAt, PrState: j.PrState,
		PrStateAt: j.PrStateAt, Shipping: j.Shipping, PrOpenedAt: j.PrOpenedAt, FirstReviewAt: j.FirstReviewAt,
		HumanReviews: j.HumanReviews, MergeGateDecision: j.MergeGateDecision, MergeGateRisk: j.MergeGateRisk,
		MergeGateReason: j.MergeGateReason, StewardRetries: j.StewardRetries, ReviewRetries: j.ReviewRetries, PrReadThrough: j.PrReadThrough, RunnerLostRetries: j.RunnerLostRetries,
		RunFailedRetries: j.RunFailedRetries, RetryAt: j.RetryAt, ResumeFromStep: j.ResumeFromStep,
		ResumeCheckpointRun: j.ResumeCheckpointRun, MergeGateHead: j.MergeGateHead, PushHeld: j.PushHeld, PushAllowedBy: j.PushAllowedBy, HoldsPlace: j.HoldsPlace, Replied: j.Replied, GateStep: j.GateStep, GateMessage: j.GateMessage, GateDetails: j.GateDetails,
		GateWaitingSince: j.GateWaitingSince, GateTimeoutAt: j.GateTimeoutAt, GateDecidedBy: j.GateDecidedBy,
		GateDecidedAt: j.GateDecidedAt, GateDecision: j.GateDecision, GateReason: j.GateReason,
		RemainingTimeoutMs: j.RemainingTimeoutMs, ParentJobID: j.ParentJobID, MergeSha: j.MergeSha, TraceID: j.TraceID,
		FactorySnapshot: j.FactorySnapshot, BaseSha: j.BaseSha, ReplayOf: j.ReplayOf, Trial: j.Trial, ActsFor: j.ActsFor, GateHead: j.GateHead,
	}); err != nil {
		return err
	}
	if err := q.DeleteTouches(ctx, j.ID); err != nil {
		return err
	}
	for _, touch := range snap.Touches {
		if err := q.InsertTouch(ctx, sqlitedb.InsertTouchParams{JobID: j.ID, Kind: touch.Kind, Author: touch.Author, At: touch.At}); err != nil {
			return err
		}
	}
	return nil
}
