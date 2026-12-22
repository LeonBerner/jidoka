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

// The projection of a job is the snapshot of its last event. The store reads the row back
// inside the transaction that appended the event, so a snapshot is the live state by
// construction. Decide is not replayed, so a later change to it cannot rewrite what a job went
// through.

// snapshot is the jobs store's storage, not part of the public event contract in
// api/events/v1.
type snapshot struct {
	Job     sqlitedb.Job          `json:"job"`
	Touches []sqlitedb.HumanTouch `json:"touches"`
}

var errNoSnapshot = errors.New("its newest event has no snapshot, so its log predates projections")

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

type Rebuilt struct {
	Jobs    int
	Changed int
	Skipped int
}

// RebuildProjections is safe while the control plane runs: each job is rebuilt in a
// transaction that holds its row, as every append does.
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

// The caller of writeProjection holds the job's row, if it has one.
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

func restore(ctx context.Context, q queries, snap snapshot) error {
	j := snap.Job
	if err := q.RestoreJob(ctx, sqlitedb.RestoreJobParams{
		ID: j.ID, Source: j.Source, Origin: j.Origin, SourceUrl: j.SourceUrl, Repo: j.Repo, BaseBranch: j.BaseBranch,
		IssueNumber: j.IssueNumber, Title: j.Title, State: j.State, Agent: j.Agent, Harness: j.Harness, Model: j.Model, Effort: j.Effort, Advisor: j.Advisor,
		RunsOn: j.RunsOn, Vars: j.Vars, PrNumber: j.PrNumber, PreviousPrNumber: j.PreviousPrNumber, CreatedBy: j.CreatedBy,
		HumanCommits: j.HumanCommits, MergedAt: j.MergedAt, MergedBy: j.MergedBy, MergedByUser: j.MergedByUser, CreatedAt: j.CreatedAt, UpdatedAt: j.UpdatedAt, PrState: j.PrState,
		PrStateAt: j.PrStateAt, Shipping: j.Shipping, PrOpenedAt: j.PrOpenedAt, FirstReviewAt: j.FirstReviewAt,
		HumanReviews: j.HumanReviews, MergeGateDecision: j.MergeGateDecision, MergeGateRisk: j.MergeGateRisk,
		MergeGateReason: j.MergeGateReason, MergeGateAt: j.MergeGateAt, GateAgreed: j.GateAgreed, GateTooLoose: j.GateTooLoose, GateTooStrict: j.GateTooStrict, StewardRetries: j.StewardRetries, ReviewRetries: j.ReviewRetries, PrReadThrough: j.PrReadThrough, RunnerLostRetries: j.RunnerLostRetries,
		RunFailedRetries: j.RunFailedRetries, UsageLimitRetries: j.UsageLimitRetries, RetryAt: j.RetryAt, UsageLimit: j.UsageLimit, ResumeFromStep: j.ResumeFromStep,
		ResumeCheckpointRun: j.ResumeCheckpointRun, MergeGateHead: j.MergeGateHead, PushHeld: j.PushHeld, PushAllowedBy: j.PushAllowedBy, SpentTokens: j.SpentTokens, SpentUsd: j.SpentUsd, Budget: j.Budget, OverBudget: j.OverBudget, HoldsPlace: j.HoldsPlace, Replied: j.Replied, GateStep: j.GateStep, GateMessage: j.GateMessage, GateDetails: j.GateDetails,
		GateWaitingSince: j.GateWaitingSince, GateTimeoutAt: j.GateTimeoutAt, GateDecidedBy: j.GateDecidedBy,
		GateDecidedAt: j.GateDecidedAt, GateDecision: j.GateDecision, GateReason: j.GateReason,
		RemainingTimeoutMs: j.RemainingTimeoutMs, ParentJobID: j.ParentJobID, MergeSha: j.MergeSha, TraceID: j.TraceID,
		FactorySnapshot: j.FactorySnapshot, BaseSha: j.BaseSha, ReplayOf: j.ReplayOf, Trial: j.Trial, ForkOf: j.ForkOf, ActsFor: j.ActsFor, GateHead: j.GateHead, LaterJobs: j.LaterJobs, FixingCheck: j.FixingCheck, AwaitsMerge: j.AwaitsMerge, SentMerge: j.SentMerge,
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
