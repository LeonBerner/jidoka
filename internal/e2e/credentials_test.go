package e2e

import (
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/agentrunner"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

// An agent in a sandboxed run reaches its model API with a key that neither
// it nor anything it prints ever holds.
func TestAnAgentUsesAModelKeyItNeverHolds(t *testing.T) {
	const key = "model-key-71d0c2"
	keys := make(chan string, 8)
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		keys <- r.Header.Get("X-Api-Key")
		fmt.Fprintf(w, "hello, %s", r.Header.Get("X-Api-Key"))
	}))
	t.Cleanup(api.Close)
	roots := filepath.Join(t.TempDir(), "roots.pem")
	writeFile(t, roots, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: api.Certificate().Raw})), 0o600)
	t.Setenv("SSL_CERT_FILE", roots)
	t.Setenv("MODEL_KEY", key)
	shared, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if local, err := agentrunner.NewLocal(config.Runner{DataDirectory: t.TempDir(), TokenFile: roots, Slots: 1, Sandbox: config.Sandbox{Enabled: true}}, io.Discard); err != nil {
		t.Skipf("the sandbox cannot run here: %v", err)
	} else {
		local.Close()
	}

	s := startWith(t, options{
		claude: func(string) string {
			return fmt.Sprintf(`#!/bin/sh
cat > /dev/null
env > %[1]s/env
answer=$(curl -fsS -H "x-api-key: $MODEL_KEY" %[2]s/v1/messages) || exit 1
printf '{"type":"assistant","message":{"content":[{"type":"text","text":"key %%s, answer %%s"}]}}\n' "$MODEL_KEY" "$answer"
echo '{"type":"result","subtype":"success","num_turns":1,"duration_ms":1,"total_cost_usd":0,"usage":{"input_tokens":1,"output_tokens":1}}'
`, shared, api.URL)
		},
		factory: func(t *testing.T, directory string) {
			writeFile(t, filepath.Join(directory, "pipelines/ask.yaml"), "description: Ask.\nsteps:\n  - name: ask\n    run: jidoka agent implement\n", 0o600)
		},
		runner: fmt.Sprintf("credentials:\n  - name: MODEL_KEY\n    hosts: [%q]\nsandbox:\n  enabled: true\n  write: [%q]\n", strings.TrimPrefix(api.URL, "https://"), shared),
	})
	job, _, err := s.store.CreateJob(t.Context(), jobstore.NewJob{ActsFor: jobs.ActsForOperator, Source: "api", Repo: "owner/repo", Title: "Ask", Body: "THE REQUEST", Agent: "ask", CreatedBy: "alice", SourceKey: "api:1"})
	if err != nil {
		t.Fatal(err)
	}
	s.waitForState(t, job.ID, jobs.Done)

	if got := <-keys; got != key {
		t.Fatalf("the model API got %q, want the key", got)
	}
	environment, err := os.ReadFile(filepath.Join(shared, "env"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(environment), "MODEL_KEY=jidoka-placeholder-") {
		t.Fatalf("the agent holds no placeholder:\n%s", environment)
	}
	history, err := s.runs.ForJob(t.Context(), job.ID)
	if err != nil || len(history) != 1 {
		t.Fatalf("runs = %+v, err = %v", history, err)
	}
	page, err := s.runs.Events(t.Context(), history[0].ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	for _, encoded := range page.Events {
		var event runnerv1.RunEvent
		if err := json.Unmarshal(encoded, &event); err != nil {
			t.Fatal(err)
		}
		output, err := base64.StdEncoding.DecodeString(event.Data)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&log, "%s %s\n", event.Message, output)
	}
	if !strings.Contains(log.String(), "jidoka-placeholder-") {
		t.Fatalf("the log misses what the agent said:\n%s", log.String())
	}
	if strings.Contains(string(environment)+log.String()+s.log.String()+s.runnerLog.String(), key) {
		t.Fatal("the key shows in the agent's environment or a log")
	}
}
