package controlplane_test

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/controlplane"
	"github.com/LeonBerner/tsune/internal/controlplane/planetest"
	"github.com/LeonBerner/tsune/internal/fakeforgejo"
	"github.com/LeonBerner/tsune/internal/fakegh"
)

type reloadable struct {
	*planetest.Plane
	files factoryFiles
}

var onDiskSections = []string{
	"server:\n  listen: 127.0.0.1:0\n  factory: factory\n  default_pipeline: default\n  run_timeout: 30m\n",
	"github:\n  handle: tsune-bot\n  repositories:\n    - owner/alpha\n",
	"projects:\n  owner/alpha:\n    auto_merge: true\n    daily_budget: {usd: 50}\n",
}

func withSections(sections ...string) string {
	all := slices.Clone(onDiskSections)
	for _, section := range sections {
		name, _, _ := strings.Cut(section, ":")
		if i := slices.IndexFunc(all, func(s string) bool { return strings.HasPrefix(s, name+":") }); i >= 0 {
			all[i] = section
		} else {
			all = append(all, section)
		}
	}
	return strings.Join(all, "\n")
}

func startReloadable(t *testing.T, options planetest.Options, sections ...string) *reloadable {
	t.Helper()
	files := newFactoryFiles(t)
	files.write(t, "agents/implement.md", "---\nharness: claude\nmodel: sonnet\n---\nImplement v1.\n")
	files.write(t, "prompts/rules.md", "Old rules v1.\n")
	files.write(t, "scripts/ours.sh", "#!/bin/sh\necho check-v1\n")
	files.write(t, "pipelines/default.yaml", "description: Default v1.\nsteps:\n  - name: work\n    run: echo old-step\n")
	files.write(t, "pipelines/legacy.yaml", "description: Legacy pipeline.\nsteps:\n  - name: legacy-step\n    run: echo legacy-run\n")
	files.configure(t, withSections(sections...))
	return &reloadable{Plane: files.start(t, options), files: files}
}

func (r *reloadable) configure(t *testing.T, sections ...string) {
	t.Helper()
	r.files.configure(t, withSections(sections...))
}

func (r *reloadable) reload(t *testing.T) *tsunev1.ReloadResponse {
	t.Helper()
	return planetest.Must(t, r.Operator.Pipelines.Reload, &tsunev1.ReloadRequest{})
}

func (r *reloadable) changes(t *testing.T, want ...string) *tsunev1.ReloadResponse {
	t.Helper()
	reloaded := r.reload(t)
	for _, change := range want {
		if !slices.Contains(reloaded.Changed, change) {
			t.Fatalf("changed = %q, missing %q", reloaded.Changed, change)
		}
	}
	return reloaded
}

func (r *reloadable) refuses(t *testing.T, want string) {
	t.Helper()
	if _, err := planetest.Call(t, r.Operator.Pipelines.Reload, &tsunev1.ReloadRequest{}); planetest.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), want) {
		t.Fatalf("reload = %v, want INVALID_ARGUMENT that says %q", err, want)
	}
}

func (r *reloadable) start(t *testing.T, key, pipeline string) *tsunev1.Job {
	t.Helper()
	request := planetest.NewJob(key)
	request.Repository, request.Pipeline = "owner/alpha", pipeline
	job := r.StartJob(t, request)
	r.Queued(t, job.Id)
	return job
}

func (r *reloadable) pipeline(t *testing.T, name string) *tsunev1.Pipeline {
	t.Helper()
	for _, pipeline := range pipelinesOf(t, r.Plane).Pipelines {
		if pipeline.Name == name {
			return pipeline
		}
	}
	return nil
}

func repositoriesOf(t *testing.T, p *planetest.Plane) []string {
	t.Helper()
	return planetest.Must(t, p.Operator.Setup.ListRepositories, &tsunev1.ListRepositoriesRequest{}).Repositories
}

func stepsOf(t *testing.T, p *planetest.Plane, id string) []string {
	t.Helper()
	var names []string
	for _, step := range p.Job(t, id).Steps {
		names = append(names, step.Name)
	}
	return names
}

func TestReloadAppliesConfigAndFactoryChanges(t *testing.T) {
	t.Setenv(config.LinearTokenEnv, "lin_test_token")
	r := startReloadable(t, planetest.Options{LinearURL: newLinear(t).URL})
	if reloaded := r.reload(t); len(reloaded.Changed) != 0 || len(reloaded.RestartNeeded) != 0 {
		t.Fatalf("no-op reload = %v", reloaded)
	}

	r.configure(t, `server:
  listen: 127.0.0.1:0
  factory: factory
  default_pipeline: fast
  run_timeout: 45m
  queue_timeout: 4h
`, `github:
  handle: new-bot
  steward_retries: 4
  review_bots: ["lint[bot]"]
  repositories:
    - owner/beta
`, "projects: {}\n", `linear:
  app_user_id: app-1
  allowed_users: [user-1]
  poll_interval: 30s
  teams:
    ENG: owner/beta
`)
	r.files.write(t, "agents/implement.md", "---\nharness: codex\nmodel: gpt-5-codex\n---\nImplement v2.\n")
	r.files.write(t, "agents/audit.md", "---\nharness: claude\n---\nAudit v1.\n")
	r.files.write(t, "prompts/rules.md", "New rules v2.\n")
	r.files.write(t, "scripts/lint.sh", "#!/bin/sh\necho lint\n")
	r.files.write(t, "skills/tidy/SKILL.md", "---\nname: tidy\ndescription: Tidy the code.\n---\n")
	r.files.write(t, "projects/owner/beta/prompts/rules.md", "Beta's rules.\n")
	r.files.write(t, "pipelines/fast.yaml", "description: Fast pipeline.\nsteps:\n  - name: work\n    agent: implement\n")
	r.files.write(t, "pipelines/default.yaml", "description: Default v2.\nsteps:\n  - name: work\n    run: echo new-step\n")
	r.files.write(t, "automations/nightly.md", "---\nschedule: \"0 9 * * *\"\ntimezone: UTC\nrepo: owner/beta\npipeline: fast\n---\nRun nightly checks.\n")

	reloaded := r.changes(t,
		"server.default_pipeline: default -> fast",
		"server.run_timeout: 30m0s -> 45m0s",
		"server.queue_timeout: none -> 4h0m0s",
		"github.handle: tsune-bot -> new-bot",
		"projects.owner/alpha.auto_merge: true -> false",
		"projects.owner/alpha.daily_budget: $50.00 -> no budget",
		"github.steward_retries: 2 -> 4",
		"github.review_bots: none -> lint[bot]",
		"github.repositories: added owner/beta; removed owner/alpha",
		"linear: enabled",
		"pipeline added: fast",
		"pipeline updated: default",
		"agent added: audit",
		"agent updated: implement",
		"prompt updated: rules.md",
		"script added: lint.sh",
		"skill file added: tidy/SKILL.md",
		"project overlay file added: owner/beta/prompts/rules.md",
		"automation added: nightly",
	)
	if len(reloaded.RestartNeeded) != 0 {
		t.Fatalf("unexpected restart_needed: %v", reloaded.RestartNeeded)
	}
	if repositories := repositoriesOf(t, r.Plane); !slices.Contains(repositories, "owner/beta") || slices.Contains(repositories, "owner/alpha") {
		t.Fatalf("repositories = %v", repositories)
	}
	if pipelines := pipelinesOf(t, r.Plane); pipelines.DefaultPipeline != "fast" || r.pipeline(t, "fast") == nil {
		t.Fatalf("pipelines = %v", pipelines)
	}
	agents := map[string]string{}
	for _, agent := range planetest.Must(t, r.Operator.Agents.ListAgents, &tsunev1.ListAgentsRequest{}).Agents {
		agents[agent.Name] = agent.Options.GetHarness()
	}
	if agents["implement"] != "codex" || agents["audit"] != "claude" {
		t.Fatalf("agents = %v", agents)
	}
	automationNamed(t, r.Plane, "nightly")
	job := startIn(t, r.Plane, "owner/beta", "queue-timeout")
	r.Queued(t, job.Id)
	if fails := r.Job(t, job.Id).Wait.GetFailsAt(); fails == nil || fails.AsTime().Sub(job.CreatedAt.AsTime()).Round(time.Minute) != 4*time.Hour {
		t.Fatalf("a job of %v fails at %v, want 4h later", job.CreatedAt.AsTime(), fails.AsTime())
	}
	if github := githubSettings(t, r.Plane, false); github.Handle != "new-bot" {
		t.Fatalf("github settings = %v", github)
	}
	if linear := linearSettings(t, r.Plane); !linear.Enabled || linear.PollInterval.AsDuration() != 30*time.Second {
		t.Fatalf("linear settings = %v", linear)
	}

	r.configure(t, `server:
  listen: 127.0.0.1:0
  factory: factory
  default_pipeline: default
  run_timeout: 45m
`, `github:
  handle: new-bot
  steward_retries: 4
  repositories:
    - owner/beta
`, "projects: {}\n")
	r.files.remove(t, "automations/nightly.md")
	r.files.remove(t, "pipelines/legacy.yaml")
	r.changes(t, "linear: disabled", "pipeline removed: legacy", "automation removed: nightly")
	if linear := linearSettings(t, r.Plane); linear.Enabled {
		t.Fatalf("linear settings after disable = %v", linear)
	}
}

func TestReloadRejectsInvalidConfigOrFactoryAndKeepsPreviousState(t *testing.T) {
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	r := startReloadable(t, planetest.Options{GitHubAPI: planetest.NewGitHubAPI(t)})
	for _, test := range []struct {
		name, file, content string
		config              string
		want                string
	}{
		{name: "bad factory pipeline", file: "pipelines/default.yaml", content: "description: Broken.\nsteps:\n  - name: bad\n    agent: nonexistent-agent\n", want: "nonexistent-agent"},
		{name: "bad skill", file: "skills/core/SKILL.md", content: "---\nname: core\n---\n", want: "skill core: SKILL.md: front matter has no description"},
		{name: "unknown key in config.yaml", config: withSections() + "\nbogus_key: true\n", want: "unknown key bogus_key"},
		{name: "out of range github.steward_retries", config: strings.Replace(withSections(), "github:\n", "github:\n  steward_retries: 9\n", 1), want: "github.steward_retries"},
		{name: "automation references removed repository", file: "automations/bad.md", content: "---\nschedule: \"0 9 * * *\"\ntimezone: UTC\nrepo: owner/unknown\npipeline: default\n---\nCheck things.\n", want: "owner/unknown"},
		{name: "missing github.handle and no token to ask", config: "server:\n  listen: 127.0.0.1:0\n  factory: factory\n", want: "github.handle"},
		{name: "github app rejects step longer than token lifetime", config: withSections("server:\n  listen: 127.0.0.1:0\n  factory: factory\n  run_timeout: 2h\n",
			"github:\n  handle: tsune-bot\n  repositories:\n    - owner/alpha\n  app:\n    id: 7\n    private_key_file: "+planetest.NewGitHubAPI(t).App(t).PrivateKeyFile+"\n"), want: "GitHub App tokens last"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if test.file != "" {
				before, err := os.ReadFile(r.files.path(test.file))
				r.files.write(t, test.file, test.content)
				defer func() {
					if err != nil {
						r.files.remove(t, test.file)
						return
					}
					r.files.write(t, test.file, string(before))
				}()
			}
			if test.config != "" {
				r.files.configure(t, test.config)
				defer r.configure(t)
			}
			r.refuses(t, test.want)
			if repositories := repositoriesOf(t, r.Plane); !slices.Contains(repositories, "owner/alpha") {
				t.Fatalf("repositories changed after failed reload: %v", repositories)
			}
			if pipeline := r.pipeline(t, "default"); pipelinesOf(t, r.Plane).DefaultPipeline != "default" || len(pipeline.Steps) != 1 || pipeline.Steps[0].Run != "echo old-step" {
				t.Fatalf("pipelines changed after failed reload: %v", pipeline)
			}
			if app := githubSettings(t, r.Plane, false).App; app != nil {
				t.Fatalf("a failed reload turned the GitHub App on: %v", app)
			}
		})
	}
}

func TestReloadNamesRestartRequiredSettingsAndDoesNotApplyThem(t *testing.T) {
	r := startReloadable(t, planetest.Options{})
	r.configure(t, `server:
  listen: 127.0.0.1:9999
  database: state/other.db
  factory: factory
  default_pipeline: default
  tls_cert: cert.pem
  tls_key: key.pem
`, `github:
  handle: tsune-bot
  repositories:
    - owner/alpha
    - owner/gamma
`)
	wantRestart := []string{"server.listen", "server.database", "server.tls_cert", "server.tls_key"}
	if reloaded := r.changes(t, "github.repositories: added owner/gamma"); !slices.Equal(reloaded.RestartNeeded, wantRestart) {
		t.Fatalf("restart_needed = %v, want %v", reloaded.RestartNeeded, wantRestart)
	}
	if repositories := repositoriesOf(t, r.Plane); !slices.Contains(repositories, "owner/gamma") {
		t.Fatalf("repositories = %v", repositories)
	}
	if reloaded := r.reload(t); len(reloaded.Changed) != 0 || !slices.Equal(reloaded.RestartNeeded, wantRestart) {
		t.Fatalf("second reload = %v", reloaded)
	}
}

func TestReloadKeepsAlreadyQueuedAndRunningJobsOnTheirOriginalJobDefinition(t *testing.T) {
	r := startReloadable(t, planetest.Options{})
	runner := r.NewRunner(t, "runner-1")
	first := r.start(t, "job-1", "default")
	running := runner.Next(t)
	if running.JobID != first.Id {
		t.Fatalf("claimed %s, want %s", running.JobID, first.Id)
	}
	second := r.start(t, "job-2", "legacy")

	r.configure(t, reloadedServer, reloadedGitHub, "projects: {}\n")
	r.files.write(t, "pipelines/default.yaml", reloadedPipeline)
	r.files.write(t, "prompts/rules.md", "New rules v2.\n")
	r.files.remove(t, "pipelines/legacy.yaml")
	r.reload(t)

	if runner.Heartbeat(t, running.RunID) {
		t.Fatal("the heartbeat of job-1 was answered with a cancel")
	}
	runner.Complete(t, running.RunID, planetest.Succeeded("Done."))
	if names := stepsOf(t, r.Plane, second.Id); !slices.Equal(names, []string{"legacy-step"}) {
		t.Fatalf("job-2 steps = %v, want [legacy-step]", names)
	}
	queued := runner.Next(t)
	if queued.JobID != second.Id || len(queued.Steps) != 1 || queued.Steps[0].Run != "echo legacy-run" || queued.Files["prompts/rules.md"] != "Old rules v1.\n" || queued.GitName != "tsune-bot" || queued.TimeoutMillis != (30*time.Minute).Milliseconds() {
		t.Fatalf("job-2 got mutated definition: %+v", queued)
	}
	if running.Vars["auto_merge"] != "true" || queued.Vars["auto_merge"] != "false" {
		t.Fatalf("auto_merge = %q before the reload and %q after it, want true and false", running.Vars["auto_merge"], queued.Vars["auto_merge"])
	}

	third := r.start(t, "job-3", "default")
	requireReloaded(t, runner.Next(t), third.Id)
	gone := planetest.NewJob("job-4")
	gone.Repository, gone.Pipeline = "owner/alpha", "legacy"
	if _, err := planetest.Call(t, r.Operator.Jobs.CreateJob, gone); err == nil || !strings.Contains(err.Error(), `pipeline "legacy" does not exist`) {
		t.Fatalf("expected missing pipeline error, got %v", err)
	}
}

const (
	reloadedServer   = "server:\n  listen: 127.0.0.1:0\n  factory: factory\n  default_pipeline: default\n  run_timeout: 15m\n"
	reloadedGitHub   = "github:\n  handle: reloaded-bot\n  repositories:\n    - owner/alpha\n"
	reloadedPipeline = "description: Default v2.\nsteps:\n  - name: work-v2\n    run: echo new-step\n"
)

func requireReloaded(t *testing.T, run *runnerv1.RunRequest, job string) {
	t.Helper()
	if run.JobID != job || len(run.Steps) != 1 || run.Steps[0].Name != "work-v2" || run.Steps[0].Run != "echo new-step" || run.Files["prompts/rules.md"] != "New rules v2.\n" || run.Vars["auto_merge"] != "false" || run.GitName != "reloaded-bot" || run.TimeoutMillis != (15*time.Minute).Milliseconds() {
		t.Fatalf("job %s did not get the reloaded definition: %+v", job, run)
	}
}

func TestReloadConcurrentReadsAndServeLinearLifecycle(t *testing.T) {
	t.Setenv(config.LinearTokenEnv, "lin_test_token")
	linear := newLinear(t)
	r := startReloadable(t, planetest.Options{LinearURL: linear.URL})

	var wg sync.WaitGroup
	stopReaders := make(chan struct{})
	for _, path := range []string{
		"/api/tsune.v1.PipelineService/ListPipelines",
		"/api/tsune.v1.AgentService/ListAgents",
		"/api/tsune.v1.AutomationService/ListAutomations",
		"/api/tsune.v1.SetupService/ListRepositories",
		"/api/tsune.v1.SetupService/GetLinearSettings",
	} {
		wg.Go(func() {
			for {
				select {
				case <-stopReaders:
					return
				default:
				}
				if answer := r.Operator.Post(t, path, map[string]any{}); answer.Status != http.StatusOK {
					t.Errorf("%s during a reload answered %d: %s", path, answer.Status, answer.Body)
					return
				}
			}
		})
	}
	for i := range 3 {
		if i%2 == 0 {
			r.configure(t, "linear:\n  app_user_id: app-1\n  allowed_users: [user-1]\n  poll_interval: 10m\n  teams:\n    ENG: owner/alpha\n")
		} else {
			r.configure(t)
		}
		r.reload(t)
	}
	linear.asked(t, "Bearer lin_test_token")
	close(stopReaders)
	wg.Wait()
	if err := r.Stop(); err != nil {
		t.Fatalf("serve error: %v", err)
	}
}

func TestReloadConcurrentWithServeStartup(t *testing.T) {
	files := newFactoryFiles(t)
	settings, err := config.LoadConfig(filepath.Join(string(files), "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	fakegh.Install(t, planetest.Handle)
	server, err := controlplane.New(settings, planetest.OpenStores(t), planetest.Steps(runnerv1.Step{Name: "work", Run: "true"}), planetest.Version, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	for range 5 {
		ctx, stop := context.WithCancel(t.Context())
		reloaded, served := make(chan error, 1), make(chan error, 1)
		go func() {
			served <- server.Serve(ctx, controlplane.RoleAll, func(net.Addr) {
				go func() {
					_, err := server.Reload(ctx)
					reloaded <- err
				}()
			})
		}()
		err := <-reloaded
		stop()
		if err != nil {
			t.Fatalf("concurrent Reload during Serve startup: %v", err)
		}
		select {
		case err := <-served:
			if err != nil {
				t.Fatalf("Serve error: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("Serve did not stop after cancellation")
		}
	}
}

func TestReloadCancelledAndRerunQueuedJobUsesReloadedConfig(t *testing.T) {
	reload := func(t *testing.T, r *reloadable) {
		t.Helper()
		r.configure(t, reloadedServer, reloadedGitHub, "projects: {}\n")
		r.files.write(t, "pipelines/default.yaml", reloadedPipeline)
		r.files.write(t, "prompts/rules.md", "New rules v2.\n")
		r.reload(t)
	}

	t.Run("cancelled and run again", func(t *testing.T) {
		r := startReloadable(t, planetest.Options{})
		job := r.start(t, "rerun-http", "default")
		reload(t, r)
		if names := stepsOf(t, r.Plane, job.Id); !slices.Equal(names, []string{"work"}) {
			t.Fatalf("pre-cancel steps = %v, want [work]", names)
		}
		if _, err := cancel(t, r.Plane, job.Id); err != nil {
			t.Fatalf("cancel: %v", err)
		}
		if _, err := rerun(t, r.Plane, job.Id); err != nil {
			t.Fatalf("rerun: %v", err)
		}
		if names := stepsOf(t, r.Plane, job.Id); !slices.Equal(names, []string{"work-v2"}) {
			t.Fatalf("post-rerun steps = %v, want [work-v2]", names)
		}
		requireReloaded(t, r.NewRunner(t, "runner-1").Next(t), job.Id)
	})

	t.Run("claimed before the reload then replied to", func(t *testing.T) {
		r := startReloadable(t, planetest.Options{})
		runner := r.NewRunner(t, "runner-1")
		job := r.start(t, "race-reply", "default")
		runner.Complete(t, runner.Next(t).RunID, planetest.Succeeded("Done."))
		r.WaitForState(t, job.Id, tsunev1.JobState_JOB_STATE_DONE)
		reload(t, r)
		if _, err := reply(t, r.Plane, job.Id, "Try again."); err != nil {
			t.Fatal(err)
		}
		if names := stepsOf(t, r.Plane, job.Id); !slices.Equal(names, []string{"work-v2"}) {
			t.Fatalf("post-reply steps = %v, want [work-v2]", names)
		}
		requireReloaded(t, runner.Next(t), job.Id)
	})
}

func TestReloadGetJobWaitingForHonorsTheFactoryTheRunWasQueuedWith(t *testing.T) {
	r := startReloadable(t, planetest.Options{})
	r.files.write(t, "agents/coder.md", "---\nharness: claude\n---\nCode.\n")
	r.files.write(t, "agents/reviewer.md", "---\nharness: codex\n---\nReview.\n")
	r.files.write(t, "pipelines/default.yaml", "description: Default.\nsteps:\n  - name: code\n    agent: coder\n")
	r.files.write(t, "pipelines/review.yaml", "description: Review.\nsteps:\n  - name: review\n    agent: reviewer\n")
	r.files.write(t, "pipelines/legacy.yaml", "description: Legacy.\nsteps:\n  - name: legacy-review\n    agent: reviewer\n")
	r.reload(t)

	runner := r.NewRunner(t, "claude-runner")
	runner.Hello = runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness, "claude"}, Probed: true}
	if run := runner.Look(t); run != nil {
		t.Fatalf("run = %+v, want none", run)
	}
	waits := func(name, id string, want ...string) {
		t.Helper()
		if got := waitsFor(t, r.Plane, id).GetHarnesses(); !slices.Equal(got, want) {
			t.Fatalf("%s waiting_for = %v, want %v", name, got, want)
		}
	}
	review, legacy, onDefault := r.start(t, "wf-review", "review"), r.start(t, "wf-legacy", "legacy"), r.start(t, "wf-default", "default")

	r.files.write(t, "pipelines/default.yaml", "description: Default v2.\nsteps:\n  - name: code\n    agent: reviewer\n")
	r.files.write(t, "pipelines/review.yaml", "description: Review v2.\nsteps:\n  - name: review\n    agent: coder\n")
	r.files.remove(t, "pipelines/legacy.yaml")
	r.reload(t)
	waits("queued review", review.Id, "codex")
	waits("queued removed legacy", legacy.Id, "codex")
	waits("queued default", onDefault.Id)

	if given := runner.Next(t); given.JobID != onDefault.Id {
		t.Fatalf("given %s, want %s", given.JobID, onDefault.Id)
	}
	if run := runner.Look(t); run != nil {
		t.Fatalf("given %+v while only jobs queued for codex remain", run)
	}
	waits("new default", r.start(t, "wf-new-default", "default").Id, "codex")

	if _, err := cancel(t, r.Plane, review.Id); err != nil {
		t.Fatalf("cancel review: %v", err)
	}
	if _, err := rerun(t, r.Plane, review.Id); err != nil {
		t.Fatalf("rerun review: %v", err)
	}
	r.Queued(t, review.Id)
	waits("rerun review", review.Id)
	if given := runner.Next(t); given.JobID != review.Id {
		t.Fatalf("given %s, want %s", given.JobID, review.Id)
	}
}

func TestReloadDetectsRunsOnChanges(t *testing.T) {
	r := startReloadable(t, planetest.Options{})
	nightly := func(labels string) {
		r.files.write(t, "automations/nightly.md", "---\nschedule: \"0 9 * * *\"\ntimezone: UTC\nrepo: owner/alpha\npipeline: default\nruns_on:\n"+labels+"---\nRun nightly checks.\n")
	}
	nightly("  - linux\n")
	r.changes(t, "automation added: nightly")

	r.files.write(t, "pipelines/default.yaml", "description: Default v1.\nruns_on:\n  - macos\nsteps:\n  - name: work\n    run: echo old-step\n")
	nightly("  - gpu\n  - vpc\n")
	r.changes(t, "pipeline updated: default", "automation updated: nightly")
	if pipeline := r.pipeline(t, "default"); !slices.Equal(pipeline.RunsOn, []string{"macos"}) {
		t.Fatalf("pipeline = %v", pipeline)
	}
	if automations := automationsOf(t, r.Plane); len(automations) != 1 || !slices.Equal(automations[0].Spec.RunsOn, []string{"gpu", "vpc"}) {
		t.Fatalf("automations = %v", automations)
	}
	if reloaded := r.reload(t); len(reloaded.Changed) != 0 {
		t.Fatalf("no-op reload after runs_on update = %v", reloaded)
	}
}

func TestReloadDetectsAnotherBaseBranch(t *testing.T) {
	r := startReloadable(t, planetest.Options{})
	nightly := func(base string) {
		r.files.write(t, "automations/nightly.md", "---\nrepo: owner/alpha\npipeline: default\nbase_branch: "+base+"\n---\nRun nightly checks.\n")
	}
	nightly("develop")
	r.changes(t, "automation added: nightly")
	nightly("release")
	r.changes(t, "automation updated: nightly")
}

func TestReloadDetectsPipelineInputsAndAutomationVarsChanges(t *testing.T) {
	r := startReloadable(t, planetest.Options{})
	deploysTo := func(env string) {
		r.files.write(t, "pipelines/deploy.yaml", "description: Deploy.\ninputs:\n  env:\n    description: Target env\n    default: "+env+"\nsteps:\n  - name: deploy\n    run: echo deploy\n")
		r.files.write(t, "automations/deploy-nightly.md", "---\nschedule: \"0 9 * * *\"\ntimezone: UTC\nrepo: owner/alpha\npipeline: deploy\nvars:\n  env: "+env+"\n---\nDeploy nightly.\n")
	}
	deploysTo("staging")
	r.changes(t, "pipeline added: deploy", "automation added: deploy-nightly")
	if reloaded := r.reload(t); len(reloaded.Changed) != 0 {
		t.Fatalf("no-op reload = %v", reloaded)
	}
	deploysTo("prod")
	r.changes(t, "pipeline updated: deploy", "automation updated: deploy-nightly")

	r.files.write(t, "pipelines/default.yaml", "description: Broken default.\ninputs:\n  target:\n    description: Required\nsteps:\n  - name: work\n    run: echo ok\n")
	r.refuses(t, "required inputs (target)")
}

func TestReloadAppliesForges(t *testing.T) {
	r := startReloadable(t, planetest.Options{})
	forgejo := newForgejo(t)
	t.Setenv("FORGEJO_TOKEN", "forgejo-token")
	forges := func(handle string) string {
		return "forges:\n  - host: " + forgejoHost + "\n    kind: forgejo\n    handle: " + handle + "\n    repositories: [owner/app]\n    api_url: " + forgejo.APIURL() + "\n    token_env: FORGEJO_TOKEN\n"
	}
	r.configure(t, forges("tsune"))
	r.changes(t, "forges: added "+forgejoHost, "forges.repositories: added "+forgejoHost+"/owner/app")
	if repositories := repositoriesOf(t, r.Plane); !slices.Contains(repositories, forgejoHost+"/owner/app") || !slices.Contains(repositories, "owner/alpha") {
		t.Fatalf("repositories = %v", repositories)
	}
	issue := forgejo.AddIssue(forgejo.AddRepo("owner", "app"), &fakeforgejo.Issue{Title: "Fix the toasts"})
	if err := startOnIssue(t, r.Plane, forgejoHost+"/owner/app", int32(issue)); err != nil {
		t.Fatalf("no forge serves the new host: %v", err)
	}

	t.Setenv("FORGEJO_TOKEN", "second-token")
	r.configure(t, forges("tsune-two"))
	if reloaded := r.changes(t, "forges: changed "+forgejoHost+" (handle, token)"); strings.Contains(strings.Join(reloaded.Changed, " "), "second-token") {
		t.Fatalf("changed = %q", reloaded.Changed)
	}
}
