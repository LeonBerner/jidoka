package e2e

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	"github.com/LeonBerner/jidoka/internal/fleet"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// The control plane runs as three processes on one PostgreSQL database: the
// API, which a runner and a person reach; the scheduler, which runs the job's
// workflow; and the fan-out, which a client watches the job on. The run the
// scheduler queues reaches the runner on the API process, and the end of the
// run the API process records reaches the client on the fan-out in under a
// second.
func TestTheControlPlaneRunsAsSeparateProcessesOnPostgres(t *testing.T) {
	t.Setenv(config.DatabaseURLEnv, freshPostgresDatabase(t, databasetest.RequirePostgres(t)))
	release := filepath.Join(t.TempDir(), "release")
	chosen := options{factory: func(t *testing.T, directory string) {
		step := fmt.Sprintf("until test -e %q; do sleep 0.1; done", release)
		writeFile(t, filepath.Join(directory, "pipelines", "held.yaml"), fmt.Sprintf("description: Test.\ntimeout: 1m\nsteps:\n  - name: held\n    run: '%s'\n", step), 0o600)
	}}
	found := prepare(t, chosen)
	db, err := database.Open(os.Getenv(config.DatabaseURLEnv))
	if err != nil {
		t.Fatal(err)
	}
	runStore := runstore.New(db)
	token, err := identity.New(db, fleet.New(db, runStore)).CreateToken(t.Context(), "runner-1", identity.RoleAll)
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv(config.MetricsTokenEnv, metricsToken)
	processes := map[string]*crashable{}
	scrapes := map[string]string{}
	for _, role := range []string{"scheduler", "api", "fanout"} {
		address := freeAddress(t)
		scrapes[role] = freeAddress(t)
		withMetrics := chosen
		withMetrics.config += "telemetry:\n  metrics_listen: " + scrapes[role] + "\n"
		configPath := filepath.Join(found.root, "config-"+role+".yaml")
		if err := os.Rename(found.writeConfig(t, withMetrics, address), configPath); err != nil {
			t.Fatal(err)
		}
		c := &crashable{configPath: configPath, role: role, system: &system{
			db: db, store: jobstore.New(db, runStore), runs: runStore, log: &lockedBuffer{}, address: address, token: token,
		}}
		c.start(t)
		processes[role] = c
	}
	api, fanout, scheduler := processes["api"], processes["fanout"], processes["scheduler"]
	ctx, cancel := context.WithCancel(context.Background())
	_, runnerLog, runnerDone := found.runRunner(t, ctx, api.address, token)
	t.Cleanup(func() {
		cancel()
		if err := <-runnerDone; err != nil {
			t.Error(err)
		}
		for role, c := range processes {
			c.stop()
			if t.Failed() {
				t.Logf("%s log:\n%s", role, c.log)
			}
		}
		_ = db.Close()
		if t.Failed() {
			t.Logf("runner log:\n%s", runnerLog)
		}
	})

	// Each process serves its own part: the fan-out does not create jobs, and
	// the scheduler serves no API.
	for _, c := range []*crashable{fanout, scheduler} {
		if _, err := c.jobClient().ListJobs(t.Context(), withToken(connect.NewRequest(&jidokav1.ListJobsRequest{}), token)); connect.CodeOf(err) != connect.CodeNotFound && connect.CodeOf(err) != connect.CodeUnimplemented {
			t.Fatalf("ListJobs on the %s = %v, want not found", c.role, err)
		}
	}

	created := api.createPromptJob(t, "roles-1", "held", "Wait for it")
	watch, stop := context.WithDeadline(t.Context(), waitDeadline(t))
	defer stop()
	stream, err := fanout.jobClient().WatchJob(watch, withToken(connect.NewRequest(&jidokav1.WatchJobRequest{JobId: created.Id}), token))
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if !stream.Receive() {
		t.Fatalf("the stream ended before its first message: %v", stream.Err())
	}
	api.waitForState(t, created.Id, jobs.Working)
	eventually(t, "the runner to start the held step", func() bool {
		history, err := runStore.ForJob(t.Context(), created.Id)
		return err == nil && len(history) == 1 && history[0].StartedAt != nil
	})
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for stream.Receive() {
		message := stream.Msg()
		if message.Event == nil || message.Event.Type != "run.ended" {
			continue
		}
		if lag := time.Since(message.Event.At.AsTime()); lag > time.Second {
			t.Fatalf("run.ended reached the fan-out's client %v after it was written, want under 1s", lag)
		}
		if !strings.Contains(scheduler.log.String(), "acquired leader lease") || strings.Contains(api.log.String()+fanout.log.String(), "acquired leader lease") {
			t.Fatal("a process other than the scheduler took the leader lease")
		}
		// Every role serves its metrics; only the leader reports the queue, and
		// only the process that committed the claim counts it.
		for role, address := range scrapes {
			body := scrapeMetrics(t, address)
			if leads := strings.Contains(body, "jidoka_runs_queued "); leads != (role == "scheduler") {
				t.Errorf("the %s reports the queue: %v\n%s", role, leads, body)
			}
			if claimed := strings.Contains(body, "jidoka_run_claim_seconds_count 1\n"); claimed != (role == "api") {
				t.Errorf("the %s counted the claim: %v\n%s", role, claimed, body)
			}
		}
		return
	}
	t.Fatalf("the stream ended before run.ended: %v", stream.Err())
}

const metricsToken = "e2e-metrics-token"

// scrapeMetrics reads a process's metrics listener as a scraper does, and
// checks that it refuses a scrape without the token.
func scrapeMetrics(t *testing.T, address string) string {
	t.Helper()
	get := func(token string) (int, string) {
		request, err := http.NewRequest(http.MethodGet, "http://"+address+"/metrics", nil)
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			request.Header.Set("Authorization", "Bearer "+token)
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, _ := io.ReadAll(response.Body)
		return response.StatusCode, string(body)
	}
	if status, _ := get(""); status != http.StatusUnauthorized {
		t.Errorf("a scrape of %s without the token got %d, want 401", address, status)
	}
	status, body := get(metricsToken)
	if status != http.StatusOK {
		t.Fatalf("a scrape of %s got %d: %s", address, status, body)
	}
	return body
}

// The processes keep the durable orchestrator's tables in the new database too,
// so no other test sees them.
func freshPostgresDatabase(t *testing.T, pgURL string) string {
	t.Helper()
	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		t.Fatal(err)
	}
	name := "jidoka_e2e_" + hex.EncodeToString(suffix)
	admin, err := pgx.Connect(t.Context(), pgURL)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(t.Context(), "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = admin.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
		_ = admin.Close(ctx)
	})
	parsed, err := url.Parse(pgURL)
	if err != nil {
		t.Fatal(err)
	}
	parsed.Path = "/" + name
	return parsed.String()
}

func freeAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().String()
}
