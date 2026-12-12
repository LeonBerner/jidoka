package runstore_test

import (
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

func TestEndedListsTheRunsThatEndedInTheWindowWithWhatTheyUsed(t *testing.T) {
	f := open(t)
	coder := []runnerv1.Agent{{Name: "coder", Harness: "claude", Model: "opus"}}
	tokens, cost, stageTokens, stageCost := int64(100), 1.5, int64(40), 0.25

	earlier := f.running("job-1", "runner-1")
	f.now = f.now.Add(time.Hour)
	if err := f.finish(completion(earlier, runs.Succeeded, nil, nil)); err != nil {
		t.Fatal(err)
	}

	since := f.now.Add(time.Hour)
	f.now = since
	atSince := f.running("job-1", "runner-1")
	if err := f.finish(completion(atSince, runs.Failed, &tokens, &cost)); err != nil {
		t.Fatal(err)
	}

	// A run that reported no total takes the sums of its stages, and a stage that
	// ran no agent, or was skipped, is not an agent stage.
	f.now = f.now.Add(time.Hour)
	unreported := f.running("job-2", "runner-1")
	f.now = f.now.Add(30 * time.Minute)
	finish := completion(unreported, runs.Succeeded, nil, nil)
	finish.Stages = []runnerv1.StageResult{
		{Name: "checkout", Kind: "step", State: string(runs.Succeeded)},
		{Name: "implement", Kind: "agent", State: string(runs.Succeeded), Tokens: &stageTokens, Cost: &stageCost, Agents: coder, DurationMillis: 900},
		{Name: "review", Kind: "agent", State: string(runs.Failed), Tokens: new(int64(2)), CostUnknown: true, Agents: coder},
		{Name: "publish", Kind: "agent", State: runnerv1.StageSkipped, Agents: coder},
	}
	if err := f.finish(finish); err != nil {
		t.Fatal(err)
	}
	f.running("job-3", "runner-1")

	ended, err := f.store.Ended(t.Context(), since)
	if err != nil || len(ended) != 2 || ended[0].ID != atSince || ended[1].ID != unreported {
		t.Fatalf("ended = %+v, err = %v, want the run at the window's start and the later one, and neither the earlier nor the running", ended, err)
	}
	if run := ended[0]; run.JobID != "job-1" || run.Status != runs.Failed || run.Tokens != 100 || run.Cost == nil || *run.Cost != 1.5 || run.CostUnknown || len(run.AgentStages) != 0 || run.StartedAt == nil || !run.EndedAt.Equal(since) {
		t.Fatalf("run at the window's start = %+v", run)
	}
	run := ended[1]
	if run.Tokens != 42 || run.Cost == nil || *run.Cost != 0.25 || !run.CostUnknown || len(run.AgentStages) != 2 {
		t.Fatalf("run without totals = %+v, want the sums of its stages", run)
	}
	if stage := run.AgentStages[0]; stage.Name != "implement" || stage.State != runs.Succeeded || *stage.Tokens != 40 || *stage.Cost != 0.25 || stage.CostUnknown || stage.DurationMillis != 900 || len(stage.Agents) != 1 || stage.Agents[0].Name != coder[0].Name || stage.Agents[0].Harness != coder[0].Harness || stage.Agents[0].Model != coder[0].Model {
		t.Fatalf("implement stage = %+v", stage)
	}
	if stage := run.AgentStages[1]; stage.Name != "review" || stage.State != runs.Failed || stage.Cost != nil || !stage.CostUnknown {
		t.Fatalf("review stage = %+v", stage)
	}

	if all, err := f.store.Ended(t.Context(), since.Add(time.Nanosecond)); err != nil || len(all) != 1 || all[0].ID != unreported {
		t.Fatalf("ended after the window's start = %+v, err = %v", all, err)
	}
}

func TestTotalsByJobAddUpWhatTheRunsReportedAndNothingElse(t *testing.T) {
	f := open(t)
	tokens, cost, stageTokens := int64(100), 1.5, int64(7)

	first := f.running("job-1", "runner-1")
	if err := f.finish(completion(first, runs.Succeeded, &tokens, &cost)); err != nil {
		t.Fatal(err)
	}
	second := f.running("job-1", "runner-1")
	if err := f.finish(completion(second, runs.Succeeded, &tokens, nil)); err != nil {
		t.Fatal(err)
	}
	// A run's stages are not added in: only what the run itself reported counts.
	third := f.running("job-2", "runner-1")
	finish := completion(third, runs.Succeeded, nil, nil)
	finish.Stages = []runnerv1.StageResult{{Name: "implement", Kind: "agent", State: string(runs.Succeeded), Tokens: &stageTokens}}
	if err := f.finish(finish); err != nil {
		t.Fatal(err)
	}

	totals, err := f.store.TotalsByJob(t.Context(), []string{"job-1", "job-2", "job-none"})
	if err != nil || len(totals) != 2 {
		t.Fatalf("totals = %+v, err = %v", totals, err)
	}
	if total := totals["job-1"]; total.Tokens != 200 || total.Cost == nil || *total.Cost != 1.5 {
		t.Fatalf("job-1 = %+v", total)
	}
	if total := totals["job-2"]; total.Tokens != 0 || total.Cost != nil {
		t.Fatalf("job-2 = %+v", total)
	}
	if none, err := f.store.TotalsByJob(t.Context(), nil); err != nil || len(none) != 0 {
		t.Fatalf("totals of no jobs = %+v, err = %v", none, err)
	}
}

func TestChangesByJobKeepTheFirstBaseAndTheLatestChange(t *testing.T) {
	f := open(t)
	firstBase, laterBase := "1111111111111111111111111111111111111111", "2222222222222222222222222222222222222222"

	first := f.running("job-1", "runner-1")
	finish := completion(first, runs.Failed, nil, nil)
	finish.Change = &runnerv1.Change{BaseSHA: firstBase, Files: 1, Additions: 2}
	if err := f.finish(finish); err != nil {
		t.Fatal(err)
	}
	// A run that measured nothing, such as one that failed before checkout, does not count.
	unmeasured := f.running("job-1", "runner-1")
	if err := f.finish(completion(unmeasured, runs.Failed, nil, nil)); err != nil {
		t.Fatal(err)
	}
	latest := f.running("job-1", "runner-1")
	finish = completion(latest, runs.Succeeded, nil, nil)
	finish.Change = &runnerv1.Change{BaseSHA: laterBase, Files: 3, Additions: 10, Deletions: 4}
	if err := f.finish(finish); err != nil {
		t.Fatal(err)
	}
	nothing := f.running("job-2", "runner-1")
	if err := f.finish(completion(nothing, runs.Succeeded, nil, nil)); err != nil {
		t.Fatal(err)
	}

	changes, err := f.store.ChangesByJob(t.Context(), []string{"job-1", "job-2"})
	if err != nil || len(changes) != 1 {
		t.Fatalf("changes = %+v, err = %v, want job-1 alone", changes, err)
	}
	want := runstore.JobChange{FirstBaseSHA: firstBase, Latest: runnerv1.Change{BaseSHA: laterBase, Files: 3, Additions: 10, Deletions: 4}}
	if got := changes["job-1"]; got != want {
		t.Fatalf("job-1 = %+v, want %+v", got, want)
	}
}

func TestRanByJobCountsOnlyTheTimeEachRunSpentRunning(t *testing.T) {
	f := open(t)
	start := f.now

	queued := f.enqueue("job-1", "claude")
	f.now = start.Add(10 * time.Minute)
	f.claim(queued.ID, "runner-1")
	f.now = start.Add(40 * time.Minute)
	tokens, cost := int64(900), 1.25
	if err := f.finish(completion(queued.ID, runs.Succeeded, &tokens, &cost)); err != nil {
		t.Fatal(err)
	}
	// A run still going counts up to now.
	f.now = start.Add(2 * time.Hour)
	going := f.running("job-1", "runner-1")
	f.enqueue("job-2", "claude")

	now := start.Add(2*time.Hour + 5*time.Minute)
	ran, err := f.store.RanByJob(t.Context(), []string{"job-1", "job-2"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := ran["job-2"]; ok || len(ran) != 1 {
		t.Fatalf("ran = %+v, want job-1 alone: a run that never started is not in it", ran)
	}
	if len(ran["job-1"]) != 2 {
		t.Fatalf("job-1 = %+v, want its two runs that started", ran["job-1"])
	}
	first, second := ran["job-1"][0], ran["job-1"][1]
	if first.ID != queued.ID || first.Ran != 30*time.Minute || first.Tokens != 900 || first.Cost == nil || *first.Cost != 1.25 {
		t.Fatalf("job-1 = %+v, want the first run's 30m, 900 tokens and $1.25 first", ran["job-1"])
	}
	if second.ID != going || second.Ran != 5*time.Minute || second.Tokens != 0 || second.Cost != nil {
		t.Fatalf("the run still going = %+v, want its 5m so far and nothing reported", second)
	}
}

// completion is the end of the run with runID.
func completion(runID string, status runs.State, tokens *int64, cost *float64) runstore.Completion {
	return runstore.Completion{RunID: runID, Status: status, Tokens: tokens, Cost: cost}
}
