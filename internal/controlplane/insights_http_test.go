package controlplane_test

import (
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/controlplane"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/runs"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

func statsOf(t *testing.T, p *planetest.Plane, request *jidokav1.GetStatsRequest) *jidokav1.GetStatsResponse {
	t.Helper()
	return planetest.Must(t, p.Operator.Insights.GetStats, request)
}

func merges(t *testing.T, p *planetest.Plane, id string, number int) {
	t.Helper()
	p.GitHub.SetBranchPR("jidoka/"+id, number, "MERGED", false)
	p.WaitForState(t, id, jidokav1.JobState_JOB_STATE_DONE)
}

func TestGetLedger(t *testing.T) {
	p := planetest.Start(t, planetest.Options{Intervals: controlplane.Intervals{PullRequests: 10 * time.Millisecond}})
	runner := p.NewRunner(t, "runner-1")
	merged := func(key string, number int, cost *float64) {
		t.Helper()
		job := p.StartJob(t, planetest.NewJob(key))
		p.GitHub.SetBranchPR("jidoka/"+job.Id, number, "OPEN", false)
		completion := planetest.Succeeded("Opened a pull request.")
		completion.Report.Outcome, completion.Cost = runnerv1.OutcomePRReady, cost
		runner.Complete(t, runner.Next(t).RunID, completion)
		p.WaitForState(t, job.Id, jidokav1.JobState_JOB_STATE_PR_READY)
		merges(t, p, job.Id, number)
	}
	says := func(name string, request *jidokav1.GetLedgerRequest, want *jidokav1.GetLedgerResponse) {
		t.Helper()
		if got := planetest.Must(t, p.Operator.Insights.GetLedger, request); !proto.Equal(got, want) {
			t.Fatalf("%s = %v, want %v", name, got, want)
		}
	}
	since := timestamppb.New(time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC))

	open := p.StartJob(t, planetest.NewJob("open"))
	says("a ledger with no merged pull request", &jidokav1.GetLedgerRequest{Repository: "owner/repo", Since: since}, &jidokav1.GetLedgerResponse{})
	if _, err := cancel(t, p, open.Id); err != nil {
		t.Fatal(err)
	}

	merged("costed", 7, new(4.0))
	if _, err := p.Stores.Database.Pool().ExecContext(t.Context(), `UPDATE jobs SET human_commits=3 WHERE merged_at IS NOT NULL`); err != nil {
		t.Fatal(err)
	}
	merged("unknown-1", 8, nil)
	merged("unknown-2", 9, nil)
	want := &jidokav1.GetLedgerResponse{MergedPullRequests: 3, HumanCommits: new(3.0), HumanCommitsUnknownPullRequests: 2, CostUsd: new(4.0), CostUnknownPullRequests: 2}
	says("a ledger for one repository", &jidokav1.GetLedgerRequest{Repository: "owner/repo", Since: since}, want)
	says("a ledger for all time and every repository", &jidokav1.GetLedgerRequest{}, want)
}

func TestGetStats(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	p.StartJob(t, planetest.NewJob("r1"))
	stats := statsOf(t, p, &jidokav1.GetStatsRequest{Days: 7})
	if stats.Days != 7 || len(stats.Daily) != 7 || stats.Jobs.Total != 1 || stats.Jobs.Active != 1 || len(stats.ByRepository) != 1 {
		t.Fatalf("stats = %v", stats)
	}
	if stats.Cycle == nil || stats.Touches == nil || stats.Steward == nil || stats.PullRequests == nil || stats.MergeGate == nil || stats.MonthSpend == nil || stats.RunTime == nil || stats.WaitTime == nil {
		t.Fatalf("stats lack a section: %v", stats)
	}
	if stats.PullRequests.Opened != 0 || stats.MergeGate.Evaluated != 0 || len(stats.Steps) != 0 || len(stats.Models) != 0 || len(stats.ModelSteps) != 0 || !slices.Equal(stats.Repositories, []string{"owner/repo"}) {
		t.Fatalf("stats = %v", stats)
	}
	if stats := statsOf(t, p, &jidokav1.GetStatsRequest{}); stats.Days != 14 || len(stats.Daily) != 14 {
		t.Fatalf("default range: days = %d, daily = %d", stats.Days, len(stats.Daily))
	}
	for _, days := range []int32{-1, 91} {
		if _, err := planetest.Call(t, p.Operator.Insights.GetStats, &jidokav1.GetStatsRequest{Days: days}); planetest.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("days = %d: err = %v, want invalid_argument", days, err)
		}
	}
}

func TestGetStatsFiltersByRepositoryAndReportsModelsAndSpend(t *testing.T) {
	p := planetest.Start(t, judging(planetest.Options{
		Config:    func(settings *config.Config) { settings.GitHub.Repositories = []string{"owner/app", "owner/api"} },
		Intervals: controlplane.Intervals{PullRequests: 10 * time.Millisecond},
	}))
	p.GitHub.SetChecks([]map[string]string{{"name": "test", "bucket": "pending"}})
	runner := p.NewRunner(t, "runner-1")
	ends := func(repository string, number int, handed runnerv1.Ship, stages ...runnerv1.StageResult) string {
		t.Helper()
		request := planetest.NewJob(repository)
		request.Repository = repository
		job := p.StartJob(t, request)
		p.GitHub.SetBranchPR("jidoka/"+job.Id, number, "OPEN", false)
		completion := planetest.Succeeded("Opened a pull request.")
		completion.Report.Outcome, completion.Stages = runnerv1.OutcomePRReady, stages
		var spent contract.Spend
		var cost *float64
		for _, stage := range stages {
			spent = spent.Add(contract.SpendOf(stage.Tokens, stage.Cost))
			if stage.Cost != nil {
				cost = &spent.USD
			}
		}
		completion.Tokens, completion.Cost = &spent.Tokens, cost
		runner.Complete(t, runner.Next(t).RunID, completion)
		judged := runner.Next(t)
		handed.Head = judged.HeadSHA
		completion = planetest.Succeeded("Judged the pull request.")
		completion.Report.Outcome, completion.Ship, completion.Tokens, completion.Cost = runnerv1.OutcomePRReady, &handed, new(int64(0)), new(0.0)
		runner.Complete(t, judged.RunID, completion)
		return p.WaitForState(t, job.Id, jidokav1.JobState_JOB_STATE_PR_READY).Job.Id
	}
	ran := func(name, agent, harness, model string, seconds, tokens int64) runnerv1.StageResult {
		return runnerv1.StageResult{Name: name, State: string(runs.Succeeded), DurationMillis: seconds * 1000, Tokens: &tokens, Agents: []runnerv1.Agent{{Name: agent, ReportedOptions: runnerv1.ReportedOptions{Harness: harness, Model: model}}}}
	}
	costs := func(stage runnerv1.StageResult, cost float64) runnerv1.StageResult {
		stage.Cost = &cost
		return stage
	}
	unpriced := ran("review", "review", "agy", "gemini-4-neon-high", 20, 25_000)
	unpriced.CostUnknown = true

	approved := ends("owner/app", 7, runnerv1.Ship{Verdict: runnerv1.ReviewAccepted, MergeGateDecision: contract.GateApprove, MergeGateRisk: contract.RiskLow, MergeGateReason: "Small test-backed fix."},
		costs(ran("implement", "coder", "claude", "claude-opus-5-5", 40, 10_000), 1.25), unpriced)
	merges(t, p, approved, 7)
	ends("owner/api", 8, runnerv1.Ship{Verdict: runnerv1.ReviewAccepted, MergeGateDecision: "human_review", MergeGateRisk: "high", MergeGateReason: "Tripwire: touches auth middleware."},
		costs(ran("implement", "coder", "claude", "claude-opus-5-5", 15, 5_000), 0.50))

	spend := func(stats *jidokav1.GetStatsResponse) float64 { return stats.MonthSpend.CostUsd }
	perMergedPR := func(stats *jidokav1.GetStatsResponse) float64 {
		if stats.CostPerMergedPr == nil {
			return -1
		}
		return *stats.CostPerMergedPr
	}

	all := statsOf(t, p, &jidokav1.GetStatsRequest{Days: 7})
	if all.Jobs.Total != 2 || len(all.Repositories) != 2 || len(all.Models) != 2 || len(all.ModelSteps) != 2 || all.CostUsd != 1.75 || all.CostUnknown != 1 || spend(all) != 1.75 || perMergedPR(all) != 1.75 {
		t.Fatalf("all = %v", all)
	}
	if want := (&jidokav1.MergeGateTotals{Evaluated: 2, Approved: 1, HeldTripwire: 1, LowRisk: 1, HighRisk: 1, Agreement: &jidokav1.Agreement{Agreed: 1}}); !proto.Equal(all.MergeGate, want) {
		t.Fatalf("all merge_gate = %v", all.MergeGate)
	}

	app := statsOf(t, p, &jidokav1.GetStatsRequest{Days: 7, Repository: "owner/app"})
	if app.Repository != "owner/app" || len(app.Repositories) != 2 || app.Jobs.Total != 1 || app.CostUsd != 1.25 || app.CostUnknown != 1 || spend(app) != 1.25 || perMergedPR(app) != 1.25 || len(app.Models) != 2 {
		t.Fatalf("app = %v", app)
	}
	if want := (&jidokav1.MergeGateTotals{Evaluated: 1, Approved: 1, LowRisk: 1, Agreement: &jidokav1.Agreement{Agreed: 1}}); !proto.Equal(app.MergeGate, want) {
		t.Fatalf("app merge_gate = %v", app.MergeGate)
	}

	api := statsOf(t, p, &jidokav1.GetStatsRequest{Days: 7, Repository: "owner/api"})
	if api.Repository != "owner/api" || api.Jobs.Total != 1 || api.CostUsd != 0.50 || api.CostUnknown != 0 || api.CostPerMergedPr != nil || len(api.Models) != 1 || api.Models[0].Harness != "claude" {
		t.Fatalf("api = %v", api)
	}
	if want := (&jidokav1.MergeGateTotals{Evaluated: 1, HeldTripwire: 1, HighRisk: 1, Agreement: &jidokav1.Agreement{}}); !proto.Equal(api.MergeGate, want) {
		t.Fatalf("api merge_gate = %v", api.MergeGate)
	}
}
