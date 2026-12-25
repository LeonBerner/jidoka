package controlplane_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/controlplane"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/factory"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

func TestHealthzIsOpenAndReturnsVersion(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	if answer := p.Anyone().Get(t, "/healthz"); answer.Status != http.StatusOK || !strings.Contains(answer.Body, planetest.Version) {
		t.Fatalf("%d: %s", answer.Status, answer.Body)
	}
}

func TestNewRejectsMissingHandleAndUnknownDefaultPipeline(t *testing.T) {
	loaded := planetest.Steps(runnerv1.Step{Name: "work", Run: "true"})
	refusesToStart(t, controlplane.Stores{}, loaded, "handle", func(settings *config.Config) { settings.GitHub.Handle = "" })
	refusesToStart(t, controlplane.Stores{}, loaded, "default_pipeline", startsWith("ghost"))
}

func TestStaticUIIsOpenAndHasSecurityHeaders(t *testing.T) {
	answer := planetest.Start(t, planetest.Options{}).Anyone().Get(t, "/")
	if answer.Status != http.StatusOK || !strings.Contains(answer.Body, "<title>Jidoka") {
		t.Fatalf("status = %d: %s", answer.Status, answer.Body)
	}
	if !strings.Contains(answer.Header.Get("Content-Security-Policy"), "frame-ancestors 'none'") || answer.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("headers = %v", answer.Header)
	}
}

func TestAPIAnswersAreNeverStored(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	const list = "/api/jidoka.v1.JobService/ListJobs"
	for _, test := range []struct {
		name, path string
		by         *planetest.Client
	}{
		{"an answer", list, p.Operator},
		{"a refusal", list, p.Anyone()},
		{"the runner protocol", planetest.ExchangePath, p.Anyone()},
		{"MCP", "/mcp", p.Anyone()},
	} {
		t.Run(test.name, func(t *testing.T) {
			answer := test.by.Post(t, test.path, map[string]any{})
			if got := answer.Header.Get("Cache-Control"); got != "no-store" {
				t.Fatalf("Cache-Control = %q (status %d: %s)", got, answer.Status, answer.Body)
			}
		})
	}
	if answer := p.Anyone().Get(t, "/"); answer.Header.Get("Cache-Control") == "no-store" {
		t.Fatal("the web app's page is never stored")
	}
}

func TestListRepositoriesNamesTheConnectedRepositories(t *testing.T) {
	if repositories := repositoriesOf(t, planetest.Start(t, planetest.Options{})); !slices.Equal(repositories, []string{planetest.Repository}) {
		t.Fatalf("repositories = %v", repositories)
	}
}

func TestHeartbeatKeepsABusyRunnerInTheList(t *testing.T) {
	clock := planetest.NewClock(time.Now())
	p := planetest.Start(t, planetest.Options{Clock: clock})
	p.StartJob(t, planetest.NewJob("k"))
	runner := p.NewRunner(t, "runner-1")
	run := runner.Next(t)
	contact := func() *jidokav1.Runner {
		t.Helper()
		runners := theFleet(t, p).Runners
		if len(runners) != 1 {
			t.Fatalf("runners = %v", runners)
		}
		return runners[0]
	}
	before := contact().LastContact.AsTime()
	clock.Advance(10 * time.Second)
	if runner.Heartbeat(t, run.RunID) {
		t.Fatal("the heartbeat of a running run was answered with a cancel")
	}
	if status := contact(); !status.LastContact.AsTime().After(before) || len(status.Harnesses) != 1 {
		t.Fatalf("status = %v", status)
	}
}

func TestServeStopsOnCancellation(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	if answer := p.Anyone().Get(t, "/healthz"); answer.Status != http.StatusOK {
		t.Fatalf("status = %d", answer.Status)
	}
	if err := p.Stop(); err != nil {
		t.Fatal(err)
	}
	if response, err := http.Get(p.URL + "/healthz"); err == nil {
		response.Body.Close()
		t.Fatalf("the stopped server answered %d", response.StatusCode)
	}
}

func TestRunnersListNamesTheCurrentStepsAgents(t *testing.T) {
	loaded := planetest.Steps(runnerv1.Step{Name: "work", Run: "jidoka agent review"})
	loaded.Agents = map[string]contract.Agent{"review": {Name: "review", AgentOptions: contract.AgentOptions{Harness: "agy", Model: "gemini-4-neon-high"}}}
	p := planetest.Start(t, planetest.Options{Factory: loaded})
	p.StartJob(t, planetest.NewJob("k"))
	runner := p.NewRunner(t, "runner-1")
	runner.Hello = laptop("agy")
	sendEvents(t, runner, runner.Next(t).RunID, stepEvent(1, "work"))
	fleet := theFleet(t, p)
	if len(fleet.Runners) != 1 || len(fleet.Runners[0].Jobs) != 1 {
		t.Fatalf("runners = %v", fleet.Runners)
	}
	job := fleet.Runners[0].Jobs[0]
	if job.Step != "work" || job.Pipeline != "default" || len(job.Agents) != 1 || job.Agents[0].Name != "review" || job.Agents[0].Options.GetHarness() != "agy" || job.Agents[0].Options.GetModel() != "gemini-4-neon-high" {
		t.Fatalf("job = %v", job)
	}
}

func TestNewLogsFactoryWarningWhenOutdated(t *testing.T) {
	loaded := planetest.Steps(runnerv1.Step{Name: "work", Run: "true"})
	loaded.Updates = []factory.FileUpdate{
		{Path: "pipelines/default.yaml", Status: factory.FileOutdated},
		{Path: "scripts/publish.sh", Status: factory.FileEdited},
	}
	var log bytes.Buffer
	if _, err := controlplane.New(planetest.Config(), planetest.OpenStores(t), loaded, planetest.Version, &log); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"jidoka: warning:", "pipelines/default.yaml", "scripts/publish.sh (edited)", "jidoka factory upgrade"} {
		if !strings.Contains(log.String(), want) {
			t.Fatalf("log missing %q: %q", want, log.String())
		}
	}
}

func TestControlPlanePostsWebhookNotificationOnFailure(t *testing.T) {
	received := make(chan map[string]any, 1)
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		received <- body
	}))
	t.Cleanup(webhook.Close)
	p := planetest.Start(t, planetest.Options{Config: func(settings *config.Config) {
		settings.Server.PublicURL, settings.Auth.AllowTokenOnlyPublic = "https://jidoka.example.com", true
		settings.Notify.Webhook = webhook.URL
	}})
	job := p.StartJob(t, planetest.NewJob("k"))
	runner := p.NewRunner(t, "runner-1")
	runner.Complete(t, runner.Next(t).RunID, runnerv1.Completion{State: string(runs.Failed), Error: "private failure details"})
	select {
	case payload := <-received:
		wantURL := "https://jidoka.example.com/#/jobs/" + job.Id
		if payload["job_id"] != job.Id || payload["title"] != job.Title || payload["repo"] != planetest.Repository || payload["state"] != "failed" || payload["created_by"] != job.CreatedBy || payload["url"] != wantURL {
			t.Fatalf("payload = %+v, want job %v", payload, job)
		}
		text, _ := payload["text"].(string)
		if !strings.Contains(text, job.Id) || !strings.Contains(text, wantURL) || strings.Contains(text, "private failure details") {
			t.Fatalf("text = %q", text)
		}
	case <-time.After(soon):
		t.Fatal("webhook did not receive notification")
	}
}

func TestServeStopsWithAWebhookInFlightAndKeepsItInTheOutbox(t *testing.T) {
	started, release := make(chan struct{}, 1), make(chan struct{})
	webhook := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
	}))
	t.Cleanup(func() {
		close(release)
		webhook.Close()
	})
	p := planetest.Start(t, planetest.Options{Config: func(settings *config.Config) { settings.Notify.Webhook = webhook.URL }})
	job := p.StartJob(t, planetest.NewJob("hung-webhook"))
	runner := p.NewRunner(t, "runner-1")
	runner.Complete(t, runner.Next(t).RunID, runnerv1.Completion{State: string(runs.Failed), Error: "boom"})
	select {
	case <-started:
	case <-time.After(soon):
		t.Fatal("webhook request did not start")
	}

	stopped := make(chan error, 1)
	go func() { stopped <- p.Stop() }()
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatalf("Serve error = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve hung on the webhook instead of stopping its delivery")
	}

	rows, err := p.Stores.Jobs.Deliveries(context.WithoutCancel(t.Context()), job.Id)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(rows, func(row jobstore.Delivery) bool { return row.Kind == jobstore.DeliverWebhook && row.DeliveredAt == nil }) {
		t.Fatalf("rows = %+v, want the webhook still owed", rows)
	}
}
