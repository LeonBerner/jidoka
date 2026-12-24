package controlplane_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/controlplane"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
)

func withMetrics(token string) func(*config.Config) {
	return func(settings *config.Config) {
		settings.Telemetry.MetricsListen, settings.Telemetry.MetricsToken = "127.0.0.1:0", token
	}
}

func measured() planetest.Options {
	return planetest.Options{Config: withMetrics(""), Intervals: controlplane.Intervals{Gauges: 10 * time.Millisecond}}
}

func scraped(t *testing.T, p *planetest.Plane) string {
	t.Helper()
	answer := p.Metrics("").Get(t, "/metrics")
	if answer.Status != http.StatusOK {
		t.Fatalf("scrape: %d", answer.Status)
	}
	return answer.Body
}

func scrapes(t *testing.T, p *planetest.Plane, want ...string) {
	t.Helper()
	for deadline := time.Now().Add(soon); ; time.Sleep(10 * time.Millisecond) {
		body, missing := scraped(t, p), ""
		for _, line := range want {
			if !strings.Contains(body, line) {
				missing = line
			}
		}
		if missing == "" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no %q in:\n%s", missing, body)
		}
	}
}

func TestNoMetricsListenerOpensUnlessAnAddressIsSet(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	if p.MetricsURL != "" {
		t.Fatalf("a metrics listener opened on %s", p.MetricsURL)
	}
	if names := p.Server.MetricNames(); len(names) != 0 {
		t.Fatalf("metrics are off, but the process keeps %v", names)
	}
	if answer := p.Anyone().Get(t, "/metrics"); answer.Status == http.StatusOK || strings.Contains(answer.Body, "jidoka_") {
		t.Errorf("/metrics on the main listener answered %d: %s", answer.Status, answer.Body)
	}
}

func TestTheMetricsListenerServesMetricsAndTheMainOneNever(t *testing.T) {
	p := planetest.Start(t, planetest.Options{Config: withMetrics("s3cret")})
	for name, token := range map[string]string{"without the token": "", "with the wrong token": "wrong"} {
		if answer := p.Metrics(token).Get(t, "/metrics"); answer.Status != http.StatusUnauthorized {
			t.Errorf("a scrape %s got %d, want 401", name, answer.Status)
		}
	}
	if answer := p.Metrics("s3cret").Get(t, "/metrics"); answer.Status != http.StatusOK || !strings.Contains(answer.Body, "jidoka_run_claim_seconds_count 0") {
		t.Errorf("a scrape with the token got %d: %s", answer.Status, answer.Body)
	}
	if answer := p.Metrics("s3cret").Get(t, "/healthz"); answer.Status != http.StatusNotFound {
		t.Errorf("/healthz on the metrics listener got %d, want 404", answer.Status)
	}
	if answer := p.WithToken("s3cret").Get(t, "/metrics"); answer.Status == http.StatusOK || strings.Contains(answer.Body, "jidoka_") {
		t.Errorf("/metrics on the main listener answered %d: %s", answer.Status, answer.Body)
	}
	if strings.Contains(p.Log.String(), config.MetricsTokenEnv) {
		t.Errorf("warned about a missing token that is set:\n%s", p.Log)
	}
}

func TestStartWarnsWhenMetricsNeedNoToken(t *testing.T) {
	p := planetest.Start(t, measured())
	if want := "warning: metrics on " + strings.TrimPrefix(p.MetricsURL, "http://") + " need no token: set " + config.MetricsTokenEnv; !strings.Contains(p.Log.String(), want) {
		t.Errorf("log = %q, want %q", p.Log, want)
	}
	scraped(t, p)
}

func TestTheLeaderReportsTheQueueAndTheFleet(t *testing.T) {
	p := planetest.Start(t, measured())
	p.StartJob(t, planetest.NewJob("running"))
	p.NewRunner(t, "runner-1").Next(t)
	p.Queued(t, p.StartJob(t, planetest.NewJob("waiting")).Id)
	scrapes(t, p,
		"jidoka_run_claim_seconds_count 1\n",
		"jidoka_runs_queued 1\n",
		"jidoka_runs_running 1\n",
		`jidoka_runners_online{isolation="none"} 1`+"\n",
		`jidoka_runners_online{isolation="gvisor"} 0`+"\n",
		"jidoka_runner_slots 1\n",
		"jidoka_runner_slots_used 1\n",
		"jidoka_oldest_queued_run_age_seconds ",
	)
}

func TestOnlyTheLeaseHolderReportsTheQueue(t *testing.T) {
	options := measured()
	options.Intervals.Lease = 20 * time.Millisecond
	first := planetest.Start(t, options)
	scrapes(t, first, "jidoka_runs_queued 0\n", "jidoka_leader 1\n")

	second := first.Standby(t, options)
	time.Sleep(200 * time.Millisecond)
	if body := scraped(t, second); strings.Contains(body, "jidoka_runs_queued 0\n") || !strings.Contains(body, "jidoka_leader 0\n") {
		t.Fatalf("the second reports the queue while the first holds the lease:\n%s", body)
	}

	if err := first.Stop(); err != nil {
		t.Fatal(err)
	}
	scrapes(t, second, "jidoka_runs_queued 0\n", "jidoka_leader 1\n")
}

func TestJobsAreTracedOnlyWhenAnEndpointIsConfigured(t *testing.T) {
	traced := make(chan struct{}, 16)
	collector := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/traces" {
			traced <- struct{}{}
		}
	}))
	t.Cleanup(collector.Close)
	for _, test := range []struct {
		name, endpoint string
		digits         int
	}{{"with no endpoint", "", 0}, {"with an endpoint", collector.URL, 32}} {
		t.Run(test.name, func(t *testing.T) {
			p := planetest.Start(t, planetest.Options{Config: func(settings *config.Config) { settings.Telemetry.OTLPEndpoint = test.endpoint }})
			job := p.StartJob(t, planetest.NewJob("traced"))
			stored, err := p.Stores.Jobs.Job(t.Context(), job.Id)
			if err != nil || len(stored.TraceID) != test.digits {
				t.Fatalf("a new job has trace ID %q, err = %v, want %d digits", stored.TraceID, err, test.digits)
			}
			runner := p.NewRunner(t, "runner-1")
			runner.Complete(t, runner.Next(t).RunID, planetest.Succeeded("Done."))
			p.WaitForState(t, job.Id, jidokav1.JobState_JOB_STATE_DONE)
			if test.endpoint == "" {
				return
			}
			select {
			case <-traced:
			case <-time.After(soon):
				t.Fatal("the collector received no trace")
			}
		})
	}
}
