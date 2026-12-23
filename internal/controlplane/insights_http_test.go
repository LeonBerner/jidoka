package controlplane

import (
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

func TestGetLedger(t *testing.T) {
	db := databasetest.Open(t)
	f := newFixtureOn(t, storesOn(t, db))
	merge := func(key string, cost *float64) {
		t.Helper()
		job := f.assign(t, key)
		if _, err := f.store.QueueRun(t.Context(), job.ID, runnerv1.StepsHarness, nil, 0); err != nil {
			t.Fatal(err)
		}
		claim, err := f.store.ClaimRun(t.Context(), "runner-1", []string{runnerv1.StepsHarness}, time.Now().Add(time.Hour), func(_ runstore.Run, candidate jobstore.Job) bool { return candidate.ID == job.ID }, nil)
		if err != nil || claim == nil {
			t.Fatalf("claim = %v, err = %v", claim, err)
		}
		ended := prOpened(1, "", nil)
		ended.Report.Outcome = runnerv1.OutcomeNoChange
		ended.PR.OpenedAt = time.Now().UTC()
		ended.PR.Merged, ended.PR.ChangedAt = true, ended.PR.OpenedAt
		if _, _, err := f.store.CompleteRun(t.Context(), runstore.Completion{RunID: claim.Run.ID, Status: runs.Succeeded, Cost: cost}, ended, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	check := func(name string, request *jidokav1.GetLedgerRequest, want *jidokav1.GetLedgerResponse) {
		t.Helper()
		if got := f.getLedger(t, f.token, request); !proto.Equal(got, want) {
			t.Fatalf("%s = %v, want %v", name, got, want)
		}
	}
	since := timestamppb.New(time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC))

	f.assign(t, "open")
	check("a ledger with no merged pull request", &jidokav1.GetLedgerRequest{Repository: "owner/repo", Since: since}, &jidokav1.GetLedgerResponse{})

	merge("costed", new(4.0))
	if _, err := db.Pool().ExecContext(t.Context(), `UPDATE jobs SET human_commits=3 WHERE merged_at IS NOT NULL`); err != nil {
		t.Fatal(err)
	}
	merge("unknown-1", nil)
	merge("unknown-2", nil)
	want := &jidokav1.GetLedgerResponse{MergedPullRequests: 3, HumanCommits: new(3.0), HumanCommitsUnknownPullRequests: 2, CostUsd: new(4.0), CostUnknownPullRequests: 2}
	check("a ledger for one repository", &jidokav1.GetLedgerRequest{Repository: "owner/repo", Since: since}, want)
	check("a ledger for all time and every repository", &jidokav1.GetLedgerRequest{}, want)
}

func TestGetStats(t *testing.T) {
	f := newFixture(t)
	f.assign(t, "r1")
	stats := f.getStats(t, &jidokav1.GetStatsRequest{Days: 7})
	if stats.Days != 7 || len(stats.Daily) != 7 || stats.Jobs.Total != 1 || stats.Jobs.Active != 1 || len(stats.ByRepository) != 1 {
		t.Fatalf("stats = %v", stats)
	}
	if stats.Cycle == nil || stats.Touches == nil || stats.Steward == nil || stats.PullRequests == nil || stats.MergeGate == nil || stats.MonthSpend == nil || stats.RunTime == nil || stats.WaitTime == nil {
		t.Fatalf("stats lack a section: %v", stats)
	}
	if stats.PullRequests.Opened != 0 || stats.MergeGate.Evaluated != 0 || len(stats.Steps) != 0 || len(stats.Models) != 0 || len(stats.ModelSteps) != 0 || !slices.Equal(stats.Repositories, []string{"owner/repo"}) {
		t.Fatalf("stats = %v", stats)
	}
	if stats := f.getStats(t, &jidokav1.GetStatsRequest{}); stats.Days != 14 || len(stats.Daily) != 14 {
		t.Fatalf("default range: days = %d, daily = %d", stats.Days, len(stats.Daily))
	}
	for _, days := range []int32{-1, 91} {
		_, err := f.insightsClient().GetStats(t.Context(), withToken(connect.NewRequest(&jidokav1.GetStatsRequest{Days: days}), f.token))
		if codeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("days = %d: err = %v, want invalid_argument", days, err)
		}
	}
}

func TestGetStatsFiltersByRepositoryAndReportsModelsAndSpend(t *testing.T) {
	f := newFixture(t)
	f.server.intake.Repositories = []string{"owner/app", "owner/api"}
	ctx := t.Context()

	assignRepo := func(id, repo string) jobstore.Job {
		t.Helper()
		request := promptJob(id)
		request.Repository, request.Title = repo, "T "+id
		request.Work = &jidokav1.CreateJobRequest_Prompt{Prompt: "Do it"}
		created, err := f.createJob(t, f.token, request)
		if err != nil {
			t.Fatal(err)
		}
		job, err := f.store.Job(ctx, created.Job.Id)
		if err != nil {
			t.Fatal(err)
		}
		return job
	}
	complete := func(job jobstore.Job, merged bool, gate *jobs.MergeGate, stages ...runnerv1.StageResult) {
		t.Helper()
		if _, err := f.store.QueueRun(ctx, job.ID, runnerv1.StepsHarness, nil, 0); err != nil {
			t.Fatal(err)
		}
		claim, err := f.store.ClaimRun(ctx, "runner-1", []string{runnerv1.StepsHarness}, time.Now().Add(time.Hour), func(_ runstore.Run, cand jobstore.Job) bool { return cand.ID == job.ID }, nil)
		if err != nil || claim == nil {
			t.Fatalf("claim = %v, err = %v", claim, err)
		}
		tokens, cost := runnerv1.Totals(stages)
		now := time.Now().UTC()
		ended := prOpened(1, "", gate)
		ended.PR.OpenedAt = now
		if merged {
			ended.Report.Outcome = runnerv1.OutcomeNoChange
			ended.PR.Merged, ended.PR.ChangedAt = true, now
		}
		if _, _, err := f.store.CompleteRun(ctx, runstore.Completion{RunID: claim.Run.ID, Status: runs.Succeeded, Tokens: tokens, Cost: cost, Stages: stages}, ended, nil, nil); err != nil {
			t.Fatal(err)
		}
	}

	appJob := assignRepo("r-app", "owner/app")
	apiJob := assignRepo("r-api", "owner/api")
	tok1, cost1 := int64(10_000), 1.25
	tok2 := int64(25_000)
	complete(appJob, true, &jobs.MergeGate{Decision: "approve", Risk: "low", Reason: "Small test-backed fix."},
		runnerv1.StageResult{Name: "implement", State: string(runs.Succeeded), DurationMillis: 40_000, Tokens: &tok1, Cost: &cost1, Agents: []runnerv1.Agent{{Name: "coder", Harness: "claude", Model: "claude-opus-5-5"}}},
		runnerv1.StageResult{Name: "review", State: string(runs.Succeeded), DurationMillis: 20_000, Tokens: &tok2, CostUnknown: true, Agents: []runnerv1.Agent{{Name: "review", Harness: "agy", Model: "gemini-4-neon-high"}}})
	tok3, cost3 := int64(5_000), 0.50
	complete(apiJob, false, &jobs.MergeGate{Decision: "human_review", Risk: "high", Reason: "Tripwire: touches auth middleware."},
		runnerv1.StageResult{Name: "implement", State: string(runs.Succeeded), DurationMillis: 15_000, Tokens: &tok3, Cost: &cost3, Agents: []runnerv1.Agent{{Name: "coder", Harness: "claude", Model: "claude-opus-5-5"}}})

	spend := func(stats *jidokav1.GetStatsResponse) float64 { return stats.MonthSpend.CostUsd }
	perMergedPR := func(stats *jidokav1.GetStatsResponse) float64 {
		if stats.CostPerMergedPr == nil {
			return -1
		}
		return *stats.CostPerMergedPr
	}

	all := f.getStats(t, &jidokav1.GetStatsRequest{Days: 7})
	if all.Jobs.Total != 2 || len(all.Repositories) != 2 || len(all.Models) != 2 || len(all.ModelSteps) != 2 || all.CostUsd != 1.75 || all.CostUnknown != 1 || spend(all) != 1.75 || perMergedPR(all) != 1.75 {
		t.Fatalf("all = %v", all)
	}
	if want := (&jidokav1.MergeGateTotals{Evaluated: 2, Approved: 1, HeldTripwire: 1, LowRisk: 1, HighRisk: 1, Agreement: &jidokav1.Agreement{}}); !proto.Equal(all.MergeGate, want) {
		t.Fatalf("all merge_gate = %v", all.MergeGate)
	}

	app := f.getStats(t, &jidokav1.GetStatsRequest{Days: 7, Repository: "owner/app"})
	if app.Repository != "owner/app" || len(app.Repositories) != 2 || app.Jobs.Total != 1 || app.CostUsd != 1.25 || app.CostUnknown != 1 || spend(app) != 1.25 || perMergedPR(app) != 1.25 || len(app.Models) != 2 {
		t.Fatalf("app = %v", app)
	}
	if want := (&jidokav1.MergeGateTotals{Evaluated: 1, Approved: 1, LowRisk: 1, Agreement: &jidokav1.Agreement{}}); !proto.Equal(app.MergeGate, want) {
		t.Fatalf("app merge_gate = %v", app.MergeGate)
	}

	api := f.getStats(t, &jidokav1.GetStatsRequest{Days: 7, Repository: "owner/api"})
	if api.Repository != "owner/api" || api.Jobs.Total != 1 || api.CostUsd != 0.50 || api.CostUnknown != 0 || api.CostPerMergedPr != nil || len(api.Models) != 1 || api.Models[0].Harness != "claude" {
		t.Fatalf("api = %v", api)
	}
	if want := (&jidokav1.MergeGateTotals{Evaluated: 1, HeldTripwire: 1, HighRisk: 1, Agreement: &jidokav1.Agreement{}}); !proto.Equal(api.MergeGate, want) {
		t.Fatalf("api merge_gate = %v", api.MergeGate)
	}
}
