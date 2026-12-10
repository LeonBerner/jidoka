package insights

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// candidate stands in for a stored factory snapshot.
type candidate string

func (c candidate) Hash() string                      { return string(c) }
func (candidate) Keep(context.Context, *sql.Tx) error { return nil }

// endRun runs a job once, ending it in state with what the run used and measured.
func endRun(t *testing.T, store fixture, jobID string, state jobs.State, tokens int64, cost *float64, change *runnerv1.Change) {
	t.Helper()
	if _, err := store.QueueRun(t.Context(), jobID, "claude", nil, 0); err != nil {
		t.Fatal(err)
	}
	claim, err := store.ClaimRun(t.Context(), "runner", []string{"claude"}, time.Now().Add(time.Hour), nil, nil)
	if err != nil || claim == nil {
		t.Fatalf("claim = %v, err = %v", claim, err)
	}
	completion := runstore.Completion{RunID: claim.Run.ID, Status: runs.Succeeded, Tokens: &tokens, Cost: cost, Change: change}
	if _, _, err := store.CompleteRun(t.Context(), completion, endedAs(state), nil, nil); err != nil {
		t.Fatal(err)
	}
}

func TestAnEvalReportComparesEachJobWithItsReplay(t *testing.T) {
	store := openStore(t)
	base := strings.Repeat("e", 40)
	cost, cheaper := 1.5, 0.5

	original := createJob(t, store, "api:original")
	endRun(t, store, original.ID, jobs.Done, 900, &cost, &runnerv1.Change{BaseSHA: base, Files: 4, Additions: 120, Deletions: 30})
	unrelated := createJob(t, store, "api:unrelated")
	endRun(t, store, unrelated.ID, jobs.Done, 5, nil, nil)

	replay, _, err := store.CreateJob(t.Context(), jobstore.NewJob{
		Source: jobstore.OriginEval, Repo: "owner/repo", Title: "Title", Body: "Do the work", Agent: "default", CreatedBy: "alice",
		SourceKey: "eval:hash-1:" + original.ID, ReplayOf: original.ID, Snapshot: candidate("hash-1"), BaseSHA: base,
	})
	if err != nil {
		t.Fatal(err)
	}
	endRun(t, store, replay.ID, jobs.Failed, 300, &cheaper, &runnerv1.Change{BaseSHA: base, Files: 1, Additions: 10})

	report, err := store.insights.Eval(t.Context(), "hash-1")
	if err != nil || report.Hash != "hash-1" || len(report.Rows) != 1 {
		t.Fatalf("report = %+v, err = %v", report, err)
	}
	row := report.Rows[0]
	if got := row.Original; got.JobID != original.ID || got.State != jobs.Done || got.Tokens != 900 || got.Cost == nil || *got.Cost != 1.5 ||
		got.Change == nil || *got.Change != (runnerv1.Change{BaseSHA: base, Files: 4, Additions: 120, Deletions: 30}) {
		t.Fatalf("original = %+v", got)
	}
	if got := row.Eval; got.JobID != replay.ID || got.State != jobs.Failed || got.Tokens != 300 || got.Cost == nil || *got.Cost != 0.5 ||
		got.Change == nil || got.Change.Files != 1 || got.Change.Additions != 10 {
		t.Fatalf("eval = %+v", got)
	}

	if empty, err := store.insights.Eval(t.Context(), "hash-none"); err != nil || len(empty.Rows) != 0 {
		t.Fatalf("an eval with no jobs = %+v, %v", empty, err)
	}
}
