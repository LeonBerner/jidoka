package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/fleet"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
	"github.com/LeonBerner/jidoka/internal/sources"
)

type reloadFixture struct {
	*fixture
	dir        string
	configPath string
	factoryDir string
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func newReloadFixture(t *testing.T) *reloadFixture {
	t.Helper()
	github := fakegh.Install(t, "jidoka-bot")
	dir := t.TempDir()
	factoryDir := filepath.Join(dir, "factory")
	writeFile(t, filepath.Join(factoryDir, "agents", "implement.md"), "---\nharness: claude\nmodel: sonnet\n---\nImplement v1.\n")
	writeFile(t, filepath.Join(factoryDir, "prompts", "rules.md"), "Old rules v1.\n")
	writeFile(t, filepath.Join(factoryDir, "scripts", "check.sh"), "#!/bin/sh\necho check-v1\n")
	writeFile(t, filepath.Join(factoryDir, "pipelines", "default.yaml"), "description: Default v1.\nsteps:\n  - name: work\n    run: echo old-step\n")
	writeFile(t, filepath.Join(factoryDir, "pipelines", "legacy.yaml"), "description: Legacy pipeline.\nsteps:\n  - name: legacy-step\n    run: echo legacy-run\n")

	configPath := filepath.Join(dir, "config.yaml")
	writeFile(t, configPath, `server:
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

	loadedCfg, err := config.LoadConfig(configPath)
	if err != nil {
		t.Fatal(err)
	}
	loadedFac, err := factory.Load(loadedCfg.Server.Factory)
	if err != nil {
		t.Fatal(err)
	}
	db, err := database.Open(loadedCfg.Server.Database)
	if err != nil {
		t.Fatal(err)
	}
	runStore := runstore.New(db)
	store := jobstore.New(db, runStore)
	runners := fleet.New(db, runStore)
	stores := Stores{Jobs: store, Runs: runStore, Leases: database.NewLeases(db), Identity: identity.New(db, runners), Fleet: runners, Factory: factory.NewStore(db, store)}
	t.Cleanup(func() { _ = db.Close() })

	server, err := New(loadedCfg, stores, loadedFac, "v1.2.3", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	token, err := stores.Identity.CreateToken(t.Context(), "alice", identity.RoleOperator)
	if err != nil {
		t.Fatal(err)
	}
	web := httptest.NewServer(server.Handler())
	t.Cleanup(web.Close)

	return &reloadFixture{
		fixture:    &fixture{server: server, store: store, identity: stores.Identity, fleet: stores.Fleet, http: web, token: token, github: github},
		dir:        dir,
		configPath: configPath,
		factoryDir: factoryDir,
	}
}

// postReload reloads through PipelineService.Reload. It returns the HTTP status
// the call has, the result, and the error's message when it failed.
func (rf *reloadFixture) postReload(t *testing.T, token string) (int, ReloadResult, string) {
	t.Helper()
	response, err := rf.reloadAs(t, token)
	if err == nil {
		return http.StatusOK, ReloadResult{Changed: response.Changed, RestartNeeded: response.RestartNeeded, FactoryWarning: response.FactoryWarning}, ""
	}
	status := map[connect.Code]int{
		connect.CodeInvalidArgument:  http.StatusBadRequest,
		connect.CodeUnauthenticated:  http.StatusUnauthorized,
		connect.CodePermissionDenied: http.StatusForbidden,
	}[connect.CodeOf(err)]
	if status == 0 {
		status = http.StatusInternalServerError
	}
	var failure *connect.Error
	if !errors.As(err, &failure) {
		t.Fatalf("reload: %v", err)
	}
	return status, ReloadResult{}, failure.Message()
}

func TestReloadAppliesConfigAndFactoryChanges(t *testing.T) {
	t.Setenv(config.LinearTokenEnv, "lin_test_token")
	rf := newReloadFixture(t)

	// No-op reload reports no changes and no restart-needed settings.
	status, res, errMsg := rf.postReload(t, rf.token)
	if status != http.StatusOK || len(res.Changed) != 0 || len(res.RestartNeeded) != 0 {
		t.Fatalf("no-op reload = %d %+v err=%q", status, res, errMsg)
	}

	// Update config.yaml and every part of the factory.
	writeFile(t, rf.configPath, `server:
  listen: 127.0.0.1:0
  database: .jidoka/jobs.db
  factory: factory
  default_pipeline: fast
  run_timeout: 45m

github:
  handle: new-bot
  auto_merge: false
  steward_retries: 4
  repositories:
    - owner/beta

linear:
  app_user_id: app-1
  allowed_users: [user-1]
  poll_interval: 30s
  teams:
    ENG: owner/beta
`)
	writeFile(t, filepath.Join(rf.factoryDir, "agents", "implement.md"), "---\nharness: codex\nmodel: gpt-5-codex\n---\nImplement v2.\n")
	writeFile(t, filepath.Join(rf.factoryDir, "agents", "review.md"), "---\nharness: claude\n---\nReview v1.\n")
	writeFile(t, filepath.Join(rf.factoryDir, "prompts", "rules.md"), "New rules v2.\n")
	writeFile(t, filepath.Join(rf.factoryDir, "scripts", "lint.sh"), "#!/bin/sh\necho lint\n")
	writeFile(t, filepath.Join(rf.factoryDir, "pipelines", "fast.yaml"), "description: Fast pipeline.\nsteps:\n  - name: work\n    agent: implement\n")
	writeFile(t, filepath.Join(rf.factoryDir, "pipelines", "default.yaml"), "description: Default v2.\nsteps:\n  - name: work\n    run: echo new-step\n")
	writeFile(t, filepath.Join(rf.factoryDir, "automations", "nightly.md"), "---\nschedule: \"0 9 * * *\"\ntimezone: UTC\nrepo: owner/beta\npipeline: fast\n---\nRun nightly checks.\n")

	status, res, errMsg = rf.postReload(t, rf.token)
	if status != http.StatusOK {
		t.Fatalf("reload failed: %d %q", status, errMsg)
	}
	if len(res.RestartNeeded) != 0 {
		t.Fatalf("unexpected restart_needed: %v", res.RestartNeeded)
	}
	for _, want := range []string{
		"server.default_pipeline: default -> fast",
		"server.run_timeout: 30m0s -> 45m0s",
		"github.handle: jidoka-bot -> new-bot",
		"github.auto_merge: true -> false",
		"github.steward_retries: 2 -> 4",
		"github.repositories: added owner/beta; removed owner/alpha",
		"linear: enabled",
		"pipeline added: fast",
		"pipeline updated: default",
		"agent added: review",
		"agent updated: implement",
		"prompt updated: rules.md",
		"script added: lint.sh",
		"automation added: nightly",
	} {
		if !slices.Contains(res.Changed, want) {
			t.Fatalf("changed = %q, missing %q", res.Changed, want)
		}
	}

	// Verify live endpoints serve the reloaded state.
	if repositories, err := rf.repositories(rf.token); err != nil || !slices.Contains(repositories, "owner/beta") || slices.Contains(repositories, "owner/alpha") {
		t.Fatalf("repositories = %v, err = %v", repositories, err)
	}
	if pipelines := rf.pipelines(t); pipelines.DefaultPipeline != "fast" || rf.pipeline(t, "fast") == nil {
		t.Fatalf("pipelines = %v", pipelines)
	}
	if agents := rf.agents(t); len(agents) != 2 || agents[0].Name != "implement" || agents[0].Harness != "codex" || agents[1].Name != "review" {
		t.Fatalf("agents = %v", agents)
	}
	if automations := rf.automations(t); !slices.ContainsFunc(automations, func(automation *jidokav1.Automation) bool { return automation.Name == "nightly" }) {
		t.Fatalf("automations = %v", automations)
	}
	if github := rf.githubSettings(t, false); github.Handle != "new-bot" || github.AutoMerge {
		t.Fatalf("github settings = %v", github)
	}
	if linear := rf.linearSettings(t); !linear.Enabled || linear.PollInterval.AsDuration() != 30*time.Second {
		t.Fatalf("linear settings = %v", linear)
	}

	// Disable Linear and remove the automation & legacy pipeline, then reload again.
	writeFile(t, rf.configPath, `server:
  listen: 127.0.0.1:0
  database: .jidoka/jobs.db
  factory: factory
  default_pipeline: default
  run_timeout: 45m

github:
  handle: new-bot
  auto_merge: false
  steward_retries: 4
  repositories:
    - owner/beta
`)
	if err := os.Remove(filepath.Join(rf.factoryDir, "automations", "nightly.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(rf.factoryDir, "pipelines", "legacy.yaml")); err != nil {
		t.Fatal(err)
	}
	status, res, errMsg = rf.postReload(t, rf.token)
	if status != http.StatusOK {
		t.Fatalf("second reload failed: %d %q", status, errMsg)
	}
	for _, want := range []string{"linear: disabled", "pipeline removed: legacy", "automation removed: nightly"} {
		if !slices.Contains(res.Changed, want) {
			t.Fatalf("changed = %q, missing %q", res.Changed, want)
		}
	}
	if linear := rf.linearSettings(t); linear.Enabled {
		t.Fatalf("linear settings after disable = %v", linear)
	}
}

func TestReloadRejectsInvalidConfigOrFactoryAndKeepsPreviousState(t *testing.T) {
	rf := newReloadFixture(t)
	origConfig, err := os.ReadFile(rf.configPath)
	if err != nil {
		t.Fatal(err)
	}
	origPipeline, err := os.ReadFile(filepath.Join(rf.factoryDir, "pipelines", "default.yaml"))
	if err != nil {
		t.Fatal(err)
	}

	assertUnchanged := func(t *testing.T) {
		t.Helper()
		if repositories, err := rf.repositories(rf.token); err != nil || !slices.Contains(repositories, "owner/alpha") {
			t.Fatalf("repositories changed after failed reload: %v, err = %v", repositories, err)
		}
		pipelines := rf.pipelines(t)
		if pipelines.DefaultPipeline != "default" || len(rf.pipeline(t, "default").Steps) != 1 || rf.pipeline(t, "default").Steps[0].Run != "echo old-step" {
			t.Fatalf("pipelines changed after failed reload: %v", pipelines)
		}
	}

	t.Run("bad factory pipeline", func(t *testing.T) {
		writeFile(t, filepath.Join(rf.factoryDir, "pipelines", "default.yaml"), "description: Broken.\nsteps:\n  - name: bad\n    agent: nonexistent-agent\n")
		t.Cleanup(func() { writeFile(t, filepath.Join(rf.factoryDir, "pipelines", "default.yaml"), string(origPipeline)) })
		status, _, errMsg := rf.postReload(t, rf.token)
		if status != http.StatusBadRequest || !strings.Contains(errMsg, "nonexistent-agent") {
			t.Fatalf("status = %d, err = %q", status, errMsg)
		}
		assertUnchanged(t)
	})

	t.Run("unknown key in config.yaml", func(t *testing.T) {
		writeFile(t, rf.configPath, string(origConfig)+"\nbogus_key: true\n")
		t.Cleanup(func() { writeFile(t, rf.configPath, string(origConfig)) })
		status, _, errMsg := rf.postReload(t, rf.token)
		if status != http.StatusBadRequest || !strings.Contains(errMsg, "unknown key bogus_key") {
			t.Fatalf("status = %d, err = %q", status, errMsg)
		}
		assertUnchanged(t)
	})

	t.Run("out of range github.steward_retries", func(t *testing.T) {
		writeFile(t, rf.configPath, string(origConfig)+"  steward_retries: 9\n")
		t.Cleanup(func() { writeFile(t, rf.configPath, string(origConfig)) })
		status, _, errMsg := rf.postReload(t, rf.token)
		if status != http.StatusBadRequest || !strings.Contains(errMsg, "github.steward_retries") {
			t.Fatalf("status = %d, err = %q", status, errMsg)
		}
		assertUnchanged(t)
	})

	t.Run("automation references removed repository", func(t *testing.T) {
		autoPath := filepath.Join(rf.factoryDir, "automations", "bad.md")
		writeFile(t, autoPath, "---\nschedule: \"0 9 * * *\"\ntimezone: UTC\nrepo: owner/unknown\npipeline: default\n---\nCheck things.\n")
		t.Cleanup(func() { _ = os.Remove(autoPath) })
		status, _, errMsg := rf.postReload(t, rf.token)
		if status != http.StatusBadRequest || !strings.Contains(errMsg, "owner/unknown") {
			t.Fatalf("status = %d, err = %q", status, errMsg)
		}
		assertUnchanged(t)
	})

	t.Run("missing github.handle", func(t *testing.T) {
		writeFile(t, rf.configPath, "server:\n  listen: 127.0.0.1:0\n  database: .jidoka/jobs.db\n  factory: factory\n")
		t.Cleanup(func() { writeFile(t, rf.configPath, string(origConfig)) })
		status, _, errMsg := rf.postReload(t, rf.token)
		if status != http.StatusBadRequest || !strings.Contains(errMsg, "github.handle") {
			t.Fatalf("status = %d, err = %q", status, errMsg)
		}
		assertUnchanged(t)
	})

	t.Run("github app rejects step longer than token lifetime", func(t *testing.T) {
		keyPath := writeAppKey(t)
		writeFile(t, rf.configPath, "server:\n  listen: 127.0.0.1:0\n  database: .jidoka/jobs.db\n  factory: factory\n  run_timeout: 2h\n\ngithub:\n  handle: jidoka-bot\n  repositories:\n    - owner/alpha\n  app:\n    id: 7\n    private_key_file: "+keyPath+"\n")
		t.Cleanup(func() { writeFile(t, rf.configPath, string(origConfig)) })
		status, _, errMsg := rf.postReload(t, rf.token)
		if status != http.StatusBadRequest || !strings.Contains(errMsg, "GitHub App tokens last") {
			t.Fatalf("status = %d, err = %q", status, errMsg)
		}
		if rf.server.state().app != nil {
			t.Fatal("failed reload mutated server.app")
		}
		assertUnchanged(t)
	})
}

func TestReloadNamesRestartRequiredSettingsAndDoesNotApplyThem(t *testing.T) {
	rf := newReloadFixture(t)
	origState := rf.server.state().config.Server

	writeFile(t, rf.configPath, `server:
  listen: 127.0.0.1:9999
  database: .jidoka/other.db
  orchestrator: durable
  factory: factory
  default_pipeline: default
  tls_cert: cert.pem
  tls_key: key.pem

github:
  handle: jidoka-bot
  repositories:
    - owner/alpha
    - owner/gamma
`)

	status, res, errMsg := rf.postReload(t, rf.token)
	if status != http.StatusOK {
		t.Fatalf("reload failed: %d %q", status, errMsg)
	}
	wantRestart := []string{"server.listen", "server.database", "server.orchestrator", "server.tls_cert", "server.tls_key"}
	if !slices.Equal(res.RestartNeeded, wantRestart) {
		t.Fatalf("restart_needed = %v, want %v", res.RestartNeeded, wantRestart)
	}
	if !slices.Contains(res.Changed, "github.repositories: added owner/gamma") {
		t.Fatalf("changed = %v, expected reloadable repo addition to still apply", res.Changed)
	}

	// Restart-only fields kept their startup values on the live server.
	cur := rf.server.state().config.Server
	if cur.Listen != origState.Listen || cur.Database != origState.Database || cur.Orchestrator != origState.Orchestrator || cur.TLSCert != origState.TLSCert || cur.TLSKey != origState.TLSKey {
		t.Fatalf("restart-only settings were mutated: got %+v, want %+v", cur, origState)
	}

	// Reloadable repository change took effect.
	if repositories, err := rf.repositories(rf.token); err != nil || !slices.Contains(repositories, "owner/gamma") {
		t.Fatalf("repositories = %v, err = %v", repositories, err)
	}

	// A second reload without restarting still reports the same restart-needed settings.
	status, res, errMsg = rf.postReload(t, rf.token)
	if status != http.StatusOK || len(res.Changed) != 0 || !slices.Equal(res.RestartNeeded, wantRestart) {
		t.Fatalf("second reload = %d %+v err=%q", status, res, errMsg)
	}
}

func TestReloadKeepsAlreadyQueuedAndRunningJobsOnTheirOriginalJobDefinition(t *testing.T) {
	rf := newReloadFixture(t)
	runnerToken := rf.newToken(t, "runner-1", identity.RoleRunner)

	// Job 1: running before reload.
	t1, _, err := rf.server.intake.Run(t.Context(), sources.RunRequest{
		Key: "job-1", Pipeline: "default", Vars: map[string]string{"repo": "owner/alpha"}, Prompt: "Running job",
	}, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if err := rf.server.engine.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	resp, body := rf.call(t, http.MethodPost, "/api/v1/runners/poll", runnerToken, runnerv1.PollRequest{Harnesses: []string{runnerv1.StepsHarness}})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("poll job-1 = %d %s", resp.StatusCode, body)
	}
	var runningReq runnerv1.RunRequest
	if err := json.Unmarshal(body, &runningReq); err != nil {
		t.Fatal(err)
	}
	if runningReq.JobID != t1.ID {
		t.Fatalf("claimed %s, want %s", runningReq.JobID, t1.ID)
	}

	// Job 2: queued before reload using the "legacy" pipeline (which will be deleted in reload).
	t2, _, err := rf.server.intake.Run(t.Context(), sources.RunRequest{
		Key: "job-2", Pipeline: "legacy", Vars: map[string]string{"repo": "owner/alpha"}, Prompt: "Queued legacy job",
	}, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if err := rf.server.engine.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Job 3: created before reload but not yet queued, using the "default" pipeline (which will be edited in reload).
	t3, _, err := rf.server.intake.Run(t.Context(), sources.RunRequest{
		Key: "job-3", Pipeline: "default", Vars: map[string]string{"repo": "owner/alpha"}, Prompt: "Awaiting job",
	}, "alice")
	if err != nil {
		t.Fatal(err)
	}

	// Now edit config & factory and reload: edit default pipeline + rules.md, delete legacy pipeline, change auto_merge & run_timeout.
	writeFile(t, rf.configPath, `server:
  listen: 127.0.0.1:0
  database: .jidoka/jobs.db
  factory: factory
  default_pipeline: default
  run_timeout: 15m

github:
  handle: reloaded-bot
  auto_merge: false
  repositories:
    - owner/alpha
`)
	writeFile(t, filepath.Join(rf.factoryDir, "pipelines", "default.yaml"), "description: Default v2.\nsteps:\n  - name: work-v2\n    run: echo new-step\n")
	writeFile(t, filepath.Join(rf.factoryDir, "prompts", "rules.md"), "New rules v2.\n")
	if err := os.Remove(filepath.Join(rf.factoryDir, "pipelines", "legacy.yaml")); err != nil {
		t.Fatal(err)
	}

	status, _, errMsg := rf.postReload(t, rf.token)
	if status != http.StatusOK {
		t.Fatalf("reload failed: %d %q", status, errMsg)
	}

	// Running Job 1 continues heartbeating and completes cleanly.
	if resp, body := rf.call(t, http.MethodPost, "/api/v1/runs/"+runningReq.RunID+"/heartbeat", runnerToken, struct{}{}); resp.StatusCode != http.StatusOK {
		t.Fatalf("heartbeat job-1 = %d %s", resp.StatusCode, body)
	}
	if resp, body := rf.call(t, http.MethodPost, "/api/v1/runs/"+runningReq.RunID+"/complete", runnerToken, runnerv1.Completion{
		State:  string(runs.Succeeded),
		Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Done."},
	}); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("complete job-1 = %d %s", resp.StatusCode, body)
	}

	// Queued Job 2 (whose pipeline "legacy" was deleted) still shows its original steps and claims with its original definition.
	if names := rf.pipelineStepNames(t, t2.ID); !slices.Equal(names, []string{"legacy-step"}) {
		t.Fatalf("job-2 steps = %v, want [legacy-step]", names)
	}
	resp, body = rf.call(t, http.MethodPost, "/api/v1/runners/poll", runnerToken, runnerv1.PollRequest{Harnesses: []string{runnerv1.StepsHarness}})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("poll job-2 = %d %s", resp.StatusCode, body)
	}
	var req2 runnerv1.RunRequest
	if err := json.Unmarshal(body, &req2); err != nil {
		t.Fatal(err)
	}
	if req2.JobID != t2.ID || len(req2.Steps) != 1 || req2.Steps[0].Run != "echo legacy-run" || req2.Files["prompts/rules.md"] != "Old rules v1.\n" || req2.Vars["auto_merge"] != "true" || req2.GitName != "jidoka-bot" || req2.TimeoutMillis != (30*time.Minute).Milliseconds() {
		t.Fatalf("job-2 got mutated definition: %+v", req2)
	}

	// Job 3 was created before the reload but its run is queued after it, so it
	// runs the reloaded definition.
	if err := rf.server.engine.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	resp, body = rf.call(t, http.MethodPost, "/api/v1/runners/poll", runnerToken, runnerv1.PollRequest{Harnesses: []string{runnerv1.StepsHarness}})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("poll job-3 = %d %s", resp.StatusCode, body)
	}
	var req3 runnerv1.RunRequest
	if err := json.Unmarshal(body, &req3); err != nil {
		t.Fatal(err)
	}
	if req3.JobID != t3.ID || len(req3.Steps) != 1 || req3.Steps[0].Name != "work-v2" || req3.Steps[0].Run != "echo new-step" || req3.Files["prompts/rules.md"] != "New rules v2.\n" {
		t.Fatalf("job-3 did not get the reloaded definition: %+v", req3)
	}

	// A new job created AFTER reload gets the new definition.
	t4, _, err := rf.server.intake.Run(t.Context(), sources.RunRequest{
		Key: "job-4", Pipeline: "default", Vars: map[string]string{"repo": "owner/alpha"}, Prompt: "New job",
	}, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if err := rf.server.engine.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	resp, body = rf.call(t, http.MethodPost, "/api/v1/runners/poll", runnerToken, runnerv1.PollRequest{Harnesses: []string{runnerv1.StepsHarness}})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("poll job-4 = %d %s", resp.StatusCode, body)
	}
	var req4 runnerv1.RunRequest
	if err := json.Unmarshal(body, &req4); err != nil {
		t.Fatal(err)
	}
	if req4.JobID != t4.ID || len(req4.Steps) != 1 || req4.Steps[0].Name != "work-v2" || req4.Steps[0].Run != "echo new-step" || req4.Files["prompts/rules.md"] != "New rules v2.\n" || req4.Vars["auto_merge"] != "false" || req4.GitName != "reloaded-bot" || req4.TimeoutMillis != (15*time.Minute).Milliseconds() {
		t.Fatalf("job-4 did not get reloaded definition: %+v", req4)
	}

	// A new job requesting the removed "legacy" pipeline is rejected.
	if _, _, err := rf.server.intake.Run(t.Context(), sources.RunRequest{
		Key: "job-5", Pipeline: "legacy", Vars: map[string]string{"repo": "owner/alpha"}, Prompt: "Should fail",
	}, "alice"); err == nil || !strings.Contains(err.Error(), `pipeline "legacy" does not exist`) {
		t.Fatalf("expected missing pipeline error, got %v", err)
	}
}

func TestReloadRequiresFullOperatorToken(t *testing.T) {
	rf := newReloadFixture(t)
	runnerToken := rf.newToken(t, "runner-1", identity.RoleRunner)
	readToken := rf.newScopedToken(t, "watcher", identity.ScopeRead)
	runToken := rf.newScopedToken(t, "bot", identity.ScopeRun)

	for _, tc := range []struct {
		name  string
		token string
		want  int
	}{
		{"unauthenticated", "", http.StatusUnauthorized},
		{"runner token", runnerToken, http.StatusForbidden},
		{"read scope", readToken, http.StatusForbidden},
		{"run scope", runToken, http.StatusForbidden},
		{"full operator", rf.token, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, _, errMsg := rf.postReload(t, tc.token)
			if status != tc.want {
				t.Fatalf("status = %d, want %d (err=%q)", status, tc.want, errMsg)
			}
		})
	}
}

func TestReloadConcurrentReadsAndServeLinearLifecycle(t *testing.T) {
	t.Setenv(config.LinearTokenEnv, "lin_test_token")
	rf := newReloadFixture(t)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	listening := make(chan net.Addr, 1)
	serveDone := make(chan error, 1)
	go func() {
		serveDone <- rf.server.Serve(ctx, func(addr net.Addr) { listening <- addr })
	}()
	addr := <-listening
	baseURL := "http://" + addr.String()

	var wg sync.WaitGroup
	stopReaders := make(chan struct{})
	for _, path := range []string{
		"/api/jidoka.v1.PipelineService/ListPipelines?encoding=json&message=%7B%7D",
		"/api/jidoka.v1.AgentService/ListAgents?encoding=json&message=%7B%7D",
		"/api/jidoka.v1.AutomationService/ListAutomations?encoding=json&message=%7B%7D",
		"/api/jidoka.v1.SetupService/ListRepositories?encoding=json&message=%7B%7D",
		"/api/jidoka.v1.SetupService/GetLinearSettings?encoding=json&message=%7B%7D",
	} {
		wg.Add(1)
		go func(route string) {
			defer wg.Done()
			client := &http.Client{Timeout: 5 * time.Second}
			for {
				select {
				case <-stopReaders:
					return
				default:
				}
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+route, nil)
				if err != nil {
					return
				}
				req.Header.Set("Authorization", "Bearer "+rf.token)
				resp, err := client.Do(req)
				if err == nil {
					_, _ = io.Copy(io.Discard, resp.Body)
					resp.Body.Close()
				}
			}
		}(path)
	}

	// Toggle Linear on and off while Serve and concurrent readers run.
	for i := range 3 {
		if i%2 == 0 {
			writeFile(t, rf.configPath, `server:
  listen: 127.0.0.1:0
  database: .jidoka/jobs.db
  factory: factory
  default_pipeline: default

github:
  handle: jidoka-bot
  repositories:
    - owner/alpha

linear:
  app_user_id: app-1
  allowed_users: [user-1]
  poll_interval: 10m
  teams:
    ENG: owner/alpha
`)
		} else {
			writeFile(t, rf.configPath, `server:
  listen: 127.0.0.1:0
  database: .jidoka/jobs.db
  factory: factory
  default_pipeline: default

github:
  handle: jidoka-bot
  repositories:
    - owner/alpha
`)
		}
		if _, err := rf.server.Reload(ctx); err != nil {
			t.Fatalf("reload %d: %v", i, err)
		}
	}

	close(stopReaders)
	wg.Wait()
	cancel()
	select {
	case err := <-serveDone:
		if err != nil {
			t.Fatalf("serve error: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Serve did not stop after cancellation")
	}
}

func TestReloadConcurrentWithServeStartup(t *testing.T) {
	rf := newReloadFixture(t)
	for range 5 {
		ctx, cancel := context.WithCancel(t.Context())
		reloaded := make(chan error, 1)
		serveDone := make(chan error, 1)
		go func() {
			serveDone <- rf.server.Serve(ctx, func(net.Addr) {
				go func() {
					_, err := rf.server.Reload(ctx)
					reloaded <- err
				}()
			})
		}()
		if err := <-reloaded; err != nil {
			cancel()
			t.Fatalf("concurrent Reload during Serve startup: %v", err)
		}
		cancel()
		select {
		case err := <-serveDone:
			if err != nil {
				t.Fatalf("Serve error: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("Serve did not stop after cancellation")
		}
	}
}

func TestReloadCancelledAndRerunQueuedJobUsesReloadedConfig(t *testing.T) {
	reloadConfigV2 := func(t *testing.T, rf *reloadFixture) {
		t.Helper()
		writeFile(t, rf.configPath, `server:
  listen: 127.0.0.1:0
  database: .jidoka/jobs.db
  factory: factory
  default_pipeline: default
  run_timeout: 15m

github:
  handle: reloaded-bot
  auto_merge: false
  repositories:
    - owner/alpha
`)
		writeFile(t, filepath.Join(rf.factoryDir, "pipelines", "default.yaml"), "description: Default v2.\nsteps:\n  - name: work-v2\n    run: echo new-step\n")
		writeFile(t, filepath.Join(rf.factoryDir, "prompts", "rules.md"), "New rules v2.\n")
	}

	assertReloadedRun := func(t *testing.T, req runnerv1.RunRequest, jobID string) {
		t.Helper()
		if req.JobID != jobID || len(req.Steps) != 1 || req.Steps[0].Name != "work-v2" || req.Steps[0].Run != "echo new-step" || req.Files["prompts/rules.md"] != "New rules v2.\n" || req.Vars["auto_merge"] != "false" || req.GitName != "reloaded-bot" || req.TimeoutMillis != (15*time.Minute).Milliseconds() {
			t.Fatalf("rerun got stale pre-reload definition: %+v", req)
		}
	}

	t.Run("cancel and rerun via HTTP API", func(t *testing.T) {
		rf := newReloadFixture(t)
		runnerToken := rf.newToken(t, "runner-1", identity.RoleRunner)

		tk, _, err := rf.server.intake.Run(t.Context(), sources.RunRequest{
			Key: "rerun-http", Pipeline: "default", Vars: map[string]string{"repo": "owner/alpha"}, Prompt: "Queued job",
		}, "alice")
		if err != nil {
			t.Fatal(err)
		}
		if err := rf.server.engine.Tick(t.Context()); err != nil {
			t.Fatal(err)
		}

		reloadConfigV2(t, rf)
		if status, _, errMsg := rf.postReload(t, rf.token); status != http.StatusOK {
			t.Fatalf("reload failed: %d %q", status, errMsg)
		}

		// A run queued before the reload keeps its pipeline until it is cancelled.
		if names := rf.pipelineStepNames(t, tk.ID); !slices.Equal(names, []string{"work"}) {
			t.Fatalf("pre-cancel steps = %v, want [work]", names)
		}

		if _, err := rf.cancelJob(t, tk.ID, rf.token); err != nil {
			t.Fatalf("cancel: %v", err)
		}
		if _, err := rf.rerunJob(t, tk.ID, "", rf.token); err != nil {
			t.Fatalf("rerun: %v", err)
		}

		// After cancel + rerun, GetJob must reflect the reloaded pipeline steps.
		if names := rf.pipelineStepNames(t, tk.ID); !slices.Equal(names, []string{"work-v2"}) {
			t.Fatalf("post-rerun steps = %v, want [work-v2]", names)
		}

		if err := rf.server.engine.Tick(t.Context()); err != nil {
			t.Fatal(err)
		}
		resp, body := rf.call(t, http.MethodPost, "/api/v1/runners/poll", runnerToken, runnerv1.PollRequest{Harnesses: []string{runnerv1.StepsHarness}})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("poll rerun = %d %s", resp.StatusCode, body)
		}
		var req runnerv1.RunRequest
		if err := json.Unmarshal(body, &req); err != nil {
			t.Fatal(err)
		}
		assertReloadedRun(t, req, tk.ID)
	})

	t.Run("direct store cancel and rerun runs the reloaded config", func(t *testing.T) {
		rf := newReloadFixture(t)
		runnerToken := rf.newToken(t, "runner-1", identity.RoleRunner)

		tk, _, err := rf.server.intake.Run(t.Context(), sources.RunRequest{
			Key: "rerun-store", Pipeline: "default", Vars: map[string]string{"repo": "owner/alpha"}, Prompt: "Queued job",
		}, "alice")
		if err != nil {
			t.Fatal(err)
		}
		if err := rf.server.engine.Tick(t.Context()); err != nil {
			t.Fatal(err)
		}

		reloadConfigV2(t, rf)
		if status, _, errMsg := rf.postReload(t, rf.token); status != http.StatusOK {
			t.Fatalf("reload failed: %d %q", status, errMsg)
		}

		// Cancel and rerun directly via store, as trackers do.
		if _, err := rf.store.Cancel(t.Context(), tk.ID, "linear"); err != nil {
			t.Fatal(err)
		}
		if _, err := rf.store.Rerun(t.Context(), tk.ID, "linear"); err != nil {
			t.Fatal(err)
		}

		if names := rf.pipelineStepNames(t, tk.ID); !slices.Equal(names, []string{"work-v2"}) {
			t.Fatalf("post-rerun steps = %v, want [work-v2]", names)
		}

		if err := rf.server.engine.Tick(t.Context()); err != nil {
			t.Fatal(err)
		}
		resp, body := rf.call(t, http.MethodPost, "/api/v1/runners/poll", runnerToken, runnerv1.PollRequest{Harnesses: []string{runnerv1.StepsHarness}})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("poll rerun = %d %s", resp.StatusCode, body)
		}
		var req runnerv1.RunRequest
		if err := json.Unmarshal(body, &req); err != nil {
			t.Fatal(err)
		}
		assertReloadedRun(t, req, tk.ID)
	})

	t.Run("claimed before the reload then replied to", func(t *testing.T) {
		rf := newReloadFixture(t)
		runnerToken := rf.newToken(t, "runner-1", identity.RoleRunner)

		tk, _, err := rf.server.intake.Run(t.Context(), sources.RunRequest{
			Key: "race-reply", Pipeline: "default", Vars: map[string]string{"repo": "owner/alpha"}, Prompt: "Queued job",
		}, "alice")
		if err != nil {
			t.Fatal(err)
		}
		if err := rf.server.engine.Tick(t.Context()); err != nil {
			t.Fatal(err)
		}

		// Runner claims and completes the pre-reload run.
		resp, body := rf.call(t, http.MethodPost, "/api/v1/runners/poll", runnerToken, runnerv1.PollRequest{Harnesses: []string{runnerv1.StepsHarness}})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("poll initial = %d %s", resp.StatusCode, body)
		}
		var firstReq runnerv1.RunRequest
		if err := json.Unmarshal(body, &firstReq); err != nil {
			t.Fatal(err)
		}
		if resp, body := rf.call(t, http.MethodPost, "/api/v1/runs/"+firstReq.RunID+"/complete", runnerToken, runnerv1.Completion{
			State:  string(runs.Succeeded),
			Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Done."},
		}); resp.StatusCode != http.StatusNoContent {
			t.Fatalf("complete initial = %d %s", resp.StatusCode, body)
		}

		reloadConfigV2(t, rf)
		if status, _, errMsg := rf.postReload(t, rf.token); status != http.StatusOK {
			t.Fatalf("reload failed: %d %q", status, errMsg)
		}

		// Reply on the finished job to start a new post-reload run.
		if _, err := rf.store.Reply(t.Context(), tk.ID, "alice", []jobs.Comment{{Body: "Try again."}}); err != nil {
			t.Fatal(err)
		}
		if names := rf.pipelineStepNames(t, tk.ID); !slices.Equal(names, []string{"work-v2"}) {
			t.Fatalf("post-reply steps = %v, want [work-v2]", names)
		}
		if err := rf.server.engine.Tick(t.Context()); err != nil {
			t.Fatal(err)
		}
		resp, body = rf.call(t, http.MethodPost, "/api/v1/runners/poll", runnerToken, runnerv1.PollRequest{Harnesses: []string{runnerv1.StepsHarness}})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("poll reply = %d %s", resp.StatusCode, body)
		}
		var secondReq runnerv1.RunRequest
		if err := json.Unmarshal(body, &secondReq); err != nil {
			t.Fatal(err)
		}
		assertReloadedRun(t, secondReq, tk.ID)
	})
}

func TestReloadGetJobWaitingForHonorsTheFactoryTheRunWasQueuedWith(t *testing.T) {
	rf := newReloadFixture(t)
	runnerToken := rf.newToken(t, "claude-runner", identity.RoleRunner)

	// Configure pipelines with distinct harness needs before reload:
	// - default: claude
	// - review: codex
	// - legacy: codex (will be removed on reload)
	writeFile(t, filepath.Join(rf.factoryDir, "agents", "coder.md"), "---\nharness: claude\n---\nCode.\n")
	writeFile(t, filepath.Join(rf.factoryDir, "agents", "reviewer.md"), "---\nharness: codex\n---\nReview.\n")
	writeFile(t, filepath.Join(rf.factoryDir, "pipelines", "default.yaml"), "description: Default.\nsteps:\n  - name: code\n    agent: coder\n")
	writeFile(t, filepath.Join(rf.factoryDir, "pipelines", "review.yaml"), "description: Review.\nsteps:\n  - name: review\n    agent: reviewer\n")
	writeFile(t, filepath.Join(rf.factoryDir, "pipelines", "legacy.yaml"), "description: Legacy.\nsteps:\n  - name: legacy-review\n    agent: reviewer\n")
	if status, _, errMsg := rf.postReload(t, rf.token); status != http.StatusOK {
		t.Fatalf("initial reload failed: %d %q", status, errMsg)
	}

	// Register an online probed runner that only has claude (no codex).
	if resp, body := rf.call(t, http.MethodPost, "/api/v1/runners/poll", runnerToken, runnerv1.PollRequest{
		Harnesses: []string{runnerv1.StepsHarness, "claude"},
		Probed:    true,
	}); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("initial runner poll = %d %s", resp.StatusCode, body)
	}

	waitingFor := func(id string) []string {
		t.Helper()
		return rf.jobDetail(t, id).WaitingForHarnesses
	}

	// Queue three jobs before reload.
	tReview, _, err := rf.server.intake.Run(t.Context(), sources.RunRequest{
		Key: "wf-review", Pipeline: "review", Vars: map[string]string{"repo": "owner/alpha"}, Prompt: "Review",
	}, "alice")
	if err != nil {
		t.Fatal(err)
	}
	tLegacy, _, err := rf.server.intake.Run(t.Context(), sources.RunRequest{
		Key: "wf-legacy", Pipeline: "legacy", Vars: map[string]string{"repo": "owner/alpha"}, Prompt: "Legacy",
	}, "alice")
	if err != nil {
		t.Fatal(err)
	}
	tDefault, _, err := rf.server.intake.Run(t.Context(), sources.RunRequest{
		Key: "wf-default", Pipeline: "default", Vars: map[string]string{"repo": "owner/alpha"}, Prompt: "Default",
	}, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if err := rf.server.engine.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Reload: swap harness needs (default -> codex, review -> claude) and remove legacy.
	writeFile(t, filepath.Join(rf.factoryDir, "pipelines", "default.yaml"), "description: Default v2.\nsteps:\n  - name: code\n    agent: reviewer\n")
	writeFile(t, filepath.Join(rf.factoryDir, "pipelines", "review.yaml"), "description: Review v2.\nsteps:\n  - name: review\n    agent: coder\n")
	if err := os.Remove(filepath.Join(rf.factoryDir, "pipelines", "legacy.yaml")); err != nil {
		t.Fatal(err)
	}
	if status, _, errMsg := rf.postReload(t, rf.token); status != http.StatusOK {
		t.Fatalf("swap reload failed: %d %q", status, errMsg)
	}

	// Queued jobs report waiting_for from the factory they were queued with, matching Assign.
	if got := waitingFor(tReview.ID); !slices.Equal(got, []string{"codex"}) {
		t.Fatalf("queued review waiting_for = %v, want [codex]", got)
	}
	if got := waitingFor(tLegacy.ID); !slices.Equal(got, []string{"codex"}) {
		t.Fatalf("queued removed legacy waiting_for = %v, want [codex]", got)
	}
	if got := waitingFor(tDefault.ID); len(got) != 0 {
		t.Fatalf("queued default waiting_for = %v, want empty", got)
	}

	// The claude-only runner claims the default job queued before the reload (and cannot claim review or legacy).
	resp, body := rf.call(t, http.MethodPost, "/api/v1/runners/poll", runnerToken, runnerv1.PollRequest{
		Harnesses: []string{runnerv1.StepsHarness, "claude"},
		Probed:    true,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("poll queued default = %d %s", resp.StatusCode, body)
	}
	var claimed runnerv1.RunRequest
	if err := json.Unmarshal(body, &claimed); err != nil {
		t.Fatal(err)
	}
	if claimed.JobID != tDefault.ID {
		t.Fatalf("claimed %s, want %s", claimed.JobID, tDefault.ID)
	}
	if resp, body := rf.call(t, http.MethodPost, "/api/v1/runners/poll", runnerToken, runnerv1.PollRequest{
		Harnesses: []string{runnerv1.StepsHarness, "claude"},
		Probed:    true,
	}); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 while only jobs queued for codex remain, got %d %s", resp.StatusCode, body)
	}

	// A new post-reload default job uses the reloaded factory (needs codex).
	tNewDefault, _, err := rf.server.intake.Run(t.Context(), sources.RunRequest{
		Key: "wf-new-default", Pipeline: "default", Vars: map[string]string{"repo": "owner/alpha"}, Prompt: "New default",
	}, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if err := rf.server.engine.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := waitingFor(tNewDefault.ID); !slices.Equal(got, []string{"codex"}) {
		t.Fatalf("new default waiting_for = %v, want [codex]", got)
	}

	// Cancelling and rerunning tReview switches it to reloaded review (needs claude -> unblocked).
	if _, err := rf.cancelJob(t, tReview.ID, rf.token); err != nil {
		t.Fatalf("cancel review: %v", err)
	}
	if _, err := rf.rerunJob(t, tReview.ID, "", rf.token); err != nil {
		t.Fatalf("rerun review: %v", err)
	}
	if err := rf.server.engine.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := waitingFor(tReview.ID); len(got) != 0 {
		t.Fatalf("rerun review waiting_for = %v, want empty", got)
	}
	resp, body = rf.call(t, http.MethodPost, "/api/v1/runners/poll", runnerToken, runnerv1.PollRequest{
		Harnesses: []string{runnerv1.StepsHarness, "claude"},
		Probed:    true,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("poll rerun review = %d %s", resp.StatusCode, body)
	}
	var rerunClaimed runnerv1.RunRequest
	if err := json.Unmarshal(body, &rerunClaimed); err != nil {
		t.Fatal(err)
	}
	if rerunClaimed.JobID != tReview.ID {
		t.Fatalf("claimed %s, want %s", rerunClaimed.JobID, tReview.ID)
	}
}

func TestReloadDetectsRunsOnChanges(t *testing.T) {
	rf := newReloadFixture(t)
	autoPath := filepath.Join(rf.factoryDir, "automations", "nightly.md")
	pipelinePath := filepath.Join(rf.factoryDir, "pipelines", "default.yaml")

	writeFile(t, autoPath, "---\nschedule: \"0 9 * * *\"\ntimezone: UTC\nrepo: owner/alpha\npipeline: default\nruns_on:\n  - linux\n---\nRun nightly checks.\n")
	status, res, errMsg := rf.postReload(t, rf.token)
	if status != http.StatusOK || !slices.Contains(res.Changed, "automation added: nightly") {
		t.Fatalf("initial reload = %d %+v err=%q", status, res, errMsg)
	}

	// Change only runs_on on both the pipeline and the file automation.
	writeFile(t, pipelinePath, "description: Default v1.\nruns_on:\n  - macos\nsteps:\n  - name: work\n    run: echo old-step\n")
	writeFile(t, autoPath, "---\nschedule: \"0 9 * * *\"\ntimezone: UTC\nrepo: owner/alpha\npipeline: default\nruns_on:\n  - gpu\n  - vpc\n---\nRun nightly checks.\n")

	status, res, errMsg = rf.postReload(t, rf.token)
	if status != http.StatusOK {
		t.Fatalf("runs_on reload failed: %d %q", status, errMsg)
	}
	for _, want := range []string{"pipeline updated: default", "automation updated: nightly"} {
		if !slices.Contains(res.Changed, want) {
			t.Fatalf("changed = %q, missing %q", res.Changed, want)
		}
	}

	if pipeline := rf.pipeline(t, "default"); !slices.Equal(pipeline.RunsOn, []string{"macos"}) {
		t.Fatalf("pipeline = %v", pipeline)
	}
	if automations := rf.automations(t); len(automations) != 1 || !slices.Equal(automations[0].Spec.RunsOn, []string{"gpu", "vpc"}) {
		t.Fatalf("automations = %v", automations)
	}

	// Reloading again with identical runs_on reports no changes.
	status, res, errMsg = rf.postReload(t, rf.token)
	if status != http.StatusOK || len(res.Changed) != 0 {
		t.Fatalf("no-op reload after runs_on update = %d %+v err=%q", status, res, errMsg)
	}
}

func TestReloadDetectsPipelineInputsAndAutomationVarsChanges(t *testing.T) {
	rf := newReloadFixture(t)
	deployPath := filepath.Join(rf.factoryDir, "pipelines", "deploy.yaml")
	autoPath := filepath.Join(rf.factoryDir, "automations", "deploy-nightly.md")
	writeFile(t, deployPath, "description: Deploy.\ninputs:\n  env:\n    description: Target env\n    default: staging\nsteps:\n  - name: deploy\n    run: echo deploy\n")
	writeFile(t, autoPath, "---\nschedule: \"0 9 * * *\"\ntimezone: UTC\nrepo: owner/alpha\npipeline: deploy\nvars:\n  env: staging\n---\nDeploy nightly.\n")

	status, res, errMsg := rf.postReload(t, rf.token)
	if status != http.StatusOK || !slices.Contains(res.Changed, "pipeline added: deploy") || !slices.Contains(res.Changed, "automation added: deploy-nightly") {
		t.Fatalf("initial reload = %d %+v err=%q", status, res, errMsg)
	}

	// No-op reload with identical inputs/vars reports no changes.
	status, res, errMsg = rf.postReload(t, rf.token)
	if status != http.StatusOK || len(res.Changed) != 0 {
		t.Fatalf("no-op reload = %d %+v err=%q", status, res, errMsg)
	}

	// Updating only pipeline input default and automation vars triggers pipeline & automation updated diffs.
	writeFile(t, deployPath, "description: Deploy.\ninputs:\n  env:\n    description: Target env\n    default: prod\nsteps:\n  - name: deploy\n    run: echo deploy\n")
	writeFile(t, autoPath, "---\nschedule: \"0 9 * * *\"\ntimezone: UTC\nrepo: owner/alpha\npipeline: deploy\nvars:\n  env: prod\n---\nDeploy nightly.\n")
	status, res, errMsg = rf.postReload(t, rf.token)
	if status != http.StatusOK || !slices.Contains(res.Changed, "pipeline updated: deploy") || !slices.Contains(res.Changed, "automation updated: deploy-nightly") {
		t.Fatalf("updated reload = %d %+v err=%q", status, res, errMsg)
	}

	// Making default_pipeline declare a required input rejects reload cleanly.
	defaultPath := filepath.Join(rf.factoryDir, "pipelines", "default.yaml")
	origDefault, err := os.ReadFile(defaultPath)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, defaultPath, "description: Broken default.\ninputs:\n  target:\n    description: Required\nsteps:\n  - name: work\n    run: echo ok\n")
	t.Cleanup(func() { writeFile(t, defaultPath, string(origDefault)) })
	status, _, errMsg = rf.postReload(t, rf.token)
	if status != http.StatusBadRequest || !strings.Contains(errMsg, "required inputs (target)") {
		t.Fatalf("reload default_pipeline with required input = %d %q", status, errMsg)
	}
}

// Forges reload live: a new Forgejo's repositories become projects and its
// host gets a forge, and changing its settings or token is reported without
// showing the token.
func TestReloadAppliesForges(t *testing.T) {
	rf := newReloadFixture(t)
	t.Setenv("FORGEJO_TOKEN", "first-token")
	forges := func(handle string) string {
		return `server:
  listen: 127.0.0.1:0
  database: .jidoka/jobs.db
  factory: factory
  default_pipeline: default
  run_timeout: 30m

github:
  handle: jidoka-bot
  repositories:
    - owner/alpha

forges:
  - host: git.example.com
    kind: forgejo
    handle: ` + handle + `
    repositories: [team/app]
    token_env: FORGEJO_TOKEN
`
	}
	writeFile(t, rf.configPath, forges("jidoka"))
	status, res, errMsg := rf.postReload(t, rf.token)
	if status != http.StatusOK {
		t.Fatalf("reload failed: %d %q", status, errMsg)
	}
	for _, want := range []string{"forges: added git.example.com", "forges.repositories: added git.example.com/team/app"} {
		if !slices.Contains(res.Changed, want) {
			t.Fatalf("changed = %q, missing %q", res.Changed, want)
		}
	}
	if _, err := rf.server.state().forges.For(forge.RepoRef{Host: "git.example.com", Owner: "team", Name: "app"}); err != nil {
		t.Fatalf("no forge serves the new host: %v", err)
	}
	if repositories, err := rf.repositories(rf.token); err != nil || !slices.Contains(repositories, "git.example.com/team/app") || !slices.Contains(repositories, "owner/alpha") {
		t.Fatalf("repositories = %v, err = %v", repositories, err)
	}

	t.Setenv("FORGEJO_TOKEN", "second-token")
	writeFile(t, rf.configPath, forges("jidoka-two"))
	if status, res, errMsg = rf.postReload(t, rf.token); status != http.StatusOK {
		t.Fatalf("reload failed: %d %q", status, errMsg)
	}
	if !slices.Contains(res.Changed, "forges: changed git.example.com (handle, token)") || strings.Contains(strings.Join(res.Changed, " "), "second-token") {
		t.Fatalf("changed = %q", res.Changed)
	}
}
