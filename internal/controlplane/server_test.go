package controlplane

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/fleet"
	"github.com/LeonBerner/jidoka/internal/harness"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
	"github.com/LeonBerner/jidoka/internal/sources"
)

type fixture struct {
	server   *Server
	store    *jobstore.Store
	runs     *runstore.Store
	identity *identity.Store
	fleet    *fleet.Store
	http     *httptest.Server
	token    string
	github   *fakegh.GitHub
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	return newFixtureOn(t, openTestStores(t))
}

// newFixtureOn is newFixture with the control plane on stores.
func newFixtureOn(t *testing.T, stores Stores) *fixture {
	github := fakegh.Install(t, testConfig().GitHub.Handle)
	t.Helper()
	store := stores.Jobs
	server, err := New(testConfig(), stores, testFactory(), "v1.2.3", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	token, err := stores.Identity.CreateToken(t.Context(), "runner-1", identity.RoleAll)
	if err != nil {
		t.Fatal(err)
	}
	// It speaks HTTP/2 in the clear as Serve does, so a runner can open a stream.
	web := httptest.NewUnstartedServer(server.Handler())
	web.Config.Protocols = serverProtocols()
	web.Start()
	t.Cleanup(web.Close)
	return &fixture{server: server, store: store, runs: stores.Runs, identity: stores.Identity, fleet: stores.Fleet, http: web, token: token, github: github}
}

func testConfig() config.Config {
	var loaded config.Config
	loaded.Server.Listen = "127.0.0.1:0"
	loaded.Server.DefaultPipeline = "default"
	loaded.GitHub.Handle = "jidoka-bot"
	// The fixture lets jobs merge, which many tests look at.
	autoMerge := true
	loaded.GitHub.AutoMerge = &autoMerge
	return loaded
}

func testFactory() *factory.Factory {
	return &factory.Factory{Pipelines: map[string]factory.Pipeline{"default": {Name: "default", Steps: []runnerv1.Step{{Name: "work", Run: "true"}}}}}
}

// curl makes one call to h as curl would: to an absolute url, with the body as
// JSON, or as it is when it is []byte, a bearer token when token is set, and
// each cookie that is not nil.
func curl(t *testing.T, h http.Handler, method, url, token string, body any, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	switch body := body.(type) {
	case nil:
	case []byte:
		reader = bytes.NewReader(body)
	default:
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(encoded)
	}
	request := httptest.NewRequest(method, url, reader)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	for _, cookie := range cookies {
		if cookie != nil {
			request.AddCookie(cookie)
		}
	}
	response := httptest.NewRecorder()
	h.ServeHTTP(response, request)
	return response
}

// call sends one call to the fixture's control plane.
func (f *fixture) call(t *testing.T, method, path, token string, body any, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	response := curl(t, f.http.Config.Handler, method, f.http.URL+path, token, body, cookies...)
	// Serve's delivery loop wakes when a request commits. These tests do not run it, so
	// run its pass here, after the answer is read.
	if err := f.server.engine.Deliver(t.Context()); err != nil {
		t.Fatal(err)
	}
	return response
}

// advance takes one step of each job's workflow, as the leader does.
func advance(t *testing.T, e *engine.Engine, jobIDs ...string) {
	t.Helper()
	for _, id := range jobIDs {
		if _, err := e.Advance(t.Context(), id); err != nil {
			t.Fatal(err)
		}
	}
}

func (f *fixture) queueRun(t *testing.T) runnerv1.RunRequest {
	t.Helper()
	job, _, err := f.store.CreateJob(t.Context(), jobstore.NewJob{Source: "api", Repo: "owner/repo", Title: "T", Body: "Do it", Agent: "default", CreatedBy: "alice", SourceKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	advance(t, f.server.engine, job.ID)
	return f.mustNextRun(t, f.token, stepsHello)
}

func TestHealthzIsOpenAndReturnsVersion(t *testing.T) {
	f := newFixture(t)
	response := f.call(t, http.MethodGet, "/healthz", "", nil)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "v1.2.3") {
		t.Fatalf("%d: %s", response.Code, response.Body)
	}
}

func TestNewRejectsMissingHandleAndUnknownDefaultPipeline(t *testing.T) {
	loaded := testConfig()
	loaded.GitHub.Handle = ""
	if _, err := New(loaded, Stores{}, testFactory(), "v", io.Discard); err == nil || !strings.Contains(err.Error(), "handle") {
		t.Fatalf("error = %v", err)
	}
	loaded = testConfig()
	loaded.Server.DefaultPipeline = "ghost"
	if _, err := New(loaded, Stores{}, testFactory(), "v", io.Discard); err == nil || !strings.Contains(err.Error(), "default_pipeline") {
		t.Fatalf("error = %v", err)
	}
}

func TestStaticUIIsOpenAndHasSecurityHeaders(t *testing.T) {
	f := newFixture(t)
	response := f.call(t, http.MethodGet, "/", "", nil)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `<div id="root">`) {
		t.Fatalf("status = %d: %s", response.Code, response.Body)
	}
	if !strings.Contains(response.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") || response.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("headers = %v", response.Header())
	}
}

// No browser or proxy keeps an answer of the API, whoever asked and however it
// went. The web app's own files may be cached.
func TestAPIAnswersAreNeverStored(t *testing.T) {
	f := newFixture(t)
	f.connect(t)
	operator := f.newToken(t, "alice", identity.RoleOperator)
	for _, test := range []struct{ name, path, token string }{
		{"an answer", jobProcedure("ListJobs"), operator},
		{"a refusal", jobProcedure("ListJobs"), ""},
		{"the runner protocol", "/api" + runnerv1.ExchangeProcedure, ""},
		{"MCP", "/mcp", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := f.call(t, http.MethodPost, test.path, test.token, map[string]any{})
			if got := response.Header().Get("Cache-Control"); got != "no-store" {
				t.Fatalf("Cache-Control = %q (status %d: %s)", got, response.Code, response.Body)
			}
		})
	}
	if response := f.call(t, http.MethodGet, "/", "", nil); response.Header().Get("Cache-Control") == "no-store" {
		t.Fatal("the web app's page is never stored")
	}
}

func TestListRepositoriesNamesTheConnectedRepositories(t *testing.T) {
	f := newFixture(t)
	f.connect(t)
	if repositories, err := f.repositories(f.token); err != nil || !slices.Equal(repositories, []string{"owner/repo"}) {
		t.Fatalf("repositories = %v, err = %v", repositories, err)
	}
	// It tells the web app whether it is signed in.
	if _, err := f.repositories(""); codeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("without a token: %v", err)
	}
}

func TestHeartbeatKeepsABusyRunnerInTheList(t *testing.T) {
	f := newFixture(t)
	run := f.queueRun(t)
	contact := func() fleet.Runner {
		runners, err := f.fleet.Runners(t.Context())
		if err != nil || len(runners) != 1 {
			t.Fatalf("runners = %+v, err = %v", runners, err)
		}
		return runners[0]
	}
	before := contact().LastContact
	time.Sleep(2 * time.Millisecond)
	if f.heartbeat(t, f.token, run.RunID) {
		t.Fatal("the heartbeat of a running run was answered with a cancel")
	}
	status := contact()
	if !status.LastContact.After(before) || len(status.Harnesses) != 1 {
		t.Fatalf("status = %+v", status)
	}
}

func TestServeStopsOnCancellation(t *testing.T) {
	fakegh.Install(t, testConfig().GitHub.Handle)
	stores := openTestStores(t)
	server, err := New(testConfig(), stores, testFactory(), "v", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	listening := make(chan net.Addr, 1)
	done := make(chan error, 1)
	go func() { done <- server.Serve(ctx, RoleAll, func(address net.Addr) { listening <- address }) }()
	address := <-listening
	response, err := http.Get("http://" + address.String() + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("server did not stop")
	}
}

// The runners list names the agents a running job's current step runs, with
// their harness and model, so the board and Runners page can show them.
func TestRunnersListNamesTheCurrentStepsAgents(t *testing.T) {
	f := newFixture(t)
	f.server.factory = &factory.Factory{
		Pipelines: map[string]factory.Pipeline{"default": {Name: "default", Steps: []runnerv1.Step{{Name: "work", Run: "jidoka agent review"}}}},
		Agents:    map[string]harness.Agent{"review": {Name: "review", Harness: "agy", Model: "gemini-4-neon-high"}},
	}
	run := f.queueRun(t)
	event := json.RawMessage(`{"sequence":1,"time":"2026-01-02T03:04:05Z","type":"step.started","message":"name=work"}`)
	if ack := f.sendEvents(t, f.token, run.RunID, event); ack.Error != "" {
		t.Fatalf("events: %s", ack.Error)
	}
	fleet := f.listRunners(t, f.token)
	if len(fleet.Runners) != 1 || len(fleet.Runners[0].Jobs) != 1 {
		t.Fatalf("runners = %v", fleet.Runners)
	}
	job := fleet.Runners[0].Jobs[0]
	if job.Step != "work" || job.Pipeline != "default" || len(job.Agents) != 1 || job.Agents[0].Name != "review" || job.Agents[0].Harness != "agy" || job.Agents[0].Model != "gemini-4-neon-high" {
		t.Fatalf("job = %v", job)
	}
}

func TestLinearNeedsCredentialsToStart(t *testing.T) {
	jidokaConfig := testConfig()
	jidokaConfig.GitHub.Repositories = []string{"owner/repo"}
	jidokaConfig.Linear = config.Linear{AppUserID: "app-user", AllowedUsers: []string{"octo"}, Teams: map[string]string{"ENG": "owner/repo"}}
	intake := linearIntake(t, jidokaConfig.GitHub.Repositories...)
	if _, err := linearPoller(t.Context(), jidokaConfig, testFactory(), intake, intake.Store, io.Discard); err == nil || !strings.Contains(err.Error(), config.LinearClientIDEnv) {
		t.Fatalf("no credentials: error = %v", err)
	}
	jidokaConfig.Linear.ClientID = "client-id"
	if _, err := linearPoller(t.Context(), jidokaConfig, testFactory(), intake, intake.Store, io.Discard); err == nil || !strings.Contains(err.Error(), "set both") {
		t.Fatalf("no secret: error = %v", err)
	}
}

func TestLinearSignsInWithTheCredentialsItWasGiven(t *testing.T) {
	jidokaConfig := testConfig()
	jidokaConfig.GitHub.Repositories = []string{"owner/repo"}
	jidokaConfig.Linear = config.Linear{AppUserID: "app-user", AllowedUsers: []string{"octo"}, Teams: map[string]string{"ENG": "owner/repo"}, Token: "lin_api_key"}
	intake := linearIntake(t, jidokaConfig.GitHub.Repositories...)
	poller, err := linearPoller(t.Context(), jidokaConfig, testFactory(), intake, intake.Store, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if tracker := poller.Tracker.(*sources.Linear); tracker.Token != "lin_api_key" || tracker.Credentials != nil {
		t.Fatalf("a fixed token: tracker = %+v", tracker)
	}
	jidokaConfig.Linear.Token = ""
	jidokaConfig.Linear.ClientID, jidokaConfig.Linear.ClientSecret = "client-id", "client-secret"
	poller, err = linearPoller(t.Context(), jidokaConfig, testFactory(), intake, intake.Store, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	tracker := poller.Tracker.(*sources.Linear)
	if tracker.Credentials == nil || tracker.Credentials.ClientID != "client-id" || tracker.Credentials.ClientSecret != "client-secret" {
		t.Fatalf("client credentials: tracker = %+v", tracker)
	}
}

func TestNewLogsFactoryWarningWhenOutdated(t *testing.T) {
	stores := openTestStores(t)

	loaded := testFactory()
	loaded.Updates = []factory.FileUpdate{
		{Path: "pipelines/default.yaml", Status: factory.FileOutdated},
		{Path: "scripts/publish.sh", Status: factory.FileEdited},
	}
	var log bytes.Buffer
	if _, err := New(testConfig(), stores, loaded, "v1.2.3", &log); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"jidoka: warning:", "pipelines/default.yaml", "scripts/publish.sh (edited)", "jidoka factory upgrade"} {
		if !strings.Contains(log.String(), want) {
			t.Fatalf("log missing %q: %q", want, log.String())
		}
	}
}

func TestControlPlanePostsWebhookNotificationOnFailure(t *testing.T) {
	fakegh.Install(t, testConfig().GitHub.Handle)
	received := make(chan map[string]any, 1)
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		received <- body
		w.WriteHeader(http.StatusOK)
	}))
	defer webhook.Close()

	stores := openTestStores(t)
	store := stores.Jobs

	loaded := testConfig()
	loaded.Server.PublicURL = "https://jidoka.example.com"
	loaded.Auth.AllowTokenOnlyPublic = true
	loaded.Notify.Webhook = webhook.URL
	server, err := New(loaded, stores, testFactory(), "v1.2.3", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	token, err := stores.Identity.CreateToken(t.Context(), "runner-1", identity.RoleRunner)
	if err != nil {
		t.Fatal(err)
	}
	web := httptest.NewServer(server.Handler())
	defer web.Close()
	f := &fixture{server: server, store: store, identity: stores.Identity, fleet: stores.Fleet, http: web, token: token}

	run := f.queueRun(t)
	f.mustComplete(t, f.token, run.RunID, runnerv1.Completion{
		State: string(runs.Failed),
		Error: "private failure details",
	})

	select {
	case payload := <-received:
		wantURL := "https://jidoka.example.com/#/jobs/" + run.JobID
		if payload["job_id"] != run.JobID || payload["title"] != "T" || payload["repo"] != "owner/repo" || payload["state"] != string(jobs.Failed) || payload["created_by"] != "alice" || payload["url"] != wantURL {
			t.Fatalf("payload = %+v", payload)
		}
		text, _ := payload["text"].(string)
		if !strings.Contains(text, run.JobID) || !strings.Contains(text, wantURL) || strings.Contains(text, "private failure details") {
			t.Fatalf("text = %q", text)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("webhook did not receive notification")
	}
}

func TestServeStopsWithAWebhookInFlightAndKeepsItInTheOutbox(t *testing.T) {
	fakegh.Install(t, testConfig().GitHub.Handle)
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(func() {
		close(release)
		webhook.Close()
	})

	stores := openTestStores(t)
	store := stores.Jobs
	loaded := testConfig()
	loaded.Notify.Webhook = webhook.URL
	server, err := New(loaded, stores, testFactory(), "v1.2.3", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	token, err := stores.Identity.CreateToken(t.Context(), "runner-1", identity.RoleRunner)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	listening := make(chan net.Addr, 1)
	serveDone := make(chan error, 1)
	go func() { serveDone <- server.Serve(ctx, RoleAll, func(addr net.Addr) { listening <- addr }) }()
	addr := <-listening

	job, _, err := store.CreateJob(t.Context(), jobstore.NewJob{
		Source: "api", Repo: "owner/repo", Title: "Hung webhook test", Body: "Body", Agent: "default", CreatedBy: "alice", SourceKey: "hung-webhook",
	})
	if err != nil {
		t.Fatal(err)
	}
	advance(t, server.engine, job.ID)
	base := "http://" + addr.String()
	taken, err := exchangeAt(t.Context(), base, token, runnerv1.ExchangeRequest{Hello: stepsHello, Messages: []runnerv1.RunnerMessage{{Ready: &runnerv1.Ready{}}}})
	if err != nil || len(taken.Messages) != 1 || taken.Messages[0].Run == nil {
		t.Fatalf("exchange = %+v, err = %v", taken, err)
	}
	completion := runnerv1.Completion{RunID: taken.Messages[0].Run.RunID, State: string(runs.Failed), Error: "boom"}
	completed, err := exchangeAt(t.Context(), base, token, runnerv1.ExchangeRequest{Hello: stepsHello, Messages: []runnerv1.RunnerMessage{{Completion: &completion}}})
	if err != nil || len(completed.Messages) != 1 || completed.Messages[0].Ack == nil || completed.Messages[0].Ack.Error != "" {
		t.Fatalf("exchange = %+v, err = %v", completed, err)
	}

	// The commit woke the delivery loop, which is now waiting on the hung webhook.
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("webhook request did not start")
	}

	cancel()
	select {
	case err := <-serveDone:
		if err != nil {
			t.Fatalf("Serve error = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve hung on the webhook instead of stopping its delivery")
	}

	// The message is not lost: its row is still owed, and the next worker sends it.
	rows, err := store.Deliveries(t.Context(), job.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.Kind == jobstore.DeliverWebhook {
			if row.DeliveredAt != nil {
				t.Fatalf("row = %+v, want it still owed", row)
			}
			return
		}
	}
	t.Fatalf("no webhook row in %+v", rows)
}
