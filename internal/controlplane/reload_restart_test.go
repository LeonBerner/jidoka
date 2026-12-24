package controlplane_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/runs"
)

func (r *reloadable) needsARestart(t *testing.T, settings ...string) {
	t.Helper()
	for _, reload := range []string{"the first", "a second"} {
		if needed := r.reload(t).RestartNeeded; !slices.Equal(needed, settings) {
			t.Fatalf("%s reload says restart_needed = %v, want %v", reload, needed, settings)
		}
	}
}

func TestReloadTreatsPublicURLTrustedProxiesAndAuthAsRestartOnly(t *testing.T) {
	const server = "server:\n  listen: 127.0.0.1:0\n  factory: factory\n  default_pipeline: default\n"
	r := startReloadable(t, planetest.Options{}, server+"  public_url: http://127.0.0.1:7331\n")
	r.configure(t, server+"  public_url: https://jidoka.example.com\n  trusted_proxies: [127.0.0.1]\n", "auth:\n  disable_token_signin: true\n  github:\n    enabled: true\n")
	r.needsARestart(t, "server.public_url", "server.trusted_proxies", "auth")

	if status := planetest.Must(t, r.Anyone().Identity.GetAuthStatus, &jidokav1.GetAuthStatusRequest{}); !slices.Equal(status.Methods, []jidokav1.AuthMethod{jidokav1.AuthMethod_AUTH_METHOD_TOKEN}) {
		t.Fatalf("sign-in after the reload = %v, want tokens and no GitHub", status)
	}
	r.SignIn(t, r.Operator.Token)
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, r.URL+"/api/jidoka.v1.IdentityService/SignIn", strings.NewReader(`{"token":"wrong"}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Forwarded-For", "203.0.113.9")
	r.Log.Forget()
	if answer := r.Anyone().Do(t, request); answer.Status != http.StatusUnauthorized {
		t.Fatalf("a wrong token answered %d", answer.Status)
	}
	if strings.Contains(r.Log.String(), `"ip":"203.0.113.9"`) || !strings.Contains(r.Log.String(), `"ip":"127.0.0.1"`) {
		t.Fatalf("log = %s, want the address of the sender and not the one it forwards", r.Log)
	}
	job := r.start(t, "job", "default")
	if run := r.NewRunner(t, "runner-1").Next(t); run.JobURL != "http://127.0.0.1:7331/#/jobs/"+job.Id {
		t.Fatalf("the job's URL = %q, want the old public URL", run.JobURL)
	}
}

func TestReloadTreatsNotifyWebhookAsRestartOnly(t *testing.T) {
	received := make(chan string, 4)
	hook := func(name string) string {
		web := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) {
			_, _ = io.Copy(io.Discard, request.Body)
			received <- name
		}))
		t.Cleanup(web.Close)
		return "notify:\n  webhook: " + web.URL + "/" + name + "-secret\n"
	}
	r := startReloadable(t, planetest.Options{}, hook("old"))
	r.configure(t, hook("new"))
	r.needsARestart(t, "notify.webhook")

	r.start(t, "fails", "default")
	runner := r.NewRunner(t, "runner-1")
	runner.Complete(t, runner.Next(t).RunID, runnerv1.Completion{State: string(runs.Failed), Error: "exit 1"})
	select {
	case name := <-received:
		if name != "old" {
			t.Fatalf("the %s webhook was called, want the old one", name)
		}
	case <-time.After(soon):
		t.Fatal("no webhook was called")
	}
}

func TestReloadTreatsTheOTLPEndpointAsRestartOnly(t *testing.T) {
	r := startReloadable(t, planetest.Options{})
	r.configure(t, "telemetry:\n  otlp_endpoint: http://127.0.0.1:4318\n")
	r.needsARestart(t, "telemetry.otlp_endpoint")
	job := r.start(t, "job", "default")
	if stored, err := r.Stores.Jobs.Job(t.Context(), job.Id); err != nil || stored.TraceID != "" {
		t.Fatalf("a reload turned traces on: trace ID %q, err = %v", stored.TraceID, err)
	}
}
