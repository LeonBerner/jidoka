package controlplane

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

func telemetryConfig(t *testing.T, endpoint string) (config.Config, string) {
	t.Helper()
	dir := t.TempDir()
	factoryDir := filepath.Join(dir, "factory")
	if err := os.MkdirAll(filepath.Join(factoryDir, "pipelines"), 0o755); err != nil {
		t.Fatal(err)
	}
	pipeline := "description: test pipeline\nsteps:\n  - name: work\n    run: \"true\"\n"
	if err := os.WriteFile(filepath.Join(factoryDir, "pipelines", "default.yaml"), []byte(pipeline), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.yaml")
	body := "server:\n  listen: 127.0.0.1:7331\n  factory: factory\ngithub:\n  handle: jidoka-bot\n"
	if endpoint != "" {
		body += "telemetry:\n  otlp_endpoint: " + endpoint + "\n"
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := config.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	return loaded, path
}

func newJob(t *testing.T, store *jobstore.Store, key string) jobstore.Job {
	t.Helper()
	job, _, err := store.CreateJob(t.Context(), jobstore.NewJob{ActsFor: jobs.ActsForOperator, Source: "api", Repo: "owner/repo", Title: "T", Body: "B", Agent: "default", CreatedBy: "ana", SourceKey: key})
	if err != nil {
		t.Fatal(err)
	}
	return job
}

func TestJobsAreTracedOnlyWhenAnEndpointIsConfigured(t *testing.T) {
	fakegh.Install(t, testConfig().GitHub.Handle)
	off, _ := telemetryConfig(t, "")
	stores := openTestStores(t)
	if _, err := New(off, stores, testFactory(), "v1.2.3", io.Discard); err != nil {
		t.Fatal(err)
	}
	if job := newJob(t, stores.Jobs, "api:off"); job.TraceID != "" {
		t.Errorf("with no endpoint, a new job has trace ID %q", job.TraceID)
	}

	on, _ := telemetryConfig(t, "http://127.0.0.1:4318")
	stores = openTestStores(t)
	if _, err := New(on, stores, testFactory(), "v1.2.3", io.Discard); err != nil {
		t.Fatal(err)
	}
	if job := newJob(t, stores.Jobs, "api:on"); len(job.TraceID) != 32 {
		t.Errorf("with an endpoint, a new job has trace ID %q", job.TraceID)
	}
}

func TestReloadTreatsTheOTLPEndpointAsRestartOnly(t *testing.T) {
	fakegh.Install(t, testConfig().GitHub.Handle)
	loaded, path := telemetryConfig(t, "")
	stores := openTestStores(t)
	server, err := New(loaded, stores, testFactory(), "v1.2.3", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(body, "telemetry:\n  otlp_endpoint: http://127.0.0.1:4318\n"...), 0o600); err != nil {
		t.Fatal(err)
	}

	result, err := server.Reload(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(result.RestartNeeded, ","), "telemetry.otlp_endpoint") {
		t.Errorf("RestartNeeded = %v, want telemetry.otlp_endpoint", result.RestartNeeded)
	}
	if server.state().config.Telemetry.OTLPEndpoint != "" {
		t.Error("a reload turned traces on")
	}
}

func TestSetupSaysWhetherJobsAreTraced(t *testing.T) {
	fakegh.Install(t, testConfig().GitHub.Handle)
	traces := func(server *Server) *jidokav1.SetupCheck {
		t.Helper()
		setup, err := server.setup(t.Context(), false)
		if err != nil {
			t.Fatal(err)
		}
		return check(setup, "OpenTelemetry")
	}
	off, _ := telemetryConfig(t, "")
	server, err := New(off, openTestStores(t), testFactory(), "v1.2.3", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if got := traces(server); got.Ok || got.Required || got.Warning || !strings.Contains(got.Fix, "telemetry.otlp_endpoint") || !strings.HasSuffix(got.Link, "/docs/monitoring/#turn-on-job-traces") {
		t.Errorf("with no endpoint, the check = %+v", got)
	}

	on, _ := telemetryConfig(t, "http://127.0.0.1:4318")
	server, err = New(on, openTestStores(t), testFactory(), "v1.2.3", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if got := traces(server); !got.Ok || got.Fix != "" {
		t.Errorf("with an endpoint, the check = %+v", got)
	}
}
