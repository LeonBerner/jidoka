package insights

import (
	"context"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/jobstest"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

func finishRun(t *testing.T, store fixture, jobID string, report *runnerv1.Report, tokens int64, cost *float64) string {
	t.Helper()
	if _, err := store.QueueRun(t.Context(), jobID, "claude", nil, 0); err != nil {
		t.Fatal(err)
	}
	claim, err := store.ClaimRun(t.Context(), "runner", []string{"claude"}, time.Now().Add(time.Hour), nil, nil)
	if err != nil || claim == nil {
		t.Fatalf("claim = %v, err = %v", claim, err)
	}
	_, _, err = store.CompleteRun(t.Context(), runstore.Completion{RunID: claim.Run.ID, Status: runs.Succeeded, Report: report, Tokens: &tokens, Cost: cost}, jobstest.EndedAs(jobs.PRReady), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return claim.Run.ID
}

func TestLedgerAveragesMergedHumanJobs(t *testing.T) {
	ctx := context.Background()
	store := openStore(t)
	cost := 2.0
	merged := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)

	first := createJob(t, store, "api:first")
	finishRun(t, store, first.ID, &runnerv1.Report{Outcome: "pr_ready", Summary: "s"}, 100, &cost)
	if _, err := store.Reply(ctx, first.ID, "alice", "", []jobs.Comment{{Body: "answer"}}); err != nil {
		t.Fatal(err)
	}
	finishRun(t, store, first.ID, &runnerv1.Report{Outcome: "pr_ready", Summary: "s"}, 300, &cost)
	if err := markMerged(store, first.ID, new(3), merged); err != nil {
		t.Fatal(err)
	}

	second := createJob(t, store, "api:second")
	finishRun(t, store, second.ID, &runnerv1.Report{Outcome: "pr_ready", Summary: "s"}, 200, nil)
	if err := markMerged(store, second.ID, new(1), merged.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}

	scheduled, _, err := store.CreateJob(ctx, jobstore.NewJob{Source: "schedule:nightly", Repo: "owner/repo", Title: "T", Body: "B", Agent: "default", CreatedBy: "schedule", SourceKey: "schedule:nightly:1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := markMerged(store, scheduled.ID, new(9), merged); err != nil {
		t.Fatal(err)
	}
	createJob(t, store, "api:unmerged")

	ledger, err := store.insights.Ledger(ctx, jobs.EveryRepo(), time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if ledger.MergedPRs != 2 || ledger.FeedbackRounds != 0.5 || !is(ledger.HumanCommits, 2) || ledger.HumanCommitsUnknownPRs != 0 || ledger.Tokens != 300 || !is(ledger.Cost, 4) || ledger.CostUnknownPRs != 1 {
		t.Fatalf("ledger = %+v", ledger)
	}
	if later, _ := store.insights.Ledger(ctx, jobs.OnlyRepos("owner/repo"), merged.Add(time.Minute)); later.MergedPRs != 1 || !is(later.HumanCommits, 1) || later.Cost != nil || later.CostUnknownPRs != 1 {
		t.Fatalf("later = %+v", later)
	}
	if other, _ := store.insights.Ledger(ctx, jobs.OnlyRepos("other/repo"), time.Time{}); other != (Ledger{}) {
		t.Fatalf("other = %+v", other)
	}

	figures, err := store.insights.JobFigures(ctx, first.ID)
	if err != nil || figures.FeedbackRounds != 1 || figures.Tokens != 400 || *figures.HumanCommits != 3 || !figures.Merged || *figures.Cost != 4 {
		t.Fatalf("figures = %+v, err = %v", figures, err)
	}
	if _, err := store.insights.JobFigures(ctx, "j_missing"); err != jobstore.ErrNotFound {
		t.Fatalf("error = %v", err)
	}
}

func TestLedgerLeavesUnknownHumanCommitsOutOfTheirAverage(t *testing.T) {
	store := openStore(t)
	cost := 2.0
	merged := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	merge := func(key string, humanCommits *int) {
		t.Helper()
		job := createJob(t, store, key)
		finishRun(t, store, job.ID, &runnerv1.Report{Outcome: "pr_ready", Summary: "s"}, 100, &cost)
		if err := markMerged(store, job.ID, humanCommits, merged); err != nil {
			t.Fatal(err)
		}
	}
	ledger := func() Ledger {
		t.Helper()
		ledger, err := store.insights.Ledger(t.Context(), jobs.EveryRepo(), time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		return ledger
	}

	merge("api:first", nil)
	merge("api:second", nil)
	if got := ledger(); got.MergedPRs != 2 || got.HumanCommits != nil || got.HumanCommitsUnknownPRs != 2 || !is(got.Cost, 2) || got.CostUnknownPRs != 0 {
		t.Fatalf("ledger with no known count = %+v", got)
	}

	merge("api:third", new(3))
	merge("api:fourth", new(0))
	if got := ledger(); got.MergedPRs != 4 || !is(got.HumanCommits, 1.5) || got.HumanCommitsUnknownPRs != 2 {
		t.Fatalf("ledger with two known counts = %+v", got)
	}
}

func is(average *float64, want float64) bool {
	return average != nil && *average == want
}

func markMerged(store fixture, jobID string, humanCommits *int, mergedAt time.Time) error {
	_, err := store.q().ExecContext(context.Background(), `UPDATE jobs SET state=?,human_commits=?,merged_at=? WHERE id=?`, jobs.Done, humanCommits, database.Stamp(mergedAt), jobID)
	return err
}

func TestJobElapsedCountsOnlyTimeRunsSpentRunning(t *testing.T) {
	ctx := context.Background()
	store := openStore(t)
	created := time.Date(2026, 11, 22, 11, 17, 6, 0, time.UTC)
	at := func(offset time.Duration) { store.SetClock(func() time.Time { return created.Add(offset) }) }
	at(0)
	job := createJob(t, store, "api:elapsed")
	queue := func() {
		t.Helper()
		if _, err := store.QueueRun(ctx, job.ID, "claude", nil, 0); err != nil {
			t.Fatal(err)
		}
	}
	answer := func() {
		t.Helper()
		if _, err := store.Reply(ctx, job.ID, "alice", "", []jobs.Comment{{Body: "again"}}); err != nil {
			t.Fatal(err)
		}
		queue()
	}
	complete := func(claimed, ended time.Duration) {
		t.Helper()
		at(claimed)
		claim, err := store.ClaimRun(ctx, "runner", []string{"claude"}, created.Add(claimed+time.Hour), nil, nil)
		if err != nil || claim == nil {
			t.Fatalf("claim = %v, err = %v", claim, err)
		}
		at(ended)
		if _, _, err := store.CompleteRun(ctx, runstore.Completion{RunID: claim.Run.ID, Status: runs.Succeeded, Report: &runnerv1.Report{Outcome: "pr_ready", Summary: "s"}}, jobstest.EndedAs(jobs.PRReady), nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	queue()
	complete(508*time.Second, 1004*time.Second)
	if _, err := store.q().ExecContext(t.Context(), `UPDATE jobs SET updated_at=? WHERE id=?`, database.Stamp(created.Add(3*time.Hour)), job.ID); err != nil {
		t.Fatal(err)
	}
	if figures, err := store.insights.JobFigures(ctx, job.ID); err != nil || figures.Elapsed != 496*time.Second {
		t.Fatalf("figures = %+v, err = %v", figures, err)
	}

	at(4 * time.Hour)
	answer()
	complete(4*time.Hour+10*time.Second, 4*time.Hour+110*time.Second)
	at(5 * time.Hour)
	answer()
	if claim, err := store.ClaimRun(ctx, "runner", []string{"claude"}, created.Add(6*time.Hour), nil, nil); err != nil || claim == nil {
		t.Fatalf("claim = %v, err = %v", claim, err)
	}
	at(5*time.Hour + 30*time.Second)
	if figures, err := store.insights.JobFigures(ctx, job.ID); err != nil || figures.Elapsed != 626*time.Second {
		t.Fatalf("figures = %+v, err = %v", figures, err)
	}
}
