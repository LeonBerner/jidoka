package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/runs"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fleet"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	"github.com/LeonBerner/jidoka/internal/harness"
	"github.com/LeonBerner/jidoka/internal/insights"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

func fakeForge(e *Engine) *forgetest.Forge {
	if fake, ok := e.Forges[forge.GitHubHost].(*forgetest.Forge); ok {
		return fake
	}
	fake := forgetest.New()
	e.Forges = fake.Forges()
	return fake
}

func reviewsAt(times ...time.Time) []forge.Review {
	reviews := make([]forge.Review, len(times))
	for i, at := range times {
		reviews[i] = forge.Review{Login: fmt.Sprintf("person%d", i), SubmittedAt: at}
	}
	return reviews
}

func newEngine(t *testing.T) *Engine {
	t.Helper()
	db := databasetest.OpenSQLite(t)
	runStore := runstore.New(db)
	store := jobstore.New(db, runStore)
	return New(Options{
		Store:      store,
		Runs:       runStore,
		Snapshots:  factory.NewStore(db, store),
		Fleet:      fleet.New(db, runStore),
		Factory:    &factory.Factory{Pipelines: map[string]factory.Pipeline{"default": testPipeline()}},
		RunTimeout: time.Hour,
		Handle:     "jidoka-bot",
	})
}

// A field that job leaves empty takes alice's request on owner/repo through the API. An empty
// source key takes one that the test's other jobs of the same source, repository and title share.
func newJob(t *testing.T, e *Engine, job jobstore.NewJob) jobstore.Job {
	t.Helper()
	job.Source = cmp.Or(job.Source, "api")
	job.Repo = cmp.Or(job.Repo, "owner/repo")
	job.Title = cmp.Or(job.Title, "Title")
	job.Body = cmp.Or(job.Body, "THE REQUEST")
	job.Agent = cmp.Or(job.Agent, "default")
	job.CreatedBy = cmp.Or(job.CreatedBy, "alice")
	job.SourceKey = cmp.Or(job.SourceKey, strings.Join([]string{"key", t.Name(), job.Source, job.Repo, job.Title}, ":"))
	created, _, err := e.Store.CreateJob(t.Context(), job)
	if err != nil {
		t.Fatal(err)
	}
	return created
}

// advance takes each job's workflow steps until the job waits, as its workflow
// does. A step that moves the job on is followed by the next at once.
func advance(t *testing.T, e *Engine, jobIDs ...string) {
	t.Helper()
	for _, id := range jobIDs {
		for range maxSteps {
			next, err := e.Advance(t.Context(), id)
			if err != nil {
				t.Fatalf("advance job %s: %v", id, err)
			}
			if next.Ended || next.Wait > 0 {
				break
			}
		}
	}
}

func expireLeases(t *testing.T, e *Engine) {
	t.Helper()
	if err := e.expireLeases(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func queueRuns(t *testing.T, e *Engine) {
	t.Helper()
	live, err := e.Store.LiveJobs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range live {
		if awaiting(jobOf(t, e, id)) == awaitRun {
			advance(t, e, id)
		}
	}
}

// assign returns nil when no run is due.
func assign(t *testing.T, e *Engine) *runnerv1.RunRequest {
	t.Helper()
	request, err := e.Assign(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}})
	if err != nil {
		t.Fatal(err)
	}
	return request
}

func assignRun(t *testing.T, e *Engine) *runnerv1.RunRequest {
	t.Helper()
	queueRuns(t, e)
	request := assign(t, e)
	if request == nil {
		t.Fatal("a runner was given no run")
	}
	return request
}

func complete(t *testing.T, e *Engine, runID string, completion runnerv1.Completion) {
	t.Helper()
	if err := e.Complete(t.Context(), runID, completion); err != nil {
		t.Fatal(err)
	}
}

// testPipeline checks out and works. A pull request it opens waits for a person.
func testPipeline() factory.Pipeline {
	return factory.Pipeline{Name: "default", Steps: []runnerv1.Step{{Name: "checkout", Run: "gh repo clone", TimeoutMillis: 1000}, {Name: "work", Run: "claude -p"}}}
}

func mergingPipeline() factory.Pipeline {
	pipeline := testPipeline()
	pipeline.MergeGateRun = "merge"
	pipeline.Steps = append(pipeline.Steps, runnerv1.Step{Name: "merge", Run: "jidoka merge"})
	return pipeline
}

func newMergingEngine(t *testing.T) *Engine {
	t.Helper()
	e := newEngine(t)
	e.Factory.Pipelines["default"] = mergingPipeline()
	return e
}

// prompt is the prompt a run's steps receive: the job log.
func prompt(t *testing.T, request *runnerv1.RunRequest) string {
	t.Helper()
	return request.Prompt
}

func state(t *testing.T, e *Engine, id string) jobs.State {
	t.Helper()
	job, err := e.Store.Job(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return job.State
}

func lastMessage(t *testing.T, e *Engine, id string) string {
	t.Helper()
	entries, err := e.Store.Entries(t.Context(), id)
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

func succeed(outcome, summary string) runnerv1.Completion {
	return runnerv1.Completion{State: string(runs.Succeeded), Report: &runnerv1.Report{Outcome: outcome, Summary: summary}}
}

func TestAssignBuildsTheRunRequest(t *testing.T) {
	e := newEngine(t)
	job := newJob(t, e, jobstore.NewJob{})
	request := assignRun(t, e)
	if request.JobID != job.ID || request.Pipeline != "default" || request.Repository != "owner/repo" || request.Branch != "jidoka/"+job.ID || request.Vars["repo"] != "owner/repo" || request.Vars["auto_merge"] != "false" {
		t.Fatalf("request = %+v", request)
	}
	if request.TimeoutMillis != time.Hour.Milliseconds() || request.GitName != "jidoka-bot" || request.GitEmail != "jidoka-bot@users.noreply.github.com" {
		t.Fatalf("request = %+v", request)
	}
	if len(request.Steps) != 2 || request.Steps[0] != testPipeline().Steps[0] || request.HeadSHA != "" {
		t.Fatalf("steps = %+v, head %q", request.Steps, request.HeadSHA)
	}
	if request.ForgeToken != "" {
		t.Fatalf("a run without a GitHub App got token %q", request.ForgeToken)
	}
	if !runnerv1.ValidRunID(request.RunID) {
		t.Fatalf("run ID = %q", request.RunID)
	}
	if !strings.Contains(prompt(t, request), "THE REQUEST") {
		t.Fatalf("prompt = %q", prompt(t, request))
	}
}

func TestAssignPassesJobVarsAsRunRequestInputs(t *testing.T) {
	e := newEngine(t)
	newJob(t, e, jobstore.NewJob{
		Source:    "run",
		Origin:    jobstore.OriginAPI,
		Title:     "Deploy",
		Body:      "Deploy staging",
		Vars:      map[string]string{"environment": "staging", "branch": "release/1", "empty": ""},
		SourceKey: "run:deploy-1",
	})
	request := assignRun(t, e)
	if request.Vars["repo"] != "owner/repo" || request.Vars["auto_merge"] != "false" || len(request.Vars) != 2 {
		t.Fatalf("request.Vars = %+v, want only repo and auto_merge", request.Vars)
	}
	if request.Inputs["environment"] != "staging" || request.Inputs["branch"] != "release/1" || request.Inputs["empty"] != "" || len(request.Inputs) != 3 {
		t.Fatalf("request.Inputs = %+v", request.Inputs)
	}
}

func TestAssignGivesTheRunATokenForItsRepository(t *testing.T) {
	e := newEngine(t)
	asked := ""
	fakeForge(e).StepTokenFunc = func(_ context.Context, repository forge.RepoRef, _ forge.TokenScope) (string, error) {
		asked = repository.String()
		return "ghs_scoped", nil
	}
	newJob(t, e, jobstore.NewJob{})
	if request := assignRun(t, e); request.ForgeToken != "ghs_scoped" || asked != "owner/repo" {
		t.Fatalf("token = %q for %q", request.ForgeToken, asked)
	}
}

// A run's agents get a token of their own, which only reads. A forge that
// cannot make one leaves them none, and the run goes on.
func TestAssignGivesTheRunsAgentsATokenThatOnlyReads(t *testing.T) {
	for _, test := range []struct {
		name  string
		reads error
		want  string
	}{
		{"a forge that narrows its token", nil, "ghs_reads"},
		{"a forge that cannot", forge.ErrNoStepToken, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			e := newEngine(t)
			fakeForge(e).StepTokenFunc = func(_ context.Context, _ forge.RepoRef, scope forge.TokenScope) (string, error) {
				if scope == forge.ScopeRead {
					return "ghs_reads", test.reads
				}
				return "ghs_writes", nil
			}
			newJob(t, e, jobstore.NewJob{})
			if request := assignRun(t, e); request.ForgeToken != "ghs_writes" || request.AgentToken != test.want {
				t.Fatalf("tokens = %q and %q, want ghs_writes and %q", request.ForgeToken, request.AgentToken, test.want)
			}
		})
	}
}

// A run that outlasts its tokens gets a new one for its agents too, which only
// reads.
func TestARunTokenRefreshesTheAgentsToken(t *testing.T) {
	e := newEngine(t)
	minted := 0
	fakeForge(e).StepTokenFunc = func(_ context.Context, _ forge.RepoRef, scope forge.TokenScope) (string, error) {
		minted++
		return fmt.Sprintf("ghs_%s_%d", scope, minted), nil
	}
	newJob(t, e, jobstore.NewJob{})
	run := assignRun(t, e)
	fresh, err := e.RunToken(t.Context(), run.RunID)
	if err != nil || fresh.Token != "ghs_job_3" || fresh.Agent != "ghs_read_4" {
		t.Fatalf("fresh = %+v, err = %v", fresh, err)
	}
}

// A run names its forge's kind and API root, so the runner's steps reach a
// forge whose kind does not follow from its host.
func TestAssignNamesTheRepositorysForge(t *testing.T) {
	e := newEngine(t)
	fakeForge(e).Steps = forge.Endpoint{Kind: forge.KindForgejo, APIURL: "https://git.example.com/api/v1"}
	newJob(t, e, jobstore.NewJob{})
	if request := assignRun(t, e); request.ForgeKind != forge.KindForgejo || request.ForgeAPIURL != "https://git.example.com/api/v1" {
		t.Fatalf("forge = %q at %q", request.ForgeKind, request.ForgeAPIURL)
	}
}

// A step that could outlive its expiring token fails the run before it starts.
// A token that never expires lets the same step run.
func TestAssignRefusesAStepLongerThanAnExpiringToken(t *testing.T) {
	for _, test := range []struct {
		name     string
		lifetime time.Duration
		fails    bool
	}{
		{"expiring token", time.Hour, true},
		{"token that never expires", 0, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			e := newEngine(t)
			long := testPipeline()
			long.Steps[1].TimeoutMillis = (2 * time.Hour).Milliseconds()
			fake := fakeForge(e)
			fake.Steps = forge.Endpoint{Kind: forge.KindForgejo, TokenLifetime: test.lifetime}
			e.Reload(&factory.Factory{Pipelines: map[string]factory.Pipeline{"default": long}}, 3*time.Hour, 0, "jidoka-bot", 0, fake.Forges())
			job := newJob(t, e, jobstore.NewJob{})
			queueRuns(t, e)
			request, err := e.Assign(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{"steps"}})
			if err != nil || (request == nil) != test.fails {
				t.Fatalf("request = %+v, err = %v", request, err)
			}
			if test.fails {
				if message := lastMessage(t, e, job.ID); state(t, e, job.ID) != jobs.Failed || !strings.Contains(message, `step "work" may run 2h0m0s`) {
					t.Fatalf("message = %q", message)
				}
			}
		})
	}
}

// With a GitHub App, a run commits as the app's bot account, not as the
// configured handle. So its commits never show a person as their author.
func TestAssignCommitsAsTheAppsBotAccount(t *testing.T) {
	e := newEngine(t)
	fakeForge(e).IdentityFunc = func(context.Context) (forge.Identity, error) {
		return forge.Identity{Name: "jidokaagent[bot]", Email: "1+jidokaagent[bot]@users.noreply.github.com"}, nil
	}
	newJob(t, e, jobstore.NewJob{})
	if request := assignRun(t, e); request.GitName != "jidokaagent[bot]" || request.GitEmail != "1+jidokaagent[bot]@users.noreply.github.com" {
		t.Fatalf("git author = %q <%s>", request.GitName, request.GitEmail)
	}
}

func TestAssignFailsTheJobWhenTheAppsAccountIsUnknown(t *testing.T) {
	e := newEngine(t)
	fakeForge(e).IdentityFunc = func(context.Context) (forge.Identity, error) {
		return forge.Identity{Name: "", Email: ""}, errors.New("GitHub replied 401")
	}
	job := newJob(t, e, jobstore.NewJob{})
	queueRuns(t, e)
	if request, err := e.Assign(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{"steps"}}); err != nil || request != nil {
		t.Fatalf("request = %+v, err = %v", request, err)
	}
	if message := lastMessage(t, e, job.ID); state(t, e, job.ID) != jobs.Failed || !strings.Contains(message, "bot account") {
		t.Fatalf("message = %q", message)
	}
}

func TestAssignFailsTheJobWhenNoTokenCanBeMade(t *testing.T) {
	e := newEngine(t)
	fakeForge(e).StepTokenFunc = func(context.Context, forge.RepoRef, forge.TokenScope) (string, error) {
		return "", errors.New("the GitHub App is not installed on owner/repo")
	}
	job := newJob(t, e, jobstore.NewJob{})
	queueRuns(t, e)
	if request, err := e.Assign(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{"steps"}}); err != nil || request != nil {
		t.Fatalf("request = %+v, err = %v", request, err)
	}
	if got := state(t, e, job.ID); got != jobs.Failed {
		t.Fatalf("state = %q", got)
	}
	if message := lastMessage(t, e, job.ID); !strings.Contains(message, "not installed on owner/repo") {
		t.Fatalf("message = %q", message)
	}
}

func TestAssignFailsTheJobWhenNoForgeServesItsRepository(t *testing.T) {
	e := newEngine(t)
	fakeForge(e)
	job := newJob(t, e, jobstore.NewJob{Repo: "codeberg.org/owner/repo", SourceKey: "key:codeberg"})
	queueRuns(t, e)
	if request, err := e.Assign(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{"steps"}}); err != nil || request != nil {
		t.Fatalf("request = %+v, err = %v", request, err)
	}
	if message := lastMessage(t, e, job.ID); state(t, e, job.ID) != jobs.Failed || !strings.Contains(message, "cannot reach the repository") || !strings.Contains(message, "codeberg.org/owner/repo") {
		t.Fatalf("message = %q", message)
	}
}

func TestAPipelineTimeoutReplacesTheRunDeadline(t *testing.T) {
	e := newEngine(t)
	pipeline := testPipeline()
	pipeline.Timeout = 2 * time.Minute
	e.Factory.Pipelines["default"] = pipeline
	newJob(t, e, jobstore.NewJob{})
	if request := assignRun(t, e); request.TimeoutMillis != (2 * time.Minute).Milliseconds() {
		t.Fatalf("timeout = %d", request.TimeoutMillis)
	}
}

func TestAssignReturnsNothingWithoutMatchingWork(t *testing.T) {
	e := newEngine(t)
	newJob(t, e, jobstore.NewJob{})
	queueRuns(t, e)
	if request, err := e.Assign(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{"claude"}}); err != nil || request != nil {
		t.Fatalf("request = %v, err = %v", request, err)
	}
}

func TestRepeatedStepsQueueOneRunForAJob(t *testing.T) {
	e := newEngine(t)
	job := newJob(t, e, jobstore.NewJob{})
	for range 3 {
		advance(t, e, job.ID)
	}
	runList, err := e.Runs.ForJob(t.Context(), job.ID)
	if err != nil || len(runList) != 1 || runList[0].Status != runs.Queued || runList[0].Kind != runstore.KindAgent {
		t.Fatalf("runs = %+v, err = %v", runList, err)
	}
}

// The runner reports no_change after a step merged or left a pull request, so
// the report is labelled with what the job reached.
func TestReportIsLabelledWithWhatThePullRequestReached(t *testing.T) {
	for _, test := range []struct {
		pr   *forge.PR
		want string
	}{
		{nil, "no_change: Done"},
		{&forge.PR{Number: 42}, "pr_ready: Done"},
		{&forge.PR{Number: 42, Merged: true}, "merged: Done"},
		{&forge.PR{Number: 42, Closed: true}, "no_change: Done"},
	} {
		e := newEngine(t)
		fakeForge(e).FindPRFunc = func(context.Context, forge.RepoRef, string) (*forge.PR, error) { return test.pr, nil }
		job := newJob(t, e, jobstore.NewJob{})
		request := assignRun(t, e)
		complete(t, e, request.RunID, succeed("no_change", "Done"))
		entries, err := e.Store.Entries(t.Context(), job.ID)
		if err != nil {
			t.Fatal(err)
		}
		report := ""
		for _, entry := range entries {
			if entry.Kind == jobstore.EntryReport {
				report = entry.Body
			}
		}
		if report != test.want {
			t.Fatalf("pr %+v: report = %q, want %q", test.pr, report, test.want)
		}
		// The run's own report carries the same outcome, so the job page and
		// the API agree with the job.
		runList, err := e.Runs.ForJob(t.Context(), job.ID)
		if err != nil || len(runList) != 1 || runList[0].Report == nil || runList[0].Report.Outcome+": Done" != test.want {
			t.Fatalf("pr %+v: runs = %+v, err = %v", test.pr, runList, err)
		}
	}
}

func TestReportRows(t *testing.T) {
	found := &forge.PR{Number: 42}
	for _, test := range []struct {
		name       string
		completion runnerv1.Completion
		pr         *forge.PR
		want       jobs.State
		message    string
	}{
		{"pr ready with PR", succeed("pr_ready", "Opened"), found, jobs.PRReady, ""},
		{"pr ready without PR", succeed("pr_ready", "Opened"), nil, jobs.Failed, "Reported a PR but none is open for this branch."},
		{"pr ready with only a closed PR", succeed("pr_ready", "Opened"), &forge.PR{Number: 42, Closed: true}, jobs.Failed, "Reported a PR but none is open for this branch."},
		{"no change", succeed("no_change", "Nothing to do"), nil, jobs.Done, "Nothing to do"},
		{"no change with an open PR", succeed("no_change", "Left open: needs a decision"), found, jobs.PRReady, "Left open: needs a decision"},
		{"no change with a merged PR", succeed("no_change", "Merged"), &forge.PR{Number: 42, Merged: true}, jobs.Done, "Merged"},
		{"no change with a closed PR", succeed("no_change", "Closed"), &forge.PR{Number: 42, Closed: true}, jobs.Done, "Closed"},
		{"failed report", succeed("failed", "Tests cannot run"), nil, jobs.Failed, "Tests cannot run"},
		{"no report", runnerv1.Completion{State: string(runs.Succeeded)}, nil, jobs.Failed, "The run ended without a report: succeeded"},
		{"malformed report", succeed("complete", "old"), nil, jobs.Failed, "The run ended without a report: report outcome"},
		{"run failed", runnerv1.Completion{State: string(runs.Failed), Error: "exit 7"}, nil, jobs.Failed, "The run ended without a report: exit 7"},
		{"run failed with report", runnerv1.Completion{State: string(runs.Failed), Error: "step check: exit 1", Report: &runnerv1.Report{Outcome: runnerv1.OutcomeFailed, Summary: "Check test failed: https://ci.example.test/1"}}, found, jobs.Failed, "Check test failed: https://ci.example.test/1"},
		{"deadline", runnerv1.Completion{State: string(runs.TimedOut), Error: "command exceeded timeout"}, nil, jobs.Failed, "The run ended without a report: command exceeded"},
	} {
		t.Run(test.name, func(t *testing.T) {
			e := newEngine(t)
			fakeForge(e).FindPRFunc = func(context.Context, forge.RepoRef, string) (*forge.PR, error) { return test.pr, nil }
			job := newJob(t, e, jobstore.NewJob{})
			request := assignRun(t, e)
			complete(t, e, request.RunID, test.completion)
			got, _ := e.Store.Job(t.Context(), job.ID)
			if got.State != test.want {
				t.Fatalf("state = %s, want %s", got.State, test.want)
			}
			if message := lastMessage(t, e, job.ID); !strings.HasPrefix(message, test.message) || (test.message == "" && message != "") {
				t.Fatalf("message = %q, want %q", message, test.message)
			}
			if test.pr != nil && got.PRNumber != 42 {
				t.Fatalf("PR = %d", got.PRNumber)
			}
			merged := test.pr != nil && test.pr.Merged
			figures, err := insights.New(e.Store, e.Runs).JobFigures(t.Context(), job.ID)
			if err != nil || figures.Merged != merged || (got.PRState == jobs.PRMerged) != merged {
				t.Fatalf("merged = %v, pr state = %q, err = %v, want merged %v", figures.Merged, got.PRState, err, merged)
			}
		})
	}
}

func TestAutomationNeverWaitsForAPerson(t *testing.T) {
	for _, completion := range []runnerv1.Completion{succeed("failed", "Broken"), succeed("pr_ready", "Opened"), {State: string(runs.Failed), Error: "exit 1"}} {
		e := newEngine(t)
		job := newJob(t, e, jobstore.NewJob{Source: "schedule:nightly"})
		request := assignRun(t, e)
		complete(t, e, request.RunID, completion)
		if got := state(t, e, job.ID); got != jobs.Failed {
			t.Fatalf("%+v: state = %s", completion, got)
		}
	}
}

func TestAFailedRunWithAPatchSaysHowToRecoverTheChange(t *testing.T) {
	e := newEngine(t)
	job := newJob(t, e, jobstore.NewJob{})
	request := assignRun(t, e)
	completion := runnerv1.Completion{State: string(runs.Failed), Error: "step publish: GitHub rejected the push", Patch: []byte("Subject: [PATCH] Use Postgres\n")}
	complete(t, e, request.RunID, completion)
	want := "The run ended without a report: step publish: GitHub rejected the push. " + jobs.PatchSaved
	if message := lastMessage(t, e, job.ID); message != want {
		t.Fatalf("message = %q\nwant %q", message, want)
	}
	if body, err := e.Runs.Patch(t.Context(), request.RunID); err != nil || string(body) != string(completion.Patch) {
		t.Fatalf("patch = %q, %v", body, err)
	}
}

func TestCompleteRejectsAPatchTooLarge(t *testing.T) {
	e := newEngine(t)
	newJob(t, e, jobstore.NewJob{})
	request := assignRun(t, e)
	completion := runnerv1.Completion{State: string(runs.Failed), Patch: make([]byte, runnerv1.MaxPatchBytes+1)}
	if err := e.Complete(t.Context(), request.RunID, completion); !errors.Is(err, ErrInvalidCompletion) {
		t.Fatalf("error = %v", err)
	}
}

// A route either names its playbook or says why route.json is not valid. One
// that does neither, or both, came from no runner that read the file.
func TestCompleteRejectsARouteNoRunnerCouldHaveRead(t *testing.T) {
	e := newEngine(t)
	newJob(t, e, jobstore.NewJob{})
	request := assignRun(t, e)
	for _, route := range []runnerv1.Route{{}, {Playbook: "bug-fix", Invalid: "route.json has no reason"}, {Invalid: strings.Repeat("x", runnerv1.MaxControlFileBytes)}} {
		completion := succeed("no_change", "Done")
		completion.Route = &route
		if err := e.Complete(t.Context(), request.RunID, completion); !errors.Is(err, ErrInvalidCompletion) {
			t.Fatalf("route %.80v: error = %v", route, err)
		}
	}
}

func TestCompleteRejectsUnknownStateAndInactiveRuns(t *testing.T) {
	e := newEngine(t)
	newJob(t, e, jobstore.NewJob{})
	request := assignRun(t, e)
	if err := e.Complete(t.Context(), request.RunID, runnerv1.Completion{State: "exploded"}); !errors.Is(err, ErrInvalidCompletion) {
		t.Fatalf("error = %v", err)
	}
	complete(t, e, request.RunID, succeed("no_change", "Done"))
	if err := e.Complete(t.Context(), request.RunID, succeed("no_change", "Done")); !errors.Is(err, runstore.ErrNotActive) {
		t.Fatalf("error = %v", err)
	}
}

func TestPRLookupFailureLeavesRunActiveSoRunnerRetries(t *testing.T) {
	e := newEngine(t)
	job := newJob(t, e, jobstore.NewJob{})
	failures := 1
	fakeForge(e).FindPRFunc = func(context.Context, forge.RepoRef, string) (*forge.PR, error) {
		if failures > 0 {
			failures--
			return nil, errors.New("github is down")
		}
		return nil, nil
	}
	request := assignRun(t, e)
	if err := e.Complete(t.Context(), request.RunID, succeed("no_change", "Done")); err == nil {
		t.Fatal("lookup failure hidden")
	}
	if got := state(t, e, job.ID); got != jobs.Working {
		t.Fatalf("state = %s", got)
	}
	complete(t, e, request.RunID, succeed("no_change", "Done"))
	if got := state(t, e, job.ID); got != jobs.Done {
		t.Fatalf("state = %s", got)
	}
}

func TestStoppedRunnerRequeuesWithoutBotheringAPerson(t *testing.T) {
	e := newEngine(t)
	job := newJob(t, e, jobstore.NewJob{})
	first := assignRun(t, e)
	complete(t, e, first.RunID, runnerv1.Completion{State: string(runs.Cancelled)})
	if got := state(t, e, job.ID); got != jobs.Working {
		t.Fatalf("state = %s", got)
	}
	run, _ := e.Runs.Get(t.Context(), first.RunID)
	if run.Status != runs.Interrupted {
		t.Fatalf("status = %s", run.Status)
	}
	later(e, time.Minute)
	second := assignRun(t, e)
	if second.RunID == first.RunID {
		t.Fatal("run ID reused")
	}
}

func TestEveryJobEndsDoneOrFailed(t *testing.T) {
	for _, outcome := range []string{"pr_ready", "no_change", "failed"} {
		e := newEngine(t)
		fakeForge(e).FindPRFunc = func(context.Context, forge.RepoRef, string) (*forge.PR, error) { return &forge.PR{Number: 1}, nil }
		job := newJob(t, e, jobstore.NewJob{})
		request := assignRun(t, e)
		complete(t, e, request.RunID, succeed(outcome, "Summary"))
		if got := state(t, e, job.ID); got == jobs.Working {
			t.Fatalf("%s: the job is still working", outcome)
		}
	}
	e := newEngine(t)
	newJob(t, e, jobstore.NewJob{})
	request := assignRun(t, e)
	complete(t, e, request.RunID, succeed("needs_input", "Which API?"))
	if message := lastMessage(t, e, request.JobID); !strings.Contains(message, "report outcome \"needs_input\" is not one of") {
		t.Fatalf("message = %q", message)
	}
}

func TestMissingPipelineFailsTheJob(t *testing.T) {
	e := newEngine(t)
	job := newJob(t, e, jobstore.NewJob{})
	delete(e.Factory.Pipelines, "default")
	queueRuns(t, e)
	if got := state(t, e, job.ID); got != jobs.Failed {
		t.Fatalf("state = %s", got)
	}
	if message := lastMessage(t, e, job.ID); !strings.Contains(message, "default") {
		t.Fatalf("message = %q", message)
	}
}

func TestPipelineRemovedAfterQueueingFailsTheJob(t *testing.T) {
	e := newEngine(t)
	job := newJob(t, e, jobstore.NewJob{})
	queueRuns(t, e)
	delete(e.Factory.Pipelines, "default")
	if request, err := e.Assign(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{"steps"}}); err != nil || request != nil {
		t.Fatalf("request = %v, err = %v", request, err)
	}
	if got := state(t, e, job.ID); got != jobs.Failed {
		t.Fatalf("state = %s", got)
	}
}

func TestRunnerIsToldToStopAfterCancel(t *testing.T) {
	e := newEngine(t)
	job := newJob(t, e, jobstore.NewJob{})
	request := assignRun(t, e)
	if cancel, err := e.Heartbeat(t.Context(), request.RunID); err != nil || cancel {
		t.Fatalf("cancel = %v, err = %v", cancel, err)
	}
	if _, err := e.Store.Cancel(t.Context(), job.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	if cancel, err := e.Heartbeat(t.Context(), request.RunID); err != nil || !cancel {
		t.Fatalf("cancel = %v, err = %v", cancel, err)
	}
	complete(t, e, request.RunID, runnerv1.Completion{State: string(runs.Cancelled)})
	if got := state(t, e, job.ID); got != jobs.Cancelled {
		t.Fatalf("state = %s", got)
	}
}

func TestServingStopsAtContextEnd(t *testing.T) {
	e := newEngine(t)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { e.serve(ctx); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("engine did not stop")
	}
}

// A runner that did not say which harnesses it has gets any job.
func TestAJobGoesOnlyToARunnerWithItsHarnesses(t *testing.T) {
	e := newEngine(t)
	e.Factory = &factory.Factory{
		Pipelines: map[string]factory.Pipeline{"default": {Name: "default", Steps: []runnerv1.Step{{Name: "implement", Run: "jidoka agent implement"}, {Name: "review", Run: "jidoka agent review"}}}},
		Agents: map[string]harness.Agent{
			"implement": {Name: "implement", Harness: "claude"},
			"review":    {Name: "review", Harness: "agy"},
		},
	}
	newJob(t, e, jobstore.NewJob{Source: "web"})
	queueRuns(t, e)
	if request, err := e.Assign(t.Context(), "claude-only", runnerv1.Hello{Harnesses: []string{"steps", "claude"}, Probed: true}); err != nil || request != nil {
		t.Fatalf("a runner without agy got %v, err %v", request, err)
	}
	if request, err := e.Assign(t.Context(), "both", runnerv1.Hello{Harnesses: []string{"steps", "agy", "claude"}, Probed: true}); err != nil || request == nil {
		t.Fatalf("a runner with both got %v, err %v", request, err)
	}

	newJob(t, e, jobstore.NewJob{})
	queueRuns(t, e)
	if request, err := e.Assign(t.Context(), "older", runnerv1.Hello{Harnesses: []string{"steps"}}); err != nil || request == nil {
		t.Fatalf("a runner that did not probe got %v, err %v", request, err)
	}
}

func TestJobHarnessAndModelOverrideRoutesAndAppliesToSteps(t *testing.T) {
	e := newEngine(t)
	e.Factory = &factory.Factory{
		Pipelines: map[string]factory.Pipeline{"default": {Name: "default", Steps: []runnerv1.Step{{Name: "implement", Run: "jidoka agent implement"}}}},
		Agents:    map[string]harness.Agent{"implement": {Name: "implement", Harness: "claude", Model: "sonnet"}},
	}
	newJob(t, e, jobstore.NewJob{
		Source:    "schedule:audit",
		Origin:    jobstore.OriginSchedule,
		Title:     "audit",
		Body:      "Audit the repo.",
		Override:  harness.Override{Harness: "codex", Model: "gpt-5-codex"},
		SourceKey: "schedule:audit:manual:1",
	})
	queueRuns(t, e)
	if request, err := e.Assign(t.Context(), "claude-only", runnerv1.Hello{Harnesses: []string{"steps", "claude"}, Probed: true}); err != nil || request != nil {
		t.Fatalf("claude-only runner got %v, err %v", request, err)
	}
	request, err := e.Assign(t.Context(), "codex-runner", runnerv1.Hello{Harnesses: []string{"steps", "codex"}, Probed: true})
	if err != nil || request == nil {
		t.Fatalf("codex runner got %v, err %v", request, err)
	}
	if len(request.Steps) != 1 || request.Steps[0].Harness != "codex" || request.Steps[0].Model != "gpt-5-codex" {
		t.Fatalf("steps = %+v", request.Steps)
	}
}

func TestAJobGoesOnlyToARunnerWithAllRunsOnLabels(t *testing.T) {
	e := newEngine(t)
	e.Factory = &factory.Factory{
		Pipelines: map[string]factory.Pipeline{
			"ios":     {Name: "ios", RunsOn: []string{"arm64", "macos"}, Steps: []runnerv1.Step{{Name: "build", Run: "xcodebuild"}}},
			"default": {Name: "default", Steps: []runnerv1.Step{{Name: "work", Run: "echo hi"}}},
		},
	}
	iosJob := newJob(t, e, jobstore.NewJob{
		Title:     "iOS build",
		Body:      "Build app",
		Agent:     "ios",
		SourceKey: "ios-1",
	})
	anyJob := newJob(t, e, jobstore.NewJob{Title: "Any host", Body: "Run anywhere", SourceKey: "any-1"})
	queueRuns(t, e)

	if req, err := e.Assign(t.Context(), "k8s-linux", runnerv1.Hello{Harnesses: []string{"steps"}, Labels: []string{"linux"}}); err != nil || req == nil || req.JobID != anyJob.ID {
		t.Fatalf("k8s-linux got %+v, err %v, want %s", req, err, anyJob.ID)
	}
	if req, err := e.Assign(t.Context(), "macos-intel", runnerv1.Hello{Harnesses: []string{"steps"}, Labels: []string{"macos"}, Probed: true}); err != nil || req != nil {
		t.Fatalf("macos-intel got %+v, err %v, want nil", req, err)
	}
	if req, err := e.Assign(t.Context(), "mac-mini", runnerv1.Hello{Harnesses: []string{"steps"}, Labels: []string{"arm64", "macos", "xcode-16"}, Probed: true}); err != nil || req == nil || req.JobID != iosJob.ID {
		t.Fatalf("mac-mini got %+v, err %v, want %s", req, err, iosJob.ID)
	}

	// A job's own runs_on adds to the pipeline's and never takes a label away.
	// So whoever starts a job cannot move it off the runners its pipeline
	// names.
	gpuJob := newJob(t, e, jobstore.NewJob{
		Source:    "run",
		Title:     "GPU job",
		Body:      "Train",
		Agent:     "ios",
		RunsOn:    []string{"gpu"},
		SourceKey: "gpu-1",
	})
	queueRuns(t, e)
	if req, err := e.Assign(t.Context(), "mac-mini", runnerv1.Hello{Harnesses: []string{"steps"}, Labels: []string{"arm64", "macos"}, Probed: true}); err != nil || req != nil {
		t.Fatalf("mac-mini without gpu claimed %+v, err %v", req, err)
	}
	if req, err := e.Assign(t.Context(), "gpu-vm", runnerv1.Hello{Harnesses: []string{"steps"}, Labels: []string{"gpu"}}); err != nil || req != nil {
		t.Fatalf("gpu-vm without the pipeline's labels claimed %+v, err %v", req, err)
	}
	if req, err := e.Assign(t.Context(), "gpu-mac", runnerv1.Hello{Harnesses: []string{"steps"}, Labels: []string{"arm64", "gpu", "macos"}, Probed: true}); err != nil || req == nil || req.JobID != gpuJob.ID {
		t.Fatalf("gpu-mac got %+v, err %v, want %s", req, err, gpuJob.ID)
	}
}

func TestAJobGoesOnlyToARunnerThatIsolatesItEnough(t *testing.T) {
	e := newEngine(t)
	e.Factory = &factory.Factory{
		Pipelines: map[string]factory.Pipeline{
			"untrusted": {Name: "untrusted", Isolation: runnerv1.IsolationGVisor, Steps: []runnerv1.Step{{Name: "work", Run: "echo hi"}}},
			"default":   {Name: "default", Steps: []runnerv1.Step{{Name: "work", Run: "echo hi"}}},
		},
	}
	sealed := newJob(t, e, jobstore.NewJob{
		Title:     "Untrusted",
		Body:      "Read the issue",
		Agent:     "untrusted",
		SourceKey: "untrusted-1",
	})
	open := newJob(t, e, jobstore.NewJob{Title: "Any runner", Body: "Run anywhere", SourceKey: "any-1"})
	queueRuns(t, e)

	docker := runnerv1.Hello{Harnesses: []string{"steps"}, Isolation: runnerv1.IsolationContainer}
	if req, err := e.Assign(t.Context(), "docker", docker); err != nil || req == nil || req.JobID != open.ID {
		t.Fatalf("a container runner got %+v, err %v, want %s", req, err, open.ID)
	}
	if req, err := e.Assign(t.Context(), "docker", docker); err != nil || req != nil {
		t.Fatalf("a container runner got %+v, err %v, want nothing", req, err)
	}
	gvisor := runnerv1.Hello{Harnesses: []string{"steps"}, Isolation: runnerv1.IsolationGVisor}
	if req, err := e.Assign(t.Context(), "gvisor", gvisor); err != nil || req == nil || req.JobID != sealed.ID {
		t.Fatalf("a gVisor runner got %+v, err %v, want %s", req, err, sealed.ID)
	}
}

func TestAssignFailureMessagesEndWithOneFullStop(t *testing.T) {
	// Some errors, such as GitHub's, are whole sentences.
	notInstalled, unauthorized := "the GitHub App is not installed on owner/repo.", "GitHub replied 401."
	for name, setup := range map[string]func(*Engine){
		"token": func(e *Engine) {
			fakeForge(e).StepTokenFunc = func(context.Context, forge.RepoRef, forge.TokenScope) (string, error) {
				return "", errors.New(notInstalled)
			}
		},
		"identity": func(e *Engine) {
			fakeForge(e).IdentityFunc = func(context.Context) (forge.Identity, error) {
				return forge.Identity{Name: "", Email: ""}, errors.New(unauthorized)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEngine(t)
			setup(e)
			job := newJob(t, e, jobstore.NewJob{})
			queueRuns(t, e)
			if _, err := e.Assign(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{"steps"}}); err != nil {
				t.Fatal(err)
			}
			if message := lastMessage(t, e, job.ID); strings.HasSuffix(message, "..") || !strings.HasSuffix(message, ".") {
				t.Fatalf("message = %q", message)
			}
		})
	}
}
