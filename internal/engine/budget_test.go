package engine

import (
	"context"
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

// dailyBudgets gives owner/repo a project budget and the automation nightly
// its own.
func dailyBudgets(project, automation *runnerv1.Budget) func(context.Context, jobstore.Job) (*runnerv1.Budget, *runnerv1.Budget, error) {
	return func(_ context.Context, job jobstore.Job) (*runnerv1.Budget, *runnerv1.Budget, error) {
		var mine, its *runnerv1.Budget
		if job.Repo == "owner/repo" {
			mine = project
		}
		if job.Source == "schedule:nightly" {
			its = automation
		}
		return mine, its, nil
	}
}

func spend(t *testing.T, e *Engine, tokens int64, cost float64) {
	t.Helper()
	run := assignRun(t, e)
	complete(t, e, run.RunID, runnerv1.Completion{State: string(runs.Succeeded), Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Done."}, Tokens: &tokens, Cost: &cost})
}

// A project's runs spend from its daily budget, and once today's runs have
// spent it, a run of the project fails its job before it starts. Another
// project's runs and yesterday's spend from nothing of it.
func TestAProjectsDailyBudgetStopsItsRunsForTheDay(t *testing.T) {
	e := newEngine(t)
	e.DailyBudgets = dailyBudgets(&runnerv1.Budget{USD: new(5.0)}, nil)
	newJob(t, e, jobstore.NewJob{Repo: "owner/other", Title: "elsewhere"})
	spend(t, e, 100, 9)
	newJob(t, e, jobstore.NewJob{Title: "first"})
	spend(t, e, 100, 3)
	newJob(t, e, jobstore.NewJob{Title: "second"})
	spend(t, e, 100, 2.5)

	third := newJob(t, e, jobstore.NewJob{Title: "third"})
	noRunQueued(t, e, "today's runs spent the project's daily budget")
	got := jobOf(t, e, third.ID)
	want := &runnerv1.OverBudget{Scope: runnerv1.ScopeProject, Unit: runnerv1.UnitUSD, Limit: 5, Spent: 5.5}
	if got.State != jobs.Failed || !reflect.DeepEqual(got.OverBudget, want) {
		t.Fatalf("job = %+v, want failed over %+v", got.Job, want)
	}
	if message := lastMessage(t, e, third.ID); message != "Over budget: the project has spent $5.50 of its daily $5.00 today (UTC), so the run did not start. Run again tomorrow, or once someone raises the daily budget." {
		t.Fatalf("message = %q", message)
	}

	later(e, 24*time.Hour)
	tomorrow := newJob(t, e, jobstore.NewJob{Title: "tomorrow"})
	if run := assignRun(t, e); run.JobID != tomorrow.ID {
		t.Fatalf("the next day's run is for %s, want %s", run.JobID, tomorrow.ID)
	}
}

// An automation's runs spend from its own daily budget, which a job a person
// started in the same project leaves alone.
func TestAnAutomationsDailyBudgetStopsOnlyItsJobs(t *testing.T) {
	e := newEngine(t)
	e.DailyBudgets = dailyBudgets(nil, &runnerv1.Budget{Tokens: new(int64(1000))})
	newJob(t, e, jobstore.NewJob{Source: "schedule:nightly", Title: "monday"})
	spend(t, e, 1000, 0)

	nightly := newJob(t, e, jobstore.NewJob{Source: "schedule:nightly", Title: "again"})
	noRunQueued(t, e, "today's runs spent the automation's daily budget")
	want := &runnerv1.OverBudget{Scope: runnerv1.ScopeAutomation, Unit: runnerv1.UnitTokens, Limit: 1000, Spent: 1000}
	if got := jobOf(t, e, nightly.ID); got.State != jobs.Failed || !reflect.DeepEqual(got.OverBudget, want) {
		t.Fatalf("job = %+v, want failed over %+v", got.Job, want)
	}
	person := newJob(t, e, jobstore.NewJob{Title: "by hand"})
	if run := assignRun(t, e); run.JobID != person.ID {
		t.Fatalf("run is for %s, want the person's job %s", run.JobID, person.ID)
	}
}

// An automation's budget caps each of its jobs in place of the pipeline's.
func TestAnAutomationsBudgetCapsItsJobs(t *testing.T) {
	e := budgetedEngine(t, 1000)
	newJob(t, e, jobstore.NewJob{Source: "schedule:nightly", Budget: &runnerv1.Budget{Tokens: new(int64(300)), USD: new(1.0)}})
	run := assignRun(t, e)
	if want := (&runnerv1.Budget{Tokens: new(int64(300)), USD: new(1.0)}); !reflect.DeepEqual(run.Budget, want) {
		t.Fatalf("budget = %v, want %v", run.Budget, want)
	}
}
