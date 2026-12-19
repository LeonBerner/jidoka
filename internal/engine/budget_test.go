package engine

import (
	"reflect"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/orchestrator"
	"github.com/LeonBerner/jidoka/internal/runs"
)

func budgetedEngine(t *testing.T, tokens int64) *Engine {
	t.Helper()
	e := newEngine(t)
	pipeline := retryingPipeline("default", factory.Retry{RunFailed: every(2, time.Minute)})
	pipeline.Budget = &runnerv1.Budget{Tokens: &tokens}
	e.Factory.Pipelines["default"] = pipeline
	return e
}

// A run gets what the job's budget has left, and spends from it: a job whose
// runs spent all of it fails before its next run starts, and never retries.
func TestARunSpendsFromItsJobsBudgetUntilNoneIsLeft(t *testing.T) {
	e := budgetedEngine(t, 1000)
	job := newJob(t, e, jobstore.NewJob{})
	run := assignRun(t, e)
	if want := (&runnerv1.Budget{Tokens: new(int64(1000))}); !reflect.DeepEqual(run.Budget, want) {
		t.Fatalf("budget = %v, want %v", run.Budget, want)
	}
	complete(t, e, run.RunID, runnerv1.Completion{State: string(runs.Failed), Error: "exit status 1", Tokens: new(int64(600)), Cost: new(0.5)})
	if got := jobOf(t, e, job.ID); got.Spent != (runnerv1.Spend{Tokens: 600, USD: 0.5}) || got.State != jobs.Working {
		t.Fatalf("job after a failed run = %+v", got)
	}

	later(e, time.Minute)
	run = assignRun(t, e)
	if *run.Budget.Tokens != 400 {
		t.Fatalf("the retry got %v, want what is left, 400 tokens", run.Budget)
	}
	complete(t, e, run.RunID, runnerv1.Completion{State: string(runs.Failed), Error: "exit status 1", Tokens: new(int64(400))})

	later(e, 2*time.Minute)
	noRunQueued(t, e, "the job spent its budget")
	got := jobOf(t, e, job.ID)
	want := &runnerv1.OverBudget{Scope: runnerv1.ScopeJob, Unit: runnerv1.UnitTokens, Limit: 1000, Spent: 1000}
	if got.State != jobs.Failed || !reflect.DeepEqual(got.OverBudget, want) || got.Retried[jobs.RunFailed] != 2 {
		t.Fatalf("job = %+v, want failed over %+v after two retries", got.Job, want)
	}
	if message := lastMessage(t, e, job.ID); message != "Over budget: the job has spent 1k tokens of its 1k tokens, so the run did not start. Run again with a higher budget to carry on." {
		t.Fatalf("message = %q", message)
	}
}

// The runner caps a run at what the job's budget had left, so a run that goes
// over it is reported against the whole budget and all the job spent.
func TestARunOverTheJobsBudgetFailsTheJobAtOnce(t *testing.T) {
	e := budgetedEngine(t, 1000)
	job := newJob(t, e, jobstore.NewJob{})
	run := assignRun(t, e)
	complete(t, e, run.RunID, runnerv1.Completion{State: string(runs.Failed), Error: "exit status 1", Tokens: new(int64(300))})
	later(e, time.Minute)
	run = assignRun(t, e)
	complete(t, e, run.RunID, runnerv1.Completion{
		State: string(runs.Failed), Error: "step implement: over budget", Tokens: new(int64(800)),
		OverBudget: &runnerv1.OverBudget{Scope: runnerv1.ScopeJob, Unit: runnerv1.UnitTokens, Limit: 700, Spent: 800, Step: "implement"},
	})
	got := jobOf(t, e, job.ID)
	want := &runnerv1.OverBudget{Scope: runnerv1.ScopeJob, Unit: runnerv1.UnitTokens, Limit: 1000, Spent: 1100, Step: "implement"}
	if got.State != jobs.Failed || !reflect.DeepEqual(got.OverBudget, want) {
		t.Fatalf("job = %+v, want failed over %+v", got.Job, want)
	}
	if message := lastMessage(t, e, job.ID); message != "Over budget: implement spent 1.1k tokens of the job's 1k tokens. Run again with a higher budget to carry on." {
		t.Fatalf("message = %q", message)
	}

	// A person runs it again with a higher budget, which the job keeps, and
	// its spend starts again from nothing.
	if _, err := e.Signal(t.Context(), job.ID, orchestrator.Rerun{By: "ana", Budget: &runnerv1.Budget{Tokens: new(int64(5000))}}); err != nil {
		t.Fatal(err)
	}
	run = assignRun(t, e)
	if *run.Budget.Tokens != 5000 {
		t.Fatalf("budget after running again = %v, want 5000 tokens", run.Budget)
	}
	if got := jobOf(t, e, job.ID); got.OverBudget != nil || got.Spent != (runnerv1.Spend{}) {
		t.Fatalf("job after running again = %+v", got.Job)
	}
}

func TestACompletionOverAnUnknownBudgetIsRefused(t *testing.T) {
	e := newEngine(t)
	newJob(t, e, jobstore.NewJob{})
	run := assignRun(t, e)
	err := e.Complete(t.Context(), run.RunID, runnerv1.Completion{
		State: string(runs.Failed), OverBudget: &runnerv1.OverBudget{Scope: "project", Unit: runnerv1.UnitTokens, Limit: 1, Spent: 2},
	})
	if err == nil {
		t.Fatal("a completion over a budget of no known scope was accepted")
	}
}
