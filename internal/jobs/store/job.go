package jobstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/harness"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
)

type Job struct {
	ID string `json:"id"`
	// Source is where in Jidoka the job came in: api, run, a tracker's
	// name, or schedule:<automation>. Origin is what the API calls its source.
	Source string `json:"intake"`
	// Origin is where the job came from: web, api, schedule, or a tracker's
	// name such as linear.
	Origin      string `json:"source"`
	SourceURL   string `json:"source_url,omitempty"`
	Repo        string `json:"repo"`
	BaseBranch  string `json:"base_branch,omitempty"`
	IssueNumber int    `json:"issue_number,omitempty"`
	Title       string `json:"title"`
	Agent       string `json:"agent"`
	harness.Override
	RunsOn []string          `json:"runs_on,omitempty"`
	Vars   map[string]string `json:"vars,omitempty"`
	// PRURL links to the pull request. The API sets it from the repository's
	// forge. The store never keeps it.
	PRURL        string    `json:"pr_url,omitempty"`
	CreatedBy    string    `json:"created_by"`
	HumanCommits *int      `json:"human_commits,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
	ParentJobID  string    `json:"parent_job_id,omitempty"`
	// MergeSHA is the merge commit SHA passed to a child job triggered on_merge.
	MergeSHA string `json:"merge_sha,omitempty"`
	// FactorySnapshot is the hash of the factory snapshot every run of the job
	// is queued with, and BaseSHA the commit every run starts from. Only an
	// eval job has them. Any other job runs with the factory that is current
	// when a run is queued, from its base branch's tip.
	FactorySnapshot string `json:"factory_snapshot,omitempty"`
	BaseSHA         string `json:"base_sha,omitempty"`
	// ReplayOf is the job an eval job replays, and Trial which of its eval's
	// replays of that job it is, from 1. They are empty and 0 for any other job.
	ReplayOf string `json:"replay_of,omitempty"`
	Trial    int    `json:"trial,omitempty"`
	// Later are the linked jobs this job starts when its pull request opens or
	// merges. Only a linked job whose plan listed some under it has any.
	Later Later `json:"later,omitzero"`
	// Job is the job's lifecycle, which only jobs.Decide changes.
	jobs.Job
}

// Branch is the one branch every run of this job works on.
func (t Job) Branch() string { return "jidoka/" + t.ID }

func splitLabels(raw string) []string {
	if raw == "" {
		return nil
	}
	return strings.Split(raw, ",")
}

func encodeVars(vars map[string]string) (string, error) {
	if len(vars) == 0 {
		return "", nil
	}
	encoded, err := json.Marshal(vars)
	if err != nil {
		return "", fmt.Errorf("encode vars: %w", err)
	}
	return string(encoded), nil
}

func decodeVars(raw string) (map[string]string, error) {
	if raw == "" {
		return nil, nil
	}
	var vars map[string]string
	if err := json.Unmarshal([]byte(raw), &vars); err != nil {
		return nil, fmt.Errorf("decode stored vars: %w", err)
	}
	if len(vars) == 0 {
		return nil, nil
	}
	return vars, nil
}

// toJob reads a job from the row a statement returned, or from the error it
// returned instead. That error is ErrNotFound when the job is not there.
func toJob(row jobRow, err error) (Job, error) {
	if errors.Is(err, sql.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	if err != nil {
		return Job{}, err
	}
	vars, err := decodeVars(row.Vars)
	if err != nil {
		return Job{}, err
	}
	held, err := decodeOptional[jobs.PushHeld](row.PushHeld, "held push")
	if err != nil {
		return Job{}, err
	}
	limit, err := decodeOptional[jobs.Limit](row.UsageLimit, "usage limit")
	if err != nil {
		return Job{}, err
	}
	budget, err := decodeOptional[runnerv1.Budget](row.Budget, "budget")
	if err != nil {
		return Job{}, err
	}
	over, err := decodeOptional[runnerv1.OverBudget](row.OverBudget, "over budget")
	if err != nil {
		return Job{}, err
	}
	later, err := decodeLater(row.LaterJobs)
	if err != nil {
		return Job{}, err
	}
	fixing, err := decodeOptional[jobs.FixingCheck](row.FixingCheck, "fixing check")
	if err != nil {
		return Job{}, err
	}
	job := Job{
		ID:              row.ID,
		Source:          row.Source,
		Origin:          row.Origin,
		SourceURL:       row.SourceUrl,
		Repo:            row.Repo,
		BaseBranch:      row.BaseBranch,
		IssueNumber:     int(row.IssueNumber.Int64),
		Title:           row.Title,
		Agent:           row.Agent,
		Override:        harness.Override{Harness: row.Harness, Model: row.Model, Effort: row.Effort, Advisor: row.Advisor},
		RunsOn:          splitLabels(row.RunsOn),
		Vars:            vars,
		CreatedBy:       row.CreatedBy,
		CreatedAt:       *database.ParseTime(some(row.CreatedAt)),
		ParentJobID:     row.ParentJobID,
		MergeSHA:        row.MergeSha,
		FactorySnapshot: row.FactorySnapshot,
		BaseSHA:         row.BaseSha,
		ReplayOf:        row.ReplayOf,
		Trial:           int(row.Trial),
		Later:           later,
		Job: jobs.Job{
			State:             jobs.State(row.State),
			Automation:        strings.HasPrefix(row.Source, sourceSchedulePrefix),
			Eval:              row.Source == OriginEval,
			TraceID:           row.TraceID,
			ActsFor:           jobs.ActsFor(row.ActsFor),
			PRNumber:          int(row.PrNumber.Int64),
			PreviousPRNumber:  int(row.PreviousPrNumber),
			PRState:           jobs.PRState(row.PrState.String),
			PRStateAt:         database.ParseTime(row.PrStateAt),
			PROpenedAt:        database.ParseTime(row.PrOpenedAt),
			MergedAt:          database.ParseTime(row.MergedAt),
			PRReadThrough:     database.ParseTime(row.PrReadThrough),
			MergedBy:          jobs.MergedBy(row.MergedBy),
			MergedByUser:      row.MergedByUser,
			Shipping:          row.Shipping.String,
			MergeGateDecision: row.MergeGateDecision,
			MergeGateRisk:     row.MergeGateRisk,
			MergeGateReason:   row.MergeGateReason,
			MergeGateAt:       database.ParseTime(row.MergeGateAt),
			Agreement:         jobs.Agreement{Agreed: int(row.GateAgreed), TooLoose: int(row.GateTooLoose), TooStrict: int(row.GateTooStrict)},
			Retried: jobs.Retries{
				jobs.RunnerLost:      int(row.RunnerLostRetries),
				jobs.RunFailed:       int(row.RunFailedRetries),
				jobs.ChecksFailed:    int(row.StewardRetries),
				jobs.ReviewRequested: int(row.ReviewRetries),
				jobs.UsageLimit:      int(row.UsageLimitRetries),
			},
			RetryAt:             database.ParseTime(row.RetryAt),
			UsageLimit:          limit,
			ResumeFromStep:      row.ResumeFromStep,
			ResumeCheckpointRun: row.ResumeCheckpointRun,
			MergeGateHead:       row.MergeGateHead,
			PushHeld:            held,
			FixingCheck:         fixing,
			PushAllowedBy:       row.PushAllowedBy,
			Spent:               runnerv1.Spend{Tokens: row.SpentTokens, USD: row.SpentUsd},
			Budget:              budget,
			OverBudget:          over,
			HoldsPlace:          row.HoldsPlace != 0,
			Replied:             row.Replied != 0,
			UpdatedAt:           *database.ParseTime(some(row.UpdatedAt)),
		},
	}
	if row.HumanCommits.Valid {
		count := int(row.HumanCommits.Int64)
		job.HumanCommits = &count
	}
	if row.HumanReviews.Valid {
		job.Reviews = &jobs.Reviews{Count: int(row.HumanReviews.Int64), First: database.ParseTime(row.FirstReviewAt)}
	}
	gate := jobs.Gate{
		Step:         row.GateStep,
		Message:      row.GateMessage,
		Details:      row.GateDetails,
		WaitingSince: database.ParseTime(row.GateWaitingSince),
		TimeoutAt:    database.ParseTime(row.GateTimeoutAt),
		DecidedBy:    row.GateDecidedBy,
		DecidedAt:    database.ParseTime(row.GateDecidedAt),
		Decision:     jobs.GateDecision(row.GateDecision),
		Reason:       row.GateReason,
		Head:         row.GateHead,
	}
	if gate != (jobs.Gate{}) {
		job.Gate = &gate
	}
	if row.RemainingTimeoutMs.Valid {
		ms := row.RemainingTimeoutMs.Int64
		job.RemainingTimeoutMillis = &ms
	}
	return job, nil
}

func toJobs(rows []jobRow, err error) ([]Job, error) {
	if err != nil {
		return nil, err
	}
	found := make([]Job, 0, len(rows))
	for _, row := range rows {
		job, err := toJob(row, nil)
		if err != nil {
			return nil, err
		}
		found = append(found, job)
	}
	return found, nil
}

// encodeOptional is value as a column holds it: JSON, or empty for nil.
func encodeOptional[T any](value *T) (string, error) {
	if value == nil {
		return "", nil
	}
	body, err := json.Marshal(value)
	return string(body), err
}

func decodeOptional[T any](body, what string) (*T, error) {
	if body == "" {
		return nil, nil
	}
	var value T
	if err := json.Unmarshal([]byte(body), &value); err != nil {
		return nil, fmt.Errorf("decode the %s: %w", what, err)
	}
	return &value, nil
}

func saveJob(ctx context.Context, q queries, id string, job jobs.Job) error {
	held, err := encodeOptional(job.PushHeld)
	if err != nil {
		return err
	}
	limit, err := encodeOptional(job.UsageLimit)
	if err != nil {
		return err
	}
	budget, err := encodeOptional(job.Budget)
	if err != nil {
		return err
	}
	over, err := encodeOptional(job.OverBudget)
	if err != nil {
		return err
	}
	fixing, err := encodeOptional(job.FixingCheck)
	if err != nil {
		return err
	}
	var gate jobs.Gate
	if job.Gate != nil {
		gate = *job.Gate
	}
	var reviews sql.NullInt64
	var firstReview sql.NullString
	if job.Reviews != nil {
		reviews, firstReview = sql.NullInt64{Int64: int64(job.Reviews.Count), Valid: true}, nullStamp(job.Reviews.First)
	}
	var remaining sql.NullInt64
	if job.RemainingTimeoutMillis != nil {
		remaining = sql.NullInt64{Int64: *job.RemainingTimeoutMillis, Valid: true}
	}
	return q.SaveJob(ctx, sqlitedb.SaveJobParams{
		State:               string(job.State),
		PrNumber:            nullInt(job.PRNumber),
		PreviousPrNumber:    int64(job.PreviousPRNumber),
		PrState:             orNull(string(job.PRState)),
		PrStateAt:           nullStamp(job.PRStateAt),
		PrOpenedAt:          nullStamp(job.PROpenedAt),
		MergedAt:            nullStamp(job.MergedAt),
		MergedBy:            string(job.MergedBy),
		MergedByUser:        job.MergedByUser,
		HumanReviews:        reviews,
		FirstReviewAt:       firstReview,
		Shipping:            orNull(job.Shipping),
		MergeGateDecision:   job.MergeGateDecision,
		MergeGateRisk:       job.MergeGateRisk,
		MergeGateReason:     job.MergeGateReason,
		MergeGateAt:         nullStamp(job.MergeGateAt),
		GateAgreed:          int64(job.Agreement.Agreed),
		GateTooLoose:        int64(job.Agreement.TooLoose),
		GateTooStrict:       int64(job.Agreement.TooStrict),
		RunnerLostRetries:   int64(job.Retried[jobs.RunnerLost]),
		RunFailedRetries:    int64(job.Retried[jobs.RunFailed]),
		StewardRetries:      int64(job.Retried[jobs.ChecksFailed]),
		ReviewRetries:       int64(job.Retried[jobs.ReviewRequested]),
		UsageLimitRetries:   int64(job.Retried[jobs.UsageLimit]),
		PrReadThrough:       nullStamp(job.PRReadThrough),
		RetryAt:             nullStamp(job.RetryAt),
		UsageLimit:          limit,
		GateStep:            gate.Step,
		GateMessage:         gate.Message,
		GateDetails:         gate.Details,
		GateWaitingSince:    nullStamp(gate.WaitingSince),
		GateTimeoutAt:       nullStamp(gate.TimeoutAt),
		GateDecidedBy:       gate.DecidedBy,
		GateDecidedAt:       nullStamp(gate.DecidedAt),
		GateDecision:        string(gate.Decision),
		GateReason:          gate.Reason,
		GateHead:            gate.Head,
		RemainingTimeoutMs:  remaining,
		ResumeFromStep:      job.ResumeFromStep,
		ResumeCheckpointRun: job.ResumeCheckpointRun,
		MergeGateHead:       job.MergeGateHead,
		PushHeld:            held,
		FixingCheck:         fixing,
		PushAllowedBy:       job.PushAllowedBy,
		SpentTokens:         job.Spent.Tokens,
		SpentUsd:            job.Spent.USD,
		Budget:              budget,
		OverBudget:          over,
		HoldsPlace:          flag(job.HoldsPlace),
		Replied:             flag(job.Replied),
		ActsFor:             string(job.ActsFor),
		UpdatedAt:           database.Stamp(job.UpdatedAt),
		ID:                  id,
	})
}

func loadJob(ctx context.Context, q queries, id string) (Job, error) {
	return toJob(q.GetJob(ctx, id))
}

// On PostgreSQL, loadJobForUpdate locks the job until the transaction ends.
func loadJobForUpdate(ctx context.Context, q queries, id string) (Job, error) {
	return toJob(q.LockJob(ctx, id))
}

func (s *Store) Job(ctx context.Context, id string) (Job, error) {
	return loadJob(ctx, s.pool, id)
}

func (s *Store) ChildJobs(ctx context.Context, parentID string) ([]Job, error) {
	if parentID == "" {
		return []Job{}, nil
	}
	return toJobs(s.pool.ListChildJobs(ctx, parentID))
}
