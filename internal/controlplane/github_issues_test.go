package controlplane

import (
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
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/sources"
	"github.com/LeonBerner/jidoka/internal/tracker"
)

type stubGitHubTracker struct {
	polls atomic.Int32
}

func (s *stubGitHubTracker) Name() string                  { return "github" }
func (s *stubGitHubTracker) Scope() string                 { return "" }
func (s *stubGitHubTracker) Unrouted(reason string) string { return reason }
func (s *stubGitHubTracker) Assignments(context.Context, time.Time) ([]tracker.Assignment, error) {
	s.polls.Add(1)
	return nil, nil
}
func (s *stubGitHubTracker) Start(context.Context, string, string) error { return nil }
func (s *stubGitHubTracker) Replies(context.Context, time.Time, time.Time) ([]tracker.Reply, error) {
	return nil, nil
}
func (s *stubGitHubTracker) Return(context.Context, string, string, string) error  { return nil }
func (s *stubGitHubTracker) Comment(context.Context, string, string, string) error { return nil }
func (s *stubGitHubTracker) Review(context.Context, string, string, string) error  { return nil }
func (s *stubGitHubTracker) Fail(context.Context, string, string, string) error    { return nil }
func (s *stubGitHubTracker) Finish(context.Context, string, string) error          { return nil }
func (s *stubGitHubTracker) States(context.Context, []string) (map[string]tracker.IssueState, error) {
	return map[string]tracker.IssueState{}, nil
}

func TestGitHubIssuesPollerWiringAndValidation(t *testing.T) {
	intake := linearIntake(t, "owner/alpha", "owner/beta")
	base := config.Config{
		Server: config.Server{DefaultPipeline: "default"},
		GitHub: config.GitHub{Handle: "jidoka-bot", Repositories: []string{"owner/alpha", "owner/beta"}},
		GitHubIssues: config.GitHubIssues{
			AllowedUsers: []string{"alice"},
			Token:        "ghp_test",
		},
	}

	// Default repositories inherit all github.repositories.
	poller, err := githubIssuesPoller(base, testFactory(), nil, intake, intake.Store, io.Discard)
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
	subset := base
	subset.GitHubIssues.Repositories = []string{"Owner/Beta"}
	poller, err = githubIssuesPoller(subset, testFactory(), nil, intake, intake.Store, io.Discard)
	if err != nil || poller == nil {
		t.Fatalf("subset poller = %v, err = %v", poller, err)
	}
	if !slices.Equal(poller.Rules.Repositories, []string{"owner/beta"}) {
		t.Fatalf("subset repos = %v", poller.Rules.Repositories)
	}

	// Repository outside github.repositories is rejected.
	outside := base
	outside.GitHubIssues.Repositories = []string{"owner/unknown"}
	if _, err := githubIssuesPoller(outside, testFactory(), nil, intake, intake.Store, io.Discard); err == nil || !strings.Contains(err.Error(), "must also be listed in github.repositories") {
		t.Fatalf("outside repo err = %v", err)
	}

	// Unknown pipeline is rejected.
	badPipeline := base
	badPipeline.GitHubIssues.Pipeline = "nonexistent"
	if _, err := githubIssuesPoller(badPipeline, testFactory(), nil, intake, intake.Store, io.Discard); err == nil || !strings.Contains(err.Error(), "not in the factory") {
		t.Fatalf("bad pipeline err = %v", err)
	}

	// Missing credentials without app or GH_TOKEN is rejected.
	t.Setenv(config.GitHubTokenEnv, "")
	t.Setenv("GITHUB_TOKEN", "")
	noCreds := base
	noCreds.GitHubIssues.Token = ""
	if _, err := githubIssuesPoller(noCreds, testFactory(), nil, intake, intake.Store, io.Discard); err == nil || !strings.Contains(err.Error(), config.GitHubTokenEnv) {
		t.Fatalf("missing creds err = %v", err)
	}

	// GitHub App provides TokenFor without needing GH_TOKEN.
	appCfg := appConfig(t, "")
	appCfg.GitHub.Repositories = []string{"owner/alpha"}
	appCfg.GitHubIssues = config.GitHubIssues{AllowedUsers: []string{"alice"}}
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
	stub := &stubGitHubTracker{}
	srv.githubIssues = &sources.Poller{
		Tracker:        stub,
		Rules:          sources.TrackerRules{AllowedUsers: []string{"583231"}, DefaultPipeline: "default", Repositories: cfg.GitHub.Repositories},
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
	writeFile(t, rf.configPath, `server:
  listen: 127.0.0.1:0
  database: .jidoka/jobs.db
  factory: factory
  default_pipeline: default
  run_timeout: 30m

github:
  handle: jidoka-bot
  repositories:
    - owner/alpha
    - owner/beta

github_issues:
  allowed_users: [583231]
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
	writeFile(t, rf.configPath, `server:
  listen: 127.0.0.1:0
  database: .jidoka/jobs.db
  factory: factory
  default_pipeline: default
  run_timeout: 30m

github:
  handle: jidoka-bot
  repositories:
    - owner/alpha
    - owner/beta

github_issues:
  label: bot-work
  allowed_users: [583231, 1024]
  repositories: [owner/beta]
  poll_seconds: 45
  max_jobs_per_hour: 12
`)
	status, res, errMsg = rf.postReload(t, rf.token)
	if status != http.StatusOK {
		t.Fatalf("update reload failed: %d %q", status, errMsg)
	}
	if !slices.Contains(res.Changed, "github_issues: updated (label, allowed_users, repositories, poll_seconds, max_jobs_per_hour)") {
		t.Fatalf("changed = %v", res.Changed)
	}
	poller = rf.server.state().githubIssues
	if poller == nil || poller.Interval != 45*time.Second || poller.MaxJobsPerHour != 12 || !slices.Equal(poller.Rules.Repositories, []string{"owner/beta"}) {
		t.Fatalf("updated githubIssues poller = %+v", poller)
	}

	// 3. Invalid github_issues config rejects reload and preserves previous poller.
	writeFile(t, rf.configPath, `server:
  listen: 127.0.0.1:0
  database: .jidoka/jobs.db
  factory: factory
  default_pipeline: default
  run_timeout: 30m

github:
  handle: jidoka-bot
  repositories:
    - owner/alpha

github_issues:
  allowed_users: [583231]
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
	writeFile(t, rf.configPath, `server:
  listen: 127.0.0.1:0
  database: .jidoka/jobs.db
  factory: factory
  default_pipeline: default
  run_timeout: 30m

github:
  handle: jidoka-bot
  repositories:
    - owner/alpha
`)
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

func TestGitHubIssuesRejectsPipelineWithRequiredInputs(t *testing.T) {
	intake := linearIntake(t, "owner/alpha")
	emptyDefault := ""
	regionDefault := "us-east-1"
	loaded := &factory.Factory{
		Pipelines: map[string]factory.Pipeline{
			"default": {
				Name:   "default",
				Inputs: map[string]factory.Input{"notes": {Default: &emptyDefault}},
				Steps:  []runnerv1.Step{{Name: "work", Run: "true"}},
			},
			"optional": {
				Name: "optional",
				Inputs: map[string]factory.Input{
					"notes":  {Default: &emptyDefault},
					"region": {Default: &regionDefault},
				},
				Steps: []runnerv1.Step{{Name: "work", Run: "true"}},
			},
			"deploy": {
				Name:   "deploy",
				Inputs: map[string]factory.Input{"environment": {Description: "Target env"}},
				Steps:  []runnerv1.Step{{Name: "deploy", Run: "true"}},
			},
			"multi": {
				Name: "multi",
				Inputs: map[string]factory.Input{
					"target":      {Description: "Target"},
					"environment": {Description: "Target env"},
					"notes":       {Default: &emptyDefault},
				},
				Steps: []runnerv1.Step{{Name: "deploy", Run: "true"}},
			},
		},
	}

	base := config.Config{
		Server: config.Server{Listen: "127.0.0.1:0", DefaultPipeline: "default"},
		GitHub: config.GitHub{Handle: "jidoka-bot", Repositories: []string{"owner/alpha"}},
		GitHubIssues: config.GitHubIssues{
			AllowedUsers: []string{"alice"},
			Token:        "ghp_test",
		},
	}

	// Pipeline with only optional inputs (including empty-string default) is accepted via fallback.
	if poller, err := githubIssuesPoller(base, loaded, nil, intake, intake.Store, io.Discard); err != nil || poller == nil {
		t.Fatalf("optional-input fallback pipeline rejected: poller = %v, err = %v", poller, err)
	}

	// Explicit github_issues.pipeline with only optional inputs is accepted by New.
	optCfg := base
	optCfg.GitHubIssues.Pipeline = "optional"
	srv, err := New(optCfg, Stores{Workflows: databasetest.SQLitePath(t), Jobs: intake.Store}, loaded, "v1", io.Discard)
	if err != nil {
		t.Fatalf("New with optional-input github_issues.pipeline failed: %v", err)
	}
	if srv.githubIssues == nil || srv.githubIssues.Rules.DefaultPipeline != "optional" {
		t.Fatalf("srv.githubIssues = %+v, want pipeline optional", srv.githubIssues)
	}

	// Explicit github_issues.pipeline with required inputs is rejected by githubIssuesPoller and New.
	explicitCfg := base
	explicitCfg.GitHubIssues.Pipeline = "deploy"
	if _, err := githubIssuesPoller(explicitCfg, loaded, nil, intake, intake.Store, io.Discard); err == nil ||
		!strings.Contains(err.Error(), "github_issues.pipeline") ||
		!strings.Contains(err.Error(), `"deploy"`) ||
		!strings.Contains(err.Error(), "required inputs (environment)") {
		t.Fatalf("githubIssuesPoller explicit required input err = %v", err)
	}
	if srv, err := New(explicitCfg, Stores{Workflows: databasetest.SQLitePath(t), Jobs: intake.Store}, loaded, "v1", io.Discard); err == nil ||
		!strings.Contains(err.Error(), "github_issues.pipeline") ||
		!strings.Contains(err.Error(), `"deploy"`) ||
		!strings.Contains(err.Error(), "required inputs (environment)") {
		t.Fatalf("New explicit required input: srv=%v err=%v", srv != nil, err)
	}

	// Multiple required inputs are listed in sorted order.
	multiCfg := base
	multiCfg.GitHubIssues.Pipeline = "multi"
	if _, err := New(multiCfg, Stores{Workflows: databasetest.SQLitePath(t), Jobs: intake.Store}, loaded, "v1", io.Discard); err == nil ||
		!strings.Contains(err.Error(), "github_issues.pipeline") ||
		!strings.Contains(err.Error(), `"multi"`) ||
		!strings.Contains(err.Error(), "required inputs (environment, target)") {
		t.Fatalf("New multiple required inputs err = %v", err)
	}

	// Fallback server.default_pipeline with required inputs is rejected by githubIssuesPoller and New.
	fallbackCfg := base
	fallbackCfg.Server.DefaultPipeline = "deploy"
	if _, err := githubIssuesPoller(fallbackCfg, loaded, nil, intake, intake.Store, io.Discard); err == nil ||
		!strings.Contains(err.Error(), "github_issues.pipeline") ||
		!strings.Contains(err.Error(), `"deploy"`) ||
		!strings.Contains(err.Error(), "required inputs (environment)") {
		t.Fatalf("githubIssuesPoller fallback required input err = %v", err)
	}
	if srv, err := New(fallbackCfg, Stores{Workflows: databasetest.SQLitePath(t), Jobs: intake.Store}, loaded, "v1", io.Discard); err == nil ||
		!strings.Contains(err.Error(), "required inputs (environment)") {
		t.Fatalf("New fallback required input: srv=%v err=%v", srv != nil, err)
	}
}

func TestReloadGitHubIssuesRejectsPipelineWithRequiredInputs(t *testing.T) {
	t.Setenv(config.GitHubTokenEnv, "ghp_reload_token")
	rf := newReloadFixture(t)

	writeFile(t, filepath.Join(rf.factoryDir, "pipelines", "optional.yaml"), `description: Optional inputs pipeline.
inputs:
  notes:
    description: Optional notes
    default: ""
  region:
    description: Target region
    default: us-east-1
steps:
  - name: work
    run: echo optional
`)
	writeFile(t, filepath.Join(rf.factoryDir, "pipelines", "deploy.yaml"), `description: Deploy pipeline.
inputs:
  environment:
    description: Target environment
steps:
  - name: deploy
    run: echo deploy
`)

	// 1. Enable github_issues with a pipeline that only declares optional inputs (including empty-string default).
	writeFile(t, rf.configPath, `server:
  listen: 127.0.0.1:0
  database: .jidoka/jobs.db
  factory: factory
  default_pipeline: default
  run_timeout: 30m

github:
  handle: jidoka-bot
  repositories:
    - owner/alpha

github_issues:
  allowed_users: [583231]
  pipeline: optional
`)
	status, _, errMsg := rf.postReload(t, rf.token)
	if status != http.StatusOK {
		t.Fatalf("enable optional pipeline reload failed: %d %q", status, errMsg)
	}
	prevPoller := rf.server.state().githubIssues
	prevFactory := rf.server.state().factory
	if prevPoller == nil || prevPoller.Rules.DefaultPipeline != "optional" {
		t.Fatalf("active poller = %+v, want pipeline optional", prevPoller)
	}

	// 2. Pointing github_issues.pipeline to a pipeline with required inputs is rejected and preserves previous state.
	writeFile(t, rf.configPath, `server:
  listen: 127.0.0.1:0
  database: .jidoka/jobs.db
  factory: factory
  default_pipeline: default
  run_timeout: 30m

github:
  handle: jidoka-bot
  repositories:
    - owner/alpha

github_issues:
  allowed_users: [583231]
  pipeline: deploy
`)
	status, _, errMsg = rf.postReload(t, rf.token)
	if status != http.StatusBadRequest ||
		!strings.Contains(errMsg, "github_issues.pipeline") ||
		!strings.Contains(errMsg, `"deploy"`) ||
		!strings.Contains(errMsg, "required inputs (environment)") {
		t.Fatalf("reload pointing to required-input pipeline = %d %q", status, errMsg)
	}
	if st := rf.server.state(); st.githubIssues != prevPoller || st.config.GitHubIssues.Pipeline != "optional" || st.factory != prevFactory {
		t.Fatalf("failed reload altered active state: pollerSame=%v pipeline=%q factorySame=%v",
			st.githubIssues == prevPoller, st.config.GitHubIssues.Pipeline, st.factory == prevFactory)
	}

	// 3. Adding a required input to the currently configured github_issues.pipeline is rejected and preserves previous state.
	writeFile(t, rf.configPath, `server:
  listen: 127.0.0.1:0
  database: .jidoka/jobs.db
  factory: factory
  default_pipeline: default
  run_timeout: 30m

github:
  handle: jidoka-bot
  repositories:
    - owner/alpha

github_issues:
  allowed_users: [583231]
  pipeline: optional
`)
	writeFile(t, filepath.Join(rf.factoryDir, "pipelines", "optional.yaml"), `description: Optional inputs pipeline turned required.
inputs:
  notes:
    description: Optional notes
    default: ""
  target:
    description: Required target
steps:
  - name: work
    run: echo optional
`)
	status, _, errMsg = rf.postReload(t, rf.token)
	if status != http.StatusBadRequest ||
		!strings.Contains(errMsg, "github_issues.pipeline") ||
		!strings.Contains(errMsg, `"optional"`) ||
		!strings.Contains(errMsg, "required inputs (target)") {
		t.Fatalf("reload adding required input to active pipeline = %d %q", status, errMsg)
	}
	if st := rf.server.state(); st.githubIssues != prevPoller || st.config.GitHubIssues.Pipeline != "optional" || st.factory != prevFactory {
		t.Fatalf("failed reload altered active state: pollerSame=%v pipeline=%q factorySame=%v",
			st.githubIssues == prevPoller, st.config.GitHubIssues.Pipeline, st.factory == prevFactory)
	}
	if gotPipeline, ok := rf.server.state().factory.Pipeline("optional"); !ok || len(gotPipeline.RequiredInputs()) != 0 {
		t.Fatalf("active factory optional pipeline mutated: ok=%v required=%v", ok, gotPipeline.RequiredInputs())
	}

	// 4. Adding a required input to fallback server.default_pipeline is rejected and preserves previous state.
	writeFile(t, filepath.Join(rf.factoryDir, "pipelines", "optional.yaml"), `description: Optional inputs pipeline.
inputs:
  notes:
    default: ""
steps:
  - name: work
    run: echo optional
`)
	writeFile(t, rf.configPath, `server:
  listen: 127.0.0.1:0
  database: .jidoka/jobs.db
  factory: factory
  default_pipeline: default
  run_timeout: 30m

github:
  handle: jidoka-bot
  repositories:
    - owner/alpha

github_issues:
  allowed_users: [583231]
`)
	status, _, errMsg = rf.postReload(t, rf.token)
	if status != http.StatusOK {
		t.Fatalf("switch to fallback default_pipeline failed: %d %q", status, errMsg)
	}
	fallbackPoller := rf.server.state().githubIssues
	fallbackFactory := rf.server.state().factory
	if fallbackPoller == nil || fallbackPoller.Rules.DefaultPipeline != "default" {
		t.Fatalf("fallback poller = %+v, want pipeline default", fallbackPoller)
	}

	writeFile(t, filepath.Join(rf.factoryDir, "pipelines", "default.yaml"), `description: Default pipeline with required input.
inputs:
  env:
    description: Required env
steps:
  - name: work
    run: echo default
`)
	status, _, errMsg = rf.postReload(t, rf.token)
	if status != http.StatusBadRequest || !strings.Contains(errMsg, "required inputs (env)") {
		t.Fatalf("reload adding required input to fallback default_pipeline = %d %q", status, errMsg)
	}
	if st := rf.server.state(); st.githubIssues != fallbackPoller || st.factory != fallbackFactory {
		t.Fatalf("failed fallback reload altered active state")
	}
}

type recordingTracker struct {
	name        string
	assignments []tracker.Assignment
	comments    map[string][]string
}

func (r *recordingTracker) Name() string                  { return r.name }
func (r *recordingTracker) Scope() string                 { return "" }
func (r *recordingTracker) Unrouted(reason string) string { return reason }
func (r *recordingTracker) Assignments(_ context.Context, since time.Time) ([]tracker.Assignment, error) {
	var out []tracker.Assignment
	for _, a := range r.assignments {
		if a.UpdatedAt.After(since) {
			out = append(out, a)
		}
	}
	return out, nil
}
func (r *recordingTracker) Start(context.Context, string, string) error { return nil }
func (r *recordingTracker) Replies(context.Context, time.Time, time.Time) ([]tracker.Reply, error) {
	return nil, nil
}
func (r *recordingTracker) Return(context.Context, string, string, string) error { return nil }
func (r *recordingTracker) Review(ctx context.Context, issue, comment, key string) error {
	return r.Comment(ctx, issue, comment, key)
}
func (r *recordingTracker) Comment(_ context.Context, issue, body, _ string) error {
	if r.comments == nil {
		r.comments = map[string][]string{}
	}
	r.comments[issue] = append(r.comments[issue], body)
	return nil
}
func (r *recordingTracker) Fail(context.Context, string, string, string) error { return nil }
func (r *recordingTracker) Finish(context.Context, string, string) error       { return nil }
func (r *recordingTracker) States(context.Context, []string) (map[string]tracker.IssueState, error) {
	return map[string]tracker.IssueState{}, nil
}

func TestReloadFactoryPipelinesUpdatesTrackerLabelRoutingLive(t *testing.T) {
	t.Setenv(config.GitHubTokenEnv, "ghp_reload_token")
	rf := newReloadFixture(t)

	// Enable github_issues in config.yaml (with only default pipeline in factory).
	writeFile(t, rf.configPath, `server:
  listen: 127.0.0.1:0
  database: .jidoka/jobs.db
  factory: factory
  default_pipeline: default
  run_timeout: 30m

github:
  handle: jidoka-bot
  repositories:
    - owner/alpha

github_issues:
  allowed_users: [583231]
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
	recorder := &recordingTracker{name: "github"}
	poller.Tracker = recorder
	if err := poller.Poll(t.Context()); err != nil {
		t.Fatalf("initial poll: %v", err)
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
		Labels:     []tracker.Label{{Name: "jidoka", By: "583231"}, {Name: "pipeline:spec-and-build", By: "583231"}},
		Actor:      "583231",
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
		Labels:     []tracker.Label{{Name: "jidoka", By: "583231"}, {Name: "pipeline:spec-and-build", By: "583231"}},
		Actor:      "583231",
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
