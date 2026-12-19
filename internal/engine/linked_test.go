package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
	"github.com/LeonBerner/jidoka/internal/sources"
)

// A home plans a change and starts a linked job in each project it touches.
func linkedFactorySources() map[string]string {
	return map[string]string{
		"pipelines/plan.yaml": `description: Plan a change across projects.
inputs:
  area:
    description: Where the change is
    default: web
steps:
  - name: plan
    run: "true"
  - name: approve
    gate:
      message: Start these jobs?
  - name: start-work
    trigger:
      from: jobs.json
      pipelines: [change, careful]
      max: 3
`,
		"pipelines/change.yaml": `description: Change one project.
steps:
  - name: change
    run: "true"
`,
		"pipelines/careful.yaml": `description: Change one project, with a reference.
inputs:
  reference:
    description: The reference
steps:
  - name: change
    run: "true"
`,
	}
}

type linkedSetup struct {
	store  *jobstore.Store
	intake *sources.Intake
	eng    *engine.Engine
	clock  *time.Time
	// forge holds each linked job's pull request, and projects the projects
	// of acme/home, which a test may change.
	forge    *forgetest.Forge
	projects []string
	// issue, when set, is the issue of acme/home the plan works on.
	issue int
	// atGate, when set, is jobs.json as the gate shows it, which the trigger
	// step's report then differs from.
	atGate string
	// restart makes a new engine on the same database, as a control plane
	// that restarted would.
	restart func()
	// starts is how often each linked job's key was asked for, and fail lets
	// a test fail a start after it made the job, as a crash would.
	mu     sync.Mutex
	starts map[string]int
	fail   func(key string, attempt int) error
}

func newLinkedSetup(t *testing.T) *linkedSetup {
	t.Helper()
	db := databasetest.OpenSQLite(t)
	runStore := runstore.New(db)
	store := jobstore.New(db, runStore)
	fac, err := factory.FromSources(linkedFactorySources())
	if err != nil {
		t.Fatal(err)
	}
	// The outbox's rows are written at the wall clock's time, so the engine's
	// runs a little ahead of it to find them due.
	now := time.Now().Add(time.Minute)
	setup := &linkedSetup{store: store, clock: &now, starts: map[string]int{}, forge: forgetest.New(), projects: []string{"acme/storefront", "acme/payments-api"}}
	setup.intake = &sources.Intake{
		Orchestrator:    engine.New(engine.Options{Store: store}),
		Store:           store,
		FactoryStore:    factory.NewStore(db, store),
		DefaultPipeline: "plan",
		Repositories:    []string{"acme/home", "acme/storefront", "acme/payments-api", "acme/other"},
		Pipelines:       fac.Pipeline,
	}
	setup.restart = func() {
		setup.eng = engine.New(engine.Options{
			Store:      store,
			Runs:       runStore,
			Snapshots:  setup.intake.FactoryStore,
			Factory:    fac,
			RunTimeout: 30 * time.Minute,
			Log:        testLog{t},
			Clock:      func() time.Time { return *setup.clock },
			Forges:     setup.forge.Forges(),
			Projects: func(_ context.Context, repo string) ([]string, error) {
				if repo == "acme/home" {
					return slices.Clone(setup.projects), nil
				}
				return nil, nil
			},
			Trigger: func(ctx context.Context, req engine.TriggerRequest) (jobstore.Job, bool, error) {
				setup.mu.Lock()
				setup.starts[req.Key]++
				attempt := setup.starts[req.Key]
				setup.mu.Unlock()
				job, created, err := setup.intake.Trigger(ctx, sources.TriggerRequest{
					Key: req.Key, Pipeline: req.Pipeline, Repo: req.Repo, Title: req.Title, Prompt: req.Prompt,
					Vars: req.Vars, ParentJobID: req.ParentJobID, MergeSHA: req.MergeSHA, SourceURL: req.SourceURL, By: req.By,
					Later: req.Later,
				})
				if err == nil && setup.fail != nil {
					err = setup.fail(req.Key, attempt)
				}
				return job, created, err
			},
		})
	}
	setup.restart()
	return setup
}

// plan starts a job in the home and runs it to the trigger step, which reports
// jobs. It returns the parent.
func (s *linkedSetup) plan(t *testing.T, status runs.State, linked ...runnerv1.LinkedJob) (jobstore.Job, error) {
	t.Helper()
	ctx := t.Context()
	var parent jobstore.Job
	var err error
	if s.issue > 0 {
		s.forge.SetIssue("acme/home", s.issue, forge.Issue{Title: "Add a currency field everywhere", Body: "Prices need a currency."})
		s.intake.SetForges(s.forge.Forges())
		parent, _, err = s.intake.Assign(ctx, sources.AssignRequest{Key: "plan-1", Repo: "acme/home", Pipeline: "plan", IssueNumber: s.issue}, "alice")
	} else {
		parent, _, err = s.intake.Run(ctx, sources.RunRequest{Key: "plan-1", Pipeline: "plan", Vars: map[string]string{"repo": "acme/home"}, Prompt: "Add a currency field everywhere", Origin: jobstore.OriginAPI}, "alice")
	}
	if err != nil {
		t.Fatal(err)
	}
	engine.AdvanceJobs(t, s.eng, parent.ID)
	request, err := s.eng.Assign(ctx, "runner-1", runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}})
	if err != nil || request == nil {
		t.Fatalf("assign = %+v, %v", request, err)
	}
	if request.ResumeFromStep == "" {
		// The first run pauses at the gate, and the run after it starts the jobs.
		if err := s.eng.Complete(ctx, request.RunID, runnerv1.Completion{
			State: string(runs.Waiting), GateStep: "approve",
			Checkpoint: &runnerv1.Checkpoint{FailedStep: "approve", ControlFiles: map[string]string{"jobs.json": s.shown(t, linked)}},
			Stages: []runnerv1.StageResult{
				{Name: "plan", Kind: "step", State: "succeeded"},
				{Name: "approve", Kind: "gate", State: runnerv1.StageWaiting},
				{Name: "start-work", Kind: "trigger", State: runnerv1.StageSkipped},
			},
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.store.ApproveGate(ctx, parent.ID, "alice", "go", "start-work", ""); err != nil {
			t.Fatal(err)
		}
		engine.AdvanceJobs(t, s.eng, parent.ID)
		if request, err = s.eng.Assign(ctx, "runner-1", runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}}); err != nil || request == nil || request.ResumeFromStep != "start-work" {
			t.Fatalf("resumed run = %+v, %v", request, err)
		}
	}
	completion := runnerv1.Completion{
		State:    string(status),
		Report:   &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Started the work."},
		Triggers: []runnerv1.TriggerRequest{{Step: "start-work", Jobs: linked}},
		Stages: []runnerv1.StageResult{
			{Name: "plan", Kind: "step", State: runnerv1.StageSkipped, Outcome: runnerv1.StageOutcomeResumed},
			{Name: "approve", Kind: "gate", State: runnerv1.StageSkipped, Outcome: runnerv1.StageOutcomeResumed},
			{Name: "start-work", Kind: "trigger", State: "succeeded"},
		},
	}
	err = s.eng.Complete(ctx, request.RunID, completion)
	return parent, err
}

// shown is jobs.json as it stood at the gate: the jobs the trigger step
// reports, unless the test changes it after the gate with atGate.
func (s *linkedSetup) shown(t *testing.T, linked []runnerv1.LinkedJob) string {
	t.Helper()
	if s.atGate != "" {
		return s.atGate
	}
	if linked == nil {
		linked = []runnerv1.LinkedJob{}
	}
	body, err := json.Marshal(linked)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

// message is the job's last message.
func (s *linkedSetup) message(t *testing.T, jobID string) string {
	t.Helper()
	entries, err := s.store.Entries(t.Context(), jobID)
	if err != nil {
		t.Fatal(err)
	}
	for index := len(entries) - 1; index >= 0; index-- {
		if entries[index].Kind == jobstore.EntryMessage {
			return entries[index].Body
		}
	}
	return ""
}

func (s *linkedSetup) children(t *testing.T, parentID string) []jobstore.Job {
	t.Helper()
	if err := s.eng.Deliver(t.Context()); err != nil {
		t.Fatal(err)
	}
	children, err := s.store.ChildJobs(t.Context(), parentID)
	if err != nil {
		t.Fatal(err)
	}
	slices.SortFunc(children, func(a, b jobstore.Job) int { return strings.Compare(a.Repo, b.Repo) })
	return children
}

func TestATriggerStartsLinkedJobsInTheHomesProjects(t *testing.T) {
	s := newLinkedSetup(t)
	parent, err := s.plan(t, runs.Succeeded,
		runnerv1.LinkedJob{Repo: "acme/payments-api", Title: "Return the currency", Prompt: "Add `currency` to GET /prices."},
		runnerv1.LinkedJob{Repo: "https://github.com/ACME/storefront", Prompt: "Show the currency next to each price.", Pipeline: "careful", Vars: map[string]string{"reference": "PAY-12"}},
	)
	if err != nil {
		t.Fatal(err)
	}
	children := s.children(t, parent.ID)
	if len(children) != 2 {
		t.Fatalf("children = %+v, want 2 (starts %v)", children, s.starts)
	}
	payments, storefront := children[0], children[1]
	if payments.Repo != "acme/payments-api" || payments.Agent != "change" || payments.Title != "Return the currency" || payments.ParentJobID != parent.ID {
		t.Fatalf("payments-api job = %+v", payments)
	}
	if storefront.Repo != "acme/storefront" || storefront.Agent != "careful" || storefront.Title != "Show the currency next to each price." || !maps.Equal(storefront.Vars, map[string]string{"reference": "PAY-12"}) {
		t.Fatalf("storefront job = %+v", storefront)
	}
	entries, err := s.store.Entries(t.Context(), payments.ID)
	if err != nil || len(entries) == 0 || entries[0].Body != "Add `currency` to GET /prices." {
		t.Fatalf("payments-api prompt = %+v, %v", entries, err)
	}
	if got, _ := s.store.Job(t.Context(), parent.ID); got.State == jobs.Failed {
		t.Fatalf("parent failed: %s", s.message(t, parent.ID))
	}
}

func TestATriggerWithAnEmptyListStartsNothingAndPasses(t *testing.T) {
	s := newLinkedSetup(t)
	parent, err := s.plan(t, runs.Succeeded)
	if err != nil {
		t.Fatal(err)
	}
	if children := s.children(t, parent.ID); len(children) != 0 {
		t.Fatalf("children = %+v", children)
	}
	if got, _ := s.store.Job(t.Context(), parent.ID); got.State == jobs.Failed {
		t.Fatalf("parent failed: %s", s.message(t, parent.ID))
	}
}

// One entry the control plane refuses stops them all, and fails the job with why.
func TestALinkedJobThatIsRefusedStartsNone(t *testing.T) {
	good := runnerv1.LinkedJob{Repo: "acme/storefront", Prompt: "Show the currency."}
	for name, test := range map[string]struct {
		entries []runnerv1.LinkedJob
		want    string
	}{
		"a repository outside the home":  {[]runnerv1.LinkedJob{good, {Repo: "acme/other", Prompt: "x"}}, "acme/other is neither acme/home nor a project"},
		"a repository that is no name":   {[]runnerv1.LinkedJob{good, {Repo: "../../etc", Prompt: "x"}}, "is neither acme/home"},
		"a pipeline the step leaves out": {[]runnerv1.LinkedJob{good, {Repo: "acme/home", Prompt: "x", Pipeline: "plan"}}, `pipeline "plan" is not one step start-work allows (change, careful)`},
		"a required input missing":       {[]runnerv1.LinkedJob{good, {Repo: "acme/payments-api", Prompt: "x", Pipeline: "careful"}}, "reference"},
		"an input the pipeline lacks":    {[]runnerv1.LinkedJob{good, {Repo: "acme/payments-api", Prompt: "x", Vars: map[string]string{"area": "api"}}}, "unknown vars: area"},
		"the reserved repo input":        {[]runnerv1.LinkedJob{good, {Repo: "acme/payments-api", Prompt: "x", Vars: map[string]string{"repo": "acme/other"}}}, `var "repo" is reserved`},
		"no prompt":                      {[]runnerv1.LinkedJob{good, {Repo: "acme/payments-api"}}, "entry 2: prompt is required"},
		"more than max":                  {[]runnerv1.LinkedJob{good, good, good, good}, "asks for 4 linked jobs, and step start-work allows at most 3"},
		"more than max under an entry":   {[]runnerv1.LinkedJob{good, {Repo: "acme/payments-api", Prompt: "x", OnMerge: []runnerv1.LinkedJob{good, good}}}, "asks for 4 linked jobs, and step start-work allows at most 3"},
		"an entry under one outside":     {[]runnerv1.LinkedJob{{Repo: "acme/payments-api", Prompt: "x", OnMerge: []runnerv1.LinkedJob{{Repo: "acme/other", Prompt: "y"}}}}, "jobs.json entry 1 on_merge 1: acme/other is neither acme/home"},
		"a pipeline under one left out":  {[]runnerv1.LinkedJob{{Repo: "acme/payments-api", Prompt: "x", OnPR: []runnerv1.LinkedJob{{Repo: "acme/storefront", Prompt: "y", Pipeline: "plan"}}}}, `jobs.json entry 1 on_pr 1: pipeline "plan" is not one`},
	} {
		t.Run(name, func(t *testing.T) {
			s := newLinkedSetup(t)
			parent, err := s.plan(t, runs.Succeeded, test.entries...)
			if err != nil {
				t.Fatal(err)
			}
			if children := s.children(t, parent.ID); len(children) != 0 {
				t.Fatalf("children = %+v, want none", children)
			}
			got, err := s.store.Job(t.Context(), parent.ID)
			if err != nil {
				t.Fatal(err)
			}
			if message := s.message(t, parent.ID); got.State != jobs.Failed || !strings.Contains(message, test.want) || !strings.Contains(message, "start-work") {
				t.Fatalf("parent = %s: %q, want failed saying %q", got.State, message, test.want)
			}
			if got.RetryAt != nil {
				t.Fatalf("the job retries at %v", got.RetryAt)
			}
			runList, err := s.eng.Runs.ForJob(t.Context(), parent.ID)
			if err != nil {
				t.Fatal(err)
			}
			last := runList[len(runList)-1]
			if last.Status != runs.Failed || last.FailedStep != "start-work" {
				t.Fatalf("last run = %s at %q", last.Status, last.FailedStep)
			}
		})
	}
}

// A crash after the first linked job started, before its delivery was recorded,
// starts it once and the second one too.
func TestACrashBetweenTwoLinkedJobsStartsEachOnce(t *testing.T) {
	s := newLinkedSetup(t)
	s.fail = func(key string, attempt int) error {
		if strings.HasSuffix(key, ":start-work:0") && attempt == 1 {
			return errors.New("the control plane stopped")
		}
		return nil
	}
	parent, err := s.plan(t, runs.Succeeded,
		runnerv1.LinkedJob{Repo: "acme/payments-api", Prompt: "Return the currency."},
		runnerv1.LinkedJob{Repo: "acme/storefront", Prompt: "Show the currency."},
	)
	if err != nil {
		t.Fatal(err)
	}
	if children := s.children(t, parent.ID); len(children) != 2 {
		t.Fatalf("after the crash, children = %d", len(children))
	}
	*s.clock = s.clock.Add(time.Hour)
	children := s.children(t, parent.ID)
	if len(children) != 2 || children[0].Repo != "acme/payments-api" || children[1].Repo != "acme/storefront" {
		t.Fatalf("children = %+v", children)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, count := range s.starts {
		want := 1
		if strings.HasSuffix(key, ":start-work:0") {
			want = 2
		}
		if count != want {
			t.Errorf("%s was asked for %d times, want %d", key, count, want)
		}
	}
}

type testLog struct{ t *testing.T }

func (l testLog) Write(p []byte) (int, error) {
	l.t.Log(strings.TrimSpace(string(p)))
	return len(p), nil
}

// A step between the gate and the trigger may not change the jobs a person
// approved.
func TestJobsThatChangedAfterTheGateShowedThemStartNone(t *testing.T) {
	for name, atGate := range map[string]string{
		"another entry": `[{"repo":"acme/storefront","prompt":"Show the currency."}]`,
		"an empty list": `[]`,
		"another repo":  `[{"repo":"acme/storefront","prompt":"Show the currency."},{"repo":"acme/home","prompt":"Add currency."}]`,
	} {
		t.Run(name, func(t *testing.T) {
			s := newLinkedSetup(t)
			s.atGate = atGate
			parent, err := s.plan(t, runs.Succeeded,
				runnerv1.LinkedJob{Repo: "acme/storefront", Prompt: "Show the currency."},
				runnerv1.LinkedJob{Repo: "acme/payments-api", Prompt: "Add currency."},
			)
			if err != nil {
				t.Fatal(err)
			}
			if children := s.children(t, parent.ID); len(children) != 0 {
				t.Fatalf("children = %+v, want none", children)
			}
			got, err := s.store.Job(t.Context(), parent.ID)
			if err != nil {
				t.Fatal(err)
			}
			if message := s.message(t, parent.ID); got.State != jobs.Failed || !strings.Contains(message, "jobs.json changed after gate approve showed it") {
				t.Fatalf("parent = %s: %q", got.State, message)
			}
		})
	}
}

// The gate shows the jobs the trigger after it would start, as the file stood
// when the run paused.
func TestAGateShowsTheJobsTheTriggerAfterItWouldStart(t *testing.T) {
	fac, err := factory.FromSources(linkedFactorySources())
	if err != nil {
		t.Fatal(err)
	}
	pipeline, _ := fac.Pipeline("plan")
	shown := engine.GateTriggers(pipeline, &runnerv1.Checkpoint{FailedStep: "approve", ControlFiles: map[string]string{
		"jobs.json": `[{"repo":"acme/storefront","title":"Show it","prompt":"Show the currency.","on_merge":[{"repo":"acme/home","prompt":"Document it."}]}]`,
	}})
	if len(shown) != 1 || shown[0].Step != "start-work" || shown[0].From != "jobs.json" || len(shown[0].Jobs) != 1 || shown[0].Jobs[0].Repo != "acme/storefront" || len(shown[0].Jobs[0].OnMerge) != 1 {
		t.Fatalf("shown = %+v", shown)
	}
	for name, test := range map[string]struct {
		checkpoint *runnerv1.Checkpoint
		want       engine.GateTrigger
	}{
		"no file yet":   {&runnerv1.Checkpoint{FailedStep: "approve"}, engine.GateTrigger{Step: "start-work", From: "jobs.json", Missing: true}},
		"a broken file": {&runnerv1.Checkpoint{FailedStep: "approve", ControlFiles: map[string]string{"jobs.json": "{"}}, engine.GateTrigger{Step: "start-work", From: "jobs.json"}},
	} {
		t.Run(name, func(t *testing.T) {
			got := engine.GateTriggers(pipeline, test.checkpoint)
			if len(got) != 1 || got[0].Missing != test.want.Missing || (got[0].Invalid == "") == (name == "a broken file") || got[0].Jobs != nil {
				t.Fatalf("shown = %+v", got)
			}
		})
	}
	if got := engine.GateTriggers(pipeline, &runnerv1.Checkpoint{FailedStep: "plan"}); got != nil {
		t.Fatalf("a checkpoint at a step that is no gate shows %+v", got)
	}
}
