package sources

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/engine/enginetest"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/factory/live"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/record"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

func everyoneMayStart(context.Context, string) (bool, error) { return true, nil }

type clockedSchedule struct {
	schedule *Schedule
	store    *jobstore.Store
	saved    *factory.Store
	now      time.Time
}

func newSchedule(t *testing.T, expression string) *clockedSchedule {
	t.Helper()
	db := databasetest.OpenSQLite(t)
	store := jobstore.New(db)
	saved := factory.NewStore(db, store)
	automation := factory.Automation{Name: "nightly", Repo: "owner/repo", Pipeline: "maintainer", Prompt: "THE PROMPT", Schedule: expression, Timezone: "UTC"}
	pipelines := map[string]factory.Pipeline{"maintainer": {Name: "maintainer"}, "default": {Name: "default"}, "neon": {Name: "neon"}}
	intake := &Intake{Orchestrator: enginetest.New(t, engine.Options{Store: store}), Store: store, FactoryStore: saved, Live: connected(live.Settings{Factory: &factory.Factory{Pipelines: pipelines, Automations: []factory.Automation{automation}}}, "owner/repo", "owner/other")}
	c := &clockedSchedule{schedule: NewSchedule(intake, everyoneMayStart, nil), store: store, saved: saved, now: time.Date(2026, 3, 1, 8, 0, 0, 0, time.UTC)}
	c.schedule.Now = func() time.Time { return c.now }
	store.SetClock(c.schedule.Now)
	saved.SetClock(c.schedule.Now)
	return c
}

func (c *clockedSchedule) poll(t *testing.T) {
	t.Helper()
	if err := c.schedule.Poll(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func (c *clockedSchedule) jobs(t *testing.T) []record.Job {
	t.Helper()
	listed, err := c.store.ListJobs(t.Context(), record.JobFilter{})
	if err != nil {
		t.Fatal(err)
	}
	return listed
}

func TestFirstSightWaitsForTheNextOccurrence(t *testing.T) {
	c := newSchedule(t, "0 9 * * *")
	c.poll(t)
	c.now = c.now.Add(30 * time.Minute)
	c.poll(t)
	if got := c.jobs(t); len(got) != 0 {
		t.Fatalf("jobs = %+v", got)
	}
	c.now = time.Date(2026, 3, 1, 9, 0, 10, 0, time.UTC)
	c.poll(t)
	got := c.jobs(t)
	if len(got) != 1 || got[0].Source != "schedule:nightly" || got[0].Origin != record.OriginSchedule || got[0].Agent != "maintainer" || got[0].Repo != "owner/repo" || got[0].CreatedBy != "schedule" {
		t.Fatalf("jobs = %+v", got)
	}
	entries, _ := c.store.Entries(t.Context(), got[0].ID)
	if entries[0].Body != "THE PROMPT" {
		t.Fatalf("entries = %+v", entries)
	}
}

func endAll(t *testing.T, c *clockedSchedule) {
	t.Helper()
	for _, job := range c.jobs(t) {
		if job.State == jobs.Working {
			if _, err := c.store.Cancel(t.Context(), job.ID, "test"); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestMissedOccurrencesCollapseIntoOne(t *testing.T) {
	c := newSchedule(t, "0 9 * * *")
	c.poll(t)
	c.store.SetCursor(t.Context(), scheduleCursor, "nightly", c.now)
	c.now = c.now.Add(5 * 24 * time.Hour)
	c.poll(t)
	endAll(t, c)
	c.poll(t)
	if got := c.jobs(t); len(got) != 1 {
		t.Fatalf("jobs = %+v", got)
	}
}

func TestNoJobStartsWhileTheLastIsActive(t *testing.T) {
	c := newSchedule(t, "0 9 * * *")
	c.poll(t)
	c.now = time.Date(2026, 3, 1, 9, 0, 1, 0, time.UTC)
	c.poll(t)
	c.now = c.now.Add(48 * time.Hour)
	c.poll(t)
	if got := c.jobs(t); len(got) != 1 {
		t.Fatalf("jobs = %+v", got)
	}
	endAll(t, c)
	c.poll(t)
	if got := c.jobs(t); len(got) != 2 {
		t.Fatalf("the due run never started: %+v", got)
	}
}

func TestRunNowReturnsTheActiveJob(t *testing.T) {
	c := newSchedule(t, "0 9 * * *")
	first, created, err := c.schedule.RunNow(t.Context(), "nightly", "alice", jobs.ActsForUser("alice"), RunOverrides{})
	if err != nil || !created || first.CreatedBy != "alice" {
		t.Fatalf("job = %+v, created = %v, err = %v", first, created, err)
	}
	again, created, err := c.schedule.RunNow(t.Context(), "nightly", "bob", jobs.ActsForUser("bob"), RunOverrides{})
	if err != nil || created || again.ID != first.ID {
		t.Fatalf("job = %+v, created = %v, err = %v", again, created, err)
	}
	if _, _, err := c.schedule.RunNow(t.Context(), "missing", "alice", jobs.ActsForUser("alice"), RunOverrides{}); !errors.Is(err, record.ErrNotFound) {
		t.Fatalf("error = %v", err)
	}
}

func TestRunNowStartsAnAutomationWithABrokenSchedule(t *testing.T) {
	c := newSchedule(t, "no cron line")
	if _, created, err := c.schedule.RunNow(t.Context(), "nightly", "alice", jobs.ActsForUser("alice"), RunOverrides{}); err != nil || !created {
		t.Fatalf("created = %v, err = %v", created, err)
	}
}

func TestAnotherPipelineDropsTheInputsOfTheLast(t *testing.T) {
	c := newSchedule(t, "0 9 * * *")
	c.schedule.Intake.load(map[string]factory.Pipeline{
		"deploy": {Name: "deploy", Inputs: map[string]factory.Input{"environment": {}}},
		"audit":  {Name: "audit"},
	})
	if _, err := c.saved.CreateAutomation(t.Context(), factory.Automation{Name: "ship", Repo: "owner/repo", Pipeline: "deploy", Vars: map[string]string{"environment": "staging"}, Prompt: "Ship."}); err != nil {
		t.Fatal(err)
	}
	job, _, err := c.schedule.RunNow(t.Context(), "ship", "alice", jobs.ActsForUser("alice"), RunOverrides{Pipeline: new("audit")})
	if err != nil || len(job.Vars) != 0 {
		t.Fatalf("vars = %v, err = %v", job.Vars, err)
	}
}

func TestRunNowPromptOverrideAppliesOnlyToThatRun(t *testing.T) {
	c := newSchedule(t, "0 9 * * *")
	custom, created, err := c.schedule.RunNow(t.Context(), "nightly", "alice", jobs.ActsForUser("alice"), RunOverrides{Prompt: new("ONE-OFF PROMPT")})
	if err != nil || !created {
		t.Fatalf("job = %+v, created = %v, err = %v", custom, created, err)
	}
	entries, err := c.store.Entries(t.Context(), custom.ID)
	if err != nil || len(entries) != 1 || entries[0].Body != "ONE-OFF PROMPT" {
		t.Fatalf("entries = %+v, err = %v", entries, err)
	}
	endAll(t, c)
	c.now = c.now.Add(time.Second)

	statuses, err := c.schedule.Status(t.Context())
	if err != nil || len(statuses) != 1 || statuses[0].Prompt != "THE PROMPT" {
		t.Fatalf("statuses = %+v, err = %v", statuses, err)
	}
	saved, created, err := c.schedule.RunNow(t.Context(), "nightly", "alice", jobs.ActsForUser("alice"), RunOverrides{})
	if err != nil || !created {
		t.Fatalf("job = %+v, created = %v, err = %v", saved, created, err)
	}
	entries, err = c.store.Entries(t.Context(), saved.ID)
	if err != nil || len(entries) != 1 || entries[0].Body != "THE PROMPT" {
		t.Fatalf("entries = %+v, err = %v", entries, err)
	}
}

func TestStatusShowsNextDueAndLastJob(t *testing.T) {
	c := newSchedule(t, "0 9 * * *")
	statuses, err := c.schedule.Status(t.Context())
	if err != nil || len(statuses) != 1 || statuses[0].LastJob != nil || statuses[0].Schedule != "0 9 * * *" || statuses[0].Timezone != "UTC" || statuses[0].Prompt != "THE PROMPT" || statuses[0].Saved {
		t.Fatalf("statuses = %+v, err = %v", statuses, err)
	}
	if want := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC); statuses[0].NextDue == nil || !statuses[0].NextDue.Equal(want) {
		t.Fatalf("next = %v", statuses[0].NextDue)
	}
	job, _, err := c.schedule.RunNow(t.Context(), "nightly", "alice", jobs.ActsForUser("alice"), RunOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.store.CannotRun(t.Context(), job.ID, "Could not reach the API"); err != nil {
		t.Fatal(err)
	}
	statuses, err = c.schedule.Status(t.Context())
	if err != nil || statuses[0].LastJob == nil || statuses[0].LastJob.ID != job.ID || !strings.Contains(statuses[0].LastJob.Outcome, "Could not reach") {
		t.Fatalf("statuses = %+v, err = %v", statuses, err)
	}
}

func TestStoredManualAutomationAndRunOverrides(t *testing.T) {
	c := newSchedule(t, "0 9 * * *")
	if _, err := c.saved.CreateAutomation(t.Context(), factory.Automation{
		Name:         "adhoc-audit",
		Repo:         "owner/app",
		Pipeline:     "default",
		AgentOptions: contract.AgentOptions{Harness: "claude", Model: "opus"},
		RunsOn:       []string{"gpu", "vpc"},
		Prompt:       "Audit security.",
	}); err != nil {
		t.Fatal(err)
	}

	c.poll(t)
	c.now = c.now.Add(24 * time.Hour)
	c.poll(t)
	for _, job := range c.jobs(t) {
		if job.Source == "schedule:adhoc-audit" {
			t.Fatalf("manual automation should not be started by Poll: %+v", job)
		}
	}

	statuses, err := c.schedule.Status(t.Context())
	if err != nil || len(statuses) != 2 {
		t.Fatalf("statuses = %+v, err = %v", statuses, err)
	}
	if statuses[0].Name != "adhoc-audit" || !statuses[0].Saved || statuses[0].NextDue != nil || statuses[0].Schedule != "" || statuses[0].Harness != "claude" || statuses[0].Model != "opus" || !slices.Equal(statuses[0].RunsOn, []string{"gpu", "vpc"}) {
		t.Fatalf("manual status = %+v", statuses[0])
	}

	job, created, err := c.schedule.RunNow(t.Context(), "adhoc-audit", "alice", jobs.ActsForUser("alice"), RunOverrides{
		Repo:     new("owner/other"),
		Pipeline: new("neon"),
		Options:  contract.AgentOptionChanges{Harness: new("codex")},
		Prompt:   new("Audit auth only."),
	})
	if err != nil || !created {
		t.Fatalf("run = %+v, %v, %v", job, created, err)
	}
	if job.Repo != "owner/other" || job.Agent != "neon" || job.Harness != "codex" || job.Model != "" || !slices.Equal(job.RunsOn, []string{"gpu", "vpc"}) {
		t.Fatalf("job overrides = %+v", job)
	}
}

func TestARunOverridesItsAutomationsEffortAndAdvisor(t *testing.T) {
	c := newSchedule(t, "0 9 * * *")
	saved := contract.AgentOptions{Harness: "claude", Model: "sonnet", Effort: "high", Advisor: "opus"}
	if _, err := c.saved.CreateAutomation(t.Context(), factory.Automation{Name: "audit", Repo: "owner/other", Pipeline: "default", AgentOptions: saved, Prompt: "Audit."}); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name      string
		overrides RunOverrides
		want      contract.AgentOptions
	}{
		{"nothing", RunOverrides{}, saved},
		{"another effort", RunOverrides{Options: contract.AgentOptionChanges{Effort: new("low")}}, contract.AgentOptions{Harness: "claude", Model: "sonnet", Effort: "low", Advisor: "opus"}},
		{"neither", RunOverrides{Options: contract.AgentOptionChanges{Effort: new(""), Advisor: new("")}}, contract.AgentOptions{Harness: "claude", Model: "sonnet"}},
		{"another harness", RunOverrides{Options: contract.AgentOptionChanges{Harness: new("codex")}}, contract.AgentOptions{Harness: "codex"}},
		{"the pipeline's harness", RunOverrides{Options: contract.AgentOptionChanges{Harness: new("")}}, contract.AgentOptions{}},
	} {
		job, created, err := c.schedule.RunNow(t.Context(), "audit", "alice", jobs.ActsForUser("alice"), test.overrides)
		if err != nil || !created || job.AgentOptions != test.want {
			t.Errorf("%s: override = %+v, created = %v, err = %v, want %+v", test.name, job.AgentOptions, created, err, test.want)
		}
		if _, err := c.store.Cancel(t.Context(), job.ID, "test"); err != nil {
			t.Fatal(err)
		}
		c.now = c.now.Add(time.Second)
	}
	if _, _, err := c.schedule.RunNow(t.Context(), "audit", "alice", jobs.ActsForUser("alice"), RunOverrides{Options: contract.AgentOptionChanges{Effort: new("ultra")}}); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("a level claude does not take: err = %v", err)
	}
}

func TestDisconnectedProjectStopsScheduledAndManualRuns(t *testing.T) {
	c := newSchedule(t, "0 9 * * *")
	c.schedule.Intake.load(map[string]factory.Pipeline{"default": {Name: "default"}})
	c.schedule.Intake.connect()

	if err := c.saved.AddProject(t.Context(), "owner/dynamic", "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.saved.CreateAutomation(t.Context(), factory.Automation{
		Name:     "nightly-dynamic",
		Repo:     "owner/dynamic",
		Pipeline: "default",
		Prompt:   "Check dynamic repo.",
		Schedule: "0 9 * * *",
		Timezone: "UTC",
	}); err != nil {
		t.Fatal(err)
	}

	c.poll(t)
	if removed, err := c.saved.RemoveProject(t.Context(), "owner/dynamic", func([]factory.Project) error { return nil }); err != nil || !removed {
		t.Fatalf("remove project = %v, %v", removed, err)
	}

	c.now = time.Date(2026, 3, 1, 9, 0, 10, 0, time.UTC)
	if err := c.schedule.Poll(t.Context()); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("Poll err = %v, want ErrInvalidRequest", err)
	}
	if got := c.jobs(t); len(got) != 0 {
		t.Fatalf("disconnected scheduled poll created jobs: %+v", got)
	}
	if _, _, err := c.schedule.RunNow(t.Context(), "nightly-dynamic", "alice", jobs.ActsForUser("alice"), RunOverrides{}); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("RunNow err = %v, want ErrInvalidRequest", err)
	}
	if got := c.jobs(t); len(got) != 0 {
		t.Fatalf("disconnected RunNow created jobs: %+v", got)
	}
}

func TestAnAutomationsJobsGetItsBudget(t *testing.T) {
	c := newSchedule(t, "0 9 * * *")
	budget, daily := &runnerv1.Budget{Tokens: new(int64(300_000))}, &runnerv1.Budget{USD: new(20.0)}
	automations := c.schedule.fileAutomations()
	automations[0].Budget, automations[0].DailyBudget = budget, daily
	job, created, err := c.schedule.RunNow(t.Context(), "nightly", "alice", jobs.ActsForUser("alice"), RunOverrides{})
	if err != nil || !created || !factory.BudgetsEqual(job.Budget, budget) {
		t.Fatalf("job budget = %v, created = %v, err = %v, want %v", job.Budget, created, err, budget)
	}
	statuses, err := c.schedule.Status(t.Context())
	if err != nil || !factory.BudgetsEqual(statuses[0].Budget, budget) || !factory.BudgetsEqual(statuses[0].DailyBudget, daily) {
		t.Fatalf("statuses = %+v, err = %v", statuses, err)
	}
}
