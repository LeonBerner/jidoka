package controlplane

import (
	"cmp"
	"context"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/forge/labeltracker"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/jobs/access"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/sources"
	"github.com/LeonBerner/jidoka/internal/tracker"
)

// fakeTracker is GitHub issues as a poller sees them: the assignments it is
// given, and the comments it was asked to post. It counts its polls.
type fakeTracker struct {
	polls       atomic.Int32
	assignments []tracker.Assignment
	comments    map[string][]string
}

func (r *fakeTracker) Name() string                  { return "github" }
func (r *fakeTracker) Scope() string                 { return "" }
func (r *fakeTracker) Unrouted(reason string) string { return reason }
func (r *fakeTracker) Assignments(_ context.Context, since time.Time) ([]tracker.Assignment, error) {
	r.polls.Add(1)
	var out []tracker.Assignment
	for _, a := range r.assignments {
		if a.UpdatedAt.After(since) {
			out = append(out, a)
		}
	}
	return out, nil
}
func (r *fakeTracker) Start(context.Context, string, string) error { return nil }
func (r *fakeTracker) Replies(context.Context, time.Time, time.Time) ([]tracker.Reply, error) {
	return nil, nil
}
func (r *fakeTracker) Return(context.Context, string, string, string) error { return nil }
func (r *fakeTracker) Review(ctx context.Context, issue, comment, key string) error {
	return r.Comment(ctx, issue, comment, key)
}
func (r *fakeTracker) Comment(_ context.Context, issue, body, _ string) error {
	if r.comments == nil {
		r.comments = map[string][]string{}
	}
	r.comments[issue] = append(r.comments[issue], body)
	return nil
}
func (r *fakeTracker) Fail(context.Context, string, string, string) error { return nil }
func (r *fakeTracker) Finish(context.Context, string, string) error       { return nil }
func (r *fakeTracker) States(context.Context, []string) (map[string]tracker.IssueState, error) {
	return map[string]tracker.IssueState{}, nil
}

func TestGitHubIssuesPollerWiringAndValidation(t *testing.T) {
	intake := linearIntake(t, "owner/alpha", "owner/beta")
	base := config.Config{
		Server:       config.Server{DefaultPipeline: "default"},
		GitHub:       config.GitHub{Handle: "jidoka-bot", Repositories: []string{"owner/alpha", "owner/beta"}},
		GitHubIssues: &config.GitHubIssues{Token: "ghp_test"},
	}

	// Default repositories inherit all github.repositories.
	poller, err := githubIssuesPoller(base, testFactory(), nil, &access.Checker{}, intake, intake.Store, io.Discard)
	if err != nil || poller == nil {
		t.Fatalf("poller = %v, err = %v", poller, err)
	}
	if !slices.Equal(poller.Rules.Repositories, []string{"owner/alpha", "owner/beta"}) || poller.Rules.DefaultPipeline != "default" {
		t.Fatalf("rules = %+v", poller.Rules)
	}
	if poller.Interval != 60*time.Second || poller.MaxJobsPerHour != 10 {
		t.Fatalf("interval=%s cap=%d", poller.Interval, poller.MaxJobsPerHour)
	}

	// Explicit subset of github.repositories.
	with := func(issues config.GitHubIssues) config.Config {
		changed := base
		changed.GitHubIssues = &issues
		return changed
	}
	subset := with(config.GitHubIssues{Token: "ghp_test", Repositories: []string{"Owner/Beta"}})
	poller, err = githubIssuesPoller(subset, testFactory(), nil, &access.Checker{}, intake, intake.Store, io.Discard)
	if err != nil || poller == nil {
		t.Fatalf("subset poller = %v, err = %v", poller, err)
	}
	if !slices.Equal(poller.Rules.Repositories, []string{"owner/beta"}) {
		t.Fatalf("subset repos = %v", poller.Rules.Repositories)
	}

	// Repository outside github.repositories is rejected.
	outside := with(config.GitHubIssues{Token: "ghp_test", Repositories: []string{"owner/unknown"}})
	if _, err := githubIssuesPoller(outside, testFactory(), nil, &access.Checker{}, intake, intake.Store, io.Discard); err == nil || !strings.Contains(err.Error(), "must also be listed in github.repositories") {
		t.Fatalf("outside repo err = %v", err)
	}

	// Unknown pipeline is rejected.
	badPipeline := with(config.GitHubIssues{Token: "ghp_test", Pipeline: "nonexistent"})
	if _, err := githubIssuesPoller(badPipeline, testFactory(), nil, &access.Checker{}, intake, intake.Store, io.Discard); err == nil || !strings.Contains(err.Error(), "not in the factory") {
		t.Fatalf("bad pipeline err = %v", err)
	}

	// Missing credentials without app or GH_TOKEN is rejected.
	t.Setenv(config.GitHubTokenEnv, "")
	t.Setenv("GITHUB_TOKEN", "")
	noCreds := with(config.GitHubIssues{})
	if _, err := githubIssuesPoller(noCreds, testFactory(), nil, &access.Checker{}, intake, intake.Store, io.Discard); err == nil || !strings.Contains(err.Error(), config.GitHubTokenEnv) {
		t.Fatalf("missing creds err = %v", err)
	}

	// GitHub App provides TokenFor without needing GH_TOKEN.
	appCfg := appConfig(t, "")
	appCfg.GitHub.Repositories = []string{"owner/alpha"}
	appCfg.GitHubIssues = &config.GitHubIssues{}
	srv, err := New(appCfg, Stores{Workflows: databasetest.SQLitePath(t), Jobs: intake.Store}, testFactory(), "v", io.Discard)
	if err != nil {
		t.Fatalf("New with GitHub App + github_issues: %v", err)
	}
	if srv.githubIssues == nil {
		t.Fatal("expected githubIssues poller to be enabled")
	}
	if tracker, ok := srv.githubIssues.Tracker.(*labeltracker.Tracker); !ok || tracker.Name() != "github" || tracker.Scope() != "" {
		t.Fatalf("expected GitHub's issues, got %+v", srv.githubIssues.Tracker)
	}
}

func TestLeaderSupervisorRunsGitHubIssuesPoller(t *testing.T) {
	fakegh.Install(t, testConfig().GitHub.Handle)
	stores := openTestStores(t)
	store := stores.Jobs
	cfg := testConfig()
	srv, err := New(cfg, stores, testFactory(), "v1", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	stub := &fakeTracker{}
	srv.githubIssues = &sources.Poller{
		Tracker:        stub,
		Rules:          sources.TrackerRules{DefaultPipeline: "default", Repositories: cfg.GitHub.Repositories},
		Senders:        sources.AllowedUsers{Tracker: "fake", IDs: []string{"583231"}},
		Intake:         srv.intake,
		Store:          store,
		Interval:       20 * time.Millisecond,
		MaxJobsPerHour: 10,
		Log:            io.Discard,
	}
	srv.leaderCfg = leaderConfig{
		holderID:        "cp_gh_issues",
		ttl:             5 * time.Second,
		renewInterval:   200 * time.Millisecond,
		acquireInterval: 50 * time.Millisecond,
		rpcTimeout:      2 * time.Second,
		safetyMargin:    500 * time.Millisecond,
		releaseTimeout:  2 * time.Second,
		drainTimeout:    2 * time.Second,
	}

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		srv.runLeaderSupervisorWithDrain(ctx, nil)
	}()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if stub.polls.Load() >= 2 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	cancel()
	<-done
	if stub.polls.Load() < 2 {
		t.Fatalf("githubIssues poller polls = %d, want >= 2 under leader lease", stub.polls.Load())
	}
}

func TestReloadGitHubIssuesEnableUpdateDisableAndRejectInvalid(t *testing.T) {
	t.Setenv(config.GitHubTokenEnv, "ghp_reload_token")
	rf := newReloadFixture(t)

	// 1. Enable github_issues via reload.
	rf.writeConfig(t, `github:
  handle: jidoka-bot
  repositories:
    - owner/alpha
    - owner/beta
`, `github_issues:
  poll_seconds: 30
  max_jobs_per_hour: 8
`)
	status, res, errMsg := rf.postReload(t, rf.token)
	if status != http.StatusOK {
		t.Fatalf("enable reload failed: %d %q", status, errMsg)
	}
	if !slices.Contains(res.Changed, "github_issues: enabled") {
		t.Fatalf("changed = %v, want github_issues: enabled", res.Changed)
	}
	poller := rf.server.state().githubIssues
	if poller == nil || poller.Interval != 30*time.Second || poller.MaxJobsPerHour != 8 || !slices.Equal(poller.Rules.Repositories, []string{"owner/alpha", "owner/beta"}) {
		t.Fatalf("reloaded githubIssues poller = %+v", poller)
	}

	// 2. Update github_issues settings via reload.
	rf.writeConfig(t, `github:
  handle: jidoka-bot
  repositories:
    - owner/alpha
    - owner/beta
`, `github_issues:
  label: bot-work
  allowed_apps: [583231]
  repositories: [owner/beta]
  poll_seconds: 45
  max_jobs_per_hour: 12
`)
	status, res, errMsg = rf.postReload(t, rf.token)
	if status != http.StatusOK {
		t.Fatalf("update reload failed: %d %q", status, errMsg)
	}
	if !slices.Contains(res.Changed, "github_issues: updated (label, allowed_apps, repositories, poll_seconds, max_jobs_per_hour)") {
		t.Fatalf("changed = %v", res.Changed)
	}
	poller = rf.server.state().githubIssues
	if poller == nil || poller.Interval != 45*time.Second || poller.MaxJobsPerHour != 12 || !slices.Equal(poller.Rules.Repositories, []string{"owner/beta"}) {
		t.Fatalf("updated githubIssues poller = %+v", poller)
	}

	// 3. Invalid github_issues config rejects reload and preserves previous poller.
	rf.writeConfig(t, `github_issues:
  pipeline: missing-pipeline
`)
	status, _, errMsg = rf.postReload(t, rf.token)
	if status != http.StatusBadRequest || !strings.Contains(errMsg, "missing-pipeline") {
		t.Fatalf("invalid reload = %d %q", status, errMsg)
	}
	if got := rf.server.state().githubIssues; got != poller {
		t.Fatal("failed reload altered active githubIssues poller")
	}

	// 4. Disable github_issues via reload.
	rf.writeConfig(t)
	status, res, errMsg = rf.postReload(t, rf.token)
	if status != http.StatusOK {
		t.Fatalf("disable reload failed: %d %q", status, errMsg)
	}
	if !slices.Contains(res.Changed, "github_issues: disabled") {
		t.Fatalf("changed = %v, want github_issues: disabled", res.Changed)
	}
	if rf.server.state().githubIssues != nil {
		t.Fatal("expected githubIssues poller to be nil after disable")
	}
}

// requiredInputPipelines are pipelines by the inputs they declare, each with
// its default, or nil for an input a job must be given.
var requiredInputPipelines = map[string]map[string]*string{
	"default":  {"notes": new("")},
	"optional": {"notes": new(""), "region": new("us-east-1")},
	"deploy":   {"environment": nil},
	"multi":    {"target": nil, "environment": nil, "notes": new("")},
}

// requiredInputCases are the pipelines github_issues could start, and the
// required inputs Jidoka refuses each for, or none: an issue gives no inputs,
// so the pipeline it starts may need none. The pipeline is
// github_issues.pipeline, or server.default_pipeline when that is empty.
var requiredInputCases = []struct {
	name                      string
	pipeline, defaultPipeline string
	refused                   string
}{
	{"a pipeline whose inputs all have defaults, one of them empty", "optional", "default", ""},
	{"the default pipeline, whose input has a default", "", "default", ""},
	{"a pipeline that needs an input", "deploy", "default", `"deploy" declares required inputs (environment)`},
	{"a pipeline that needs two inputs, named in order", "multi", "default", `"multi" declares required inputs (environment, target)`},
	{"a default pipeline that needs an input", "", "deploy", `"deploy" declares required inputs (environment)`},
}

func TestGitHubIssuesRejectsPipelineWithRequiredInputs(t *testing.T) {
	intake := linearIntake(t, "owner/alpha")
	loaded := &factory.Factory{Pipelines: map[string]factory.Pipeline{}}
	for name, inputs := range requiredInputPipelines {
		declared := map[string]factory.Input{}
		for input, value := range inputs {
			declared[input] = factory.Input{Default: value}
		}
		loaded.Pipelines[name] = factory.Pipeline{Name: name, Inputs: declared, Steps: []runnerv1.Step{{Name: "work", Run: "true"}}}
	}
	for _, test := range requiredInputCases {
		cfg := config.Config{
			Server:       config.Server{Listen: "127.0.0.1:0", DefaultPipeline: test.defaultPipeline},
			GitHub:       config.GitHub{Handle: "jidoka-bot", Repositories: []string{"owner/alpha"}},
			GitHubIssues: &config.GitHubIssues{Token: "ghp_test", Pipeline: test.pipeline},
		}
		poller, pollerErr := githubIssuesPoller(cfg, loaded, nil, &access.Checker{}, intake, intake.Store, io.Discard)
		srv, newErr := New(cfg, Stores{Workflows: databasetest.SQLitePath(t), Jobs: intake.Store}, loaded, "v1", io.Discard)
		if test.refused == "" {
			starts := cmp.Or(test.pipeline, test.defaultPipeline)
			if pollerErr != nil || poller.Rules.DefaultPipeline != starts || newErr != nil || srv.githubIssues.Rules.DefaultPipeline != starts {
				t.Errorf("%s: poller = %+v, %v; New = %v", test.name, poller, pollerErr, newErr)
			}
			continue
		}
		if pollerErr == nil || !strings.Contains(pollerErr.Error(), "github_issues.pipeline") || !strings.Contains(pollerErr.Error(), test.refused) {
			t.Errorf("%s: githubIssuesPoller = %v, want it to say %s", test.name, pollerErr, test.refused)
		}
		// New refuses a default pipeline for being one before github_issues looks at it.
		if newErr == nil || !strings.Contains(newErr.Error(), test.refused) || (test.pipeline != "" && !strings.Contains(newErr.Error(), "github_issues.pipeline")) {
			t.Errorf("%s: New = %v, want it to say %s", test.name, newErr, test.refused)
		}
	}
}

// A reload refuses each pipeline githubIssuesPoller refuses, and the one that
// is on stays on. So does a factory that gives the pipeline on a required input.
func TestReloadGitHubIssuesRejectsPipelineWithRequiredInputs(t *testing.T) {
	t.Setenv(config.GitHubTokenEnv, "ghp_reload_token")
	rf := newReloadFixture(t)
	writePipeline := func(name string, inputs map[string]*string) {
		t.Helper()
		pipeline := "description: " + name + ".\ninputs:\n"
		for input, value := range inputs {
			pipeline += "  " + input + ":\n    description: " + input + "\n"
			if value != nil {
				pipeline += "    default: \"" + *value + "\"\n"
			}
		}
		writeFile(t, filepath.Join(rf.factoryDir, "pipelines", name+".yaml"), pipeline+"steps:\n  - name: work\n    run: echo "+name+"\n")
	}
	for name, inputs := range requiredInputPipelines {
		writePipeline(name, inputs)
	}

	var on *sources.Poller
	var loaded *factory.Factory
	for _, test := range requiredInputCases {
		rf.writeConfig(t, "server:\n  listen: 127.0.0.1:0\n  database: .jidoka/jobs.db\n  factory: factory\n  default_pipeline: "+test.defaultPipeline+"\n  run_timeout: 30m\n",
			"github_issues:\n  pipeline: \""+test.pipeline+"\"\n")
		status, _, message := rf.postReload(t, rf.token)
		st := rf.server.state()
		if test.refused == "" {
			if status != http.StatusOK || st.githubIssues == nil || st.githubIssues.Rules.DefaultPipeline != cmp.Or(test.pipeline, test.defaultPipeline) {
				t.Fatalf("%s: reload = %d %q, poller = %+v", test.name, status, message, st.githubIssues)
			}
			on, loaded = st.githubIssues, st.factory
			continue
		}
		if status != http.StatusBadRequest || !strings.Contains(message, test.refused) || (test.pipeline != "" && !strings.Contains(message, "github_issues.pipeline")) {
			t.Fatalf("%s: reload = %d %q, want it to say %s", test.name, status, message, test.refused)
		}
		if st.githubIssues != on || st.factory != loaded {
			t.Fatalf("%s: a refused reload changed the poller or the factory", test.name)
		}
	}

	// The default pipeline, which is on, gains a required input.
	rf.writeConfig(t, "github_issues: {}\n")
	writePipeline("default", map[string]*string{"env": nil})
	if status, _, message := rf.postReload(t, rf.token); status != http.StatusBadRequest || !strings.Contains(message, `"default" declares required inputs (env)`) {
		t.Fatalf("a required input on the pipeline that is on = %d %q", status, message)
	}
	if st := rf.server.state(); st.githubIssues != on || st.factory != loaded {
		t.Fatal("a refused reload changed the poller or the factory")
	}
	if pipeline, ok := rf.server.state().factory.Pipeline("default"); !ok || len(pipeline.RequiredInputs()) != 0 {
		t.Fatalf("the factory that is on changed: ok = %v, required = %v", ok, pipeline.RequiredInputs())
	}
}

func TestReloadFactoryPipelinesUpdatesTrackerLabelRoutingLive(t *testing.T) {
	t.Setenv(config.GitHubTokenEnv, "ghp_reload_token")
	rf := newReloadFixture(t)

	// Enable github_issues in config.yaml (with only default pipeline in factory).
	rf.writeConfig(t, `github_issues: {}
`)
	if status, _, errMsg := rf.postReload(t, rf.token); status != http.StatusOK {
		t.Fatalf("enable reload failed: %d %q", status, errMsg)
	}
	poller := rf.server.state().githubIssues
	if poller == nil {
		t.Fatal("expected active githubIssues poller")
	}
	// The engine tells the trackers that are on, so a reload that turns one on reaches it.
	if got := rf.server.engine.Trackers(); len(got) != 1 || got[0] != poller.Tracker {
		t.Fatalf("the engine's trackers = %v, want the github issues tracker", got)
	}

	// Swap only the tracker implementation so we can drive Poll directly against the live poller.
	recorder := &fakeTracker{}
	poller.Tracker = recorder
	if err := poller.Poll(t.Context()); err != nil {
		t.Fatalf("initial poll: %v", err)
	}

	// An admin, whom GitHub is not asked about, labels the issues.
	if _, err := rf.server.identity.ResolveGitHubLogin(t.Context(), identity.GitHubProfile{ID: "583231", Login: "octocat"}, "github-id:583231", ""); err != nil {
		t.Fatal(err)
	}

	// 1. Before adding spec-and-build to factory, an issue carrying pipeline:spec-and-build is rejected.
	t1 := time.Now().UTC().Add(time.Minute)
	recorder.assignments = []tracker.Assignment{{
		Key:        "github:owner/alpha#1",
		Issue:      "owner/alpha#1",
		Identifier: "owner/alpha#1",
		Title:      "Build feature",
		URL:        "https://github.com/owner/alpha/issues/1",
		Repo:       "owner/alpha",
		Labels:     []tracker.Label{{Name: "jidoka", By: tracker.User{ID: "583231"}}, {Name: "pipeline:spec-and-build", By: tracker.User{ID: "583231"}}},
		Actor:      tracker.User{ID: "583231"},
		Text:       tracker.TextSame,
		GivenAt:    t1,
		UpdatedAt:  t1,
	}}
	if err := poller.Poll(t.Context()); err != nil {
		t.Fatalf("poll before reload: %v", err)
	}
	listed, err := rf.server.store.ListJobs(t.Context(), jobstore.JobFilter{})
	if err != nil || len(listed) != 0 {
		t.Fatalf("jobs before reload = (%+v, %v), want 0", listed, err)
	}
	if comments := recorder.comments["owner/alpha#1"]; len(comments) != 1 || !strings.Contains(comments[0], `pipeline "spec-and-build" does not exist`) {
		t.Fatalf("comments before reload = %q", comments)
	}

	// 2. Add spec-and-build.yaml to the factory and run live reload (without changing config.yaml).
	writeFile(t, filepath.Join(rf.factoryDir, "pipelines", "spec-and-build.yaml"), `description: Spec and build pipeline.
steps:
  - name: work
    run: echo spec-and-build
`)
	if status, _, errMsg := rf.postReload(t, rf.token); status != http.StatusOK {
		t.Fatalf("factory reload failed: %d %q", status, errMsg)
	}
	// Poller pointer stays the same because github_issues config did not change,
	// yet its live Intake lookup must immediately see spec-and-build.
	if got := rf.server.state().githubIssues; got != poller {
		t.Fatal("expected same poller instance when only factory pipelines changed")
	}

	t2 := t1.Add(time.Minute)
	recorder.assignments[0].UpdatedAt = t2
	if err := poller.Poll(t.Context()); err != nil {
		t.Fatalf("poll after adding pipeline: %v", err)
	}
	listed, err = rf.server.store.ListJobs(t.Context(), jobstore.JobFilter{})
	if err != nil || len(listed) != 1 || listed[0].Agent != "spec-and-build" {
		t.Fatalf("jobs after adding pipeline = (%+v, %v), want 1 with spec-and-build", listed, err)
	}

	// 3. Reload spec-and-build to declare a required input -> new issue carrying pipeline:spec-and-build is rejected.
	writeFile(t, filepath.Join(rf.factoryDir, "pipelines", "spec-and-build.yaml"), `description: Spec and build requiring input.
inputs:
  environment:
    description: Target environment
steps:
  - name: work
    run: echo spec-and-build
`)
	if status, _, errMsg := rf.postReload(t, rf.token); status != http.StatusOK {
		t.Fatalf("required-input reload failed: %d %q", status, errMsg)
	}

	t3 := t2.Add(time.Minute)
	recorder.assignments = append(recorder.assignments, tracker.Assignment{
		Key:        "github:owner/alpha#2",
		Issue:      "owner/alpha#2",
		Identifier: "owner/alpha#2",
		Title:      "Second feature",
		URL:        "https://github.com/owner/alpha/issues/2",
		Repo:       "owner/alpha",
		Labels:     []tracker.Label{{Name: "jidoka", By: tracker.User{ID: "583231"}}, {Name: "pipeline:spec-and-build", By: tracker.User{ID: "583231"}}},
		Actor:      tracker.User{ID: "583231"},
		Text:       tracker.TextSame,
		GivenAt:    t3,
		UpdatedAt:  t3,
	})
	if err := poller.Poll(t.Context()); err != nil {
		t.Fatalf("poll after requiring input: %v", err)
	}
	listed, err = rf.server.store.ListJobs(t.Context(), jobstore.JobFilter{})
	if err != nil || len(listed) != 1 {
		t.Fatalf("jobs after requiring input = (%+v, %v), want still 1", listed, err)
	}
	if comments := recorder.comments["owner/alpha#2"]; len(comments) != 1 || !strings.Contains(comments[0], `required inputs (environment)`) {
		t.Fatalf("comments after requiring input = %q", comments)
	}
}
