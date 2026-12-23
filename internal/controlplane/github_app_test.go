package controlplane

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/forge"
)

func writeAppKey(t *testing.T) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "app.pem")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func appConfig(t *testing.T, timeout string) config.Config {
	t.Helper()
	directory := t.TempDir()
	body := "github:\n  handle: jidoka-bot\n  app:\n    id: 7\n    private_key_file: " + writeAppKey(t) + "\n"
	if timeout != "" {
		body += "server:\n  run_timeout: " + timeout + "\n"
	}
	path := filepath.Join(directory, "config.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := config.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	return loaded
}

func TestNewLoadsTheGitHubApp(t *testing.T) {
	server, err := New(appConfig(t, ""), Stores{Workflows: workflowsPath(t)}, testFactory(), "v", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	// A cancelled context stops the app before it calls GitHub, which still
	// shows that runs ask the app for their token.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	host, repo, err := server.state().forges.Resolve("owner/repo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := host.StepToken(ctx, repo, forge.ScopeJob); errors.Is(err, forge.ErrNoStepToken) {
		t.Fatal("runs get no token from the app")
	}
}

func TestNewRejectsAGitHubAppItCannotUse(t *testing.T) {
	loaded := appConfig(t, "")
	if err := os.WriteFile(loaded.GitHub.App.PrivateKeyFile, []byte("not a key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(loaded, Stores{Workflows: workflowsPath(t)}, testFactory(), "v", io.Discard); err == nil || !strings.Contains(err.Error(), "private key") {
		t.Fatalf("error = %v", err)
	}
}

func TestNewRejectsAStepThatCouldOutliveAnAppToken(t *testing.T) {
	pipeline := func(timeout time.Duration, steps ...time.Duration) *factory.Factory {
		loaded := factory.Pipeline{Name: "default", Timeout: timeout}
		for index, step := range steps {
			loaded.Steps = append(loaded.Steps, runnerv1.Step{Name: fmt.Sprintf("step%d", index+1), Run: "true", TimeoutMillis: step.Milliseconds()})
		}
		return &factory.Factory{Pipelines: map[string]factory.Pipeline{"default": loaded}}
	}
	for _, test := range []struct {
		name       string
		runTimeout string
		loaded     *factory.Factory
		want       string
	}{
		{"a step with no timeout gets the whole run_timeout", "2h", testFactory(), `pipeline "default" step "work" may run 2h0m0s (run_timeout)`},
		{"a step with no timeout gets the whole pipeline timeout", "", pipeline(90*time.Minute, 0), `pipeline "default" step "step1" may run 1h30m0s (the pipeline's timeout)`},
		{"a step timeout longer than a token", "", pipeline(3*time.Hour, 30*time.Minute, 2*time.Hour), `pipeline "default" step "step2" may run 2h0m0s (its own timeout)`},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := New(appConfig(t, test.runTimeout), Stores{Workflows: workflowsPath(t)}, test.loaded, "v", io.Discard)
			if err == nil || !strings.Contains(err.Error(), test.want) || !strings.Contains(err.Error(), "GitHub App tokens last 1h0m0s") {
				t.Fatalf("error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestNewAllowsALongRunWhoseEveryStepFitsInAToken(t *testing.T) {
	long := &factory.Factory{Pipelines: map[string]factory.Pipeline{"default": {Name: "default", Timeout: 3 * time.Hour, Steps: []runnerv1.Step{
		{Name: "work", Run: "true", TimeoutMillis: time.Hour.Milliseconds()},
		{Name: "review", Run: "true", TimeoutMillis: 45 * time.Minute.Milliseconds()},
	}}}}
	if _, err := New(appConfig(t, "4h"), Stores{Workflows: workflowsPath(t)}, long, "v", io.Discard); err != nil {
		t.Fatal(err)
	}
	short := &factory.Factory{Pipelines: map[string]factory.Pipeline{"default": {Name: "default", Timeout: 50 * time.Minute, Steps: []runnerv1.Step{{Name: "work", Run: "true", TimeoutMillis: (2 * time.Hour).Milliseconds()}}}}}
	if _, err := New(appConfig(t, ""), Stores{Workflows: workflowsPath(t)}, short, "v", io.Discard); err != nil {
		t.Fatal(err)
	}
}

func TestReloadRunsTheKeyCommandAgainAndKeepsTheOldKeyWhenItFails(t *testing.T) {
	rf := newReloadFixture(t)
	keyPath := filepath.Join(rf.dir, "app.pem")
	useKey := func() {
		t.Helper()
		if err := os.Rename(writeAppKey(t), keyPath); err != nil {
			t.Fatal(err)
		}
	}
	reload := func(want ...string) {
		t.Helper()
		status, res, errMsg := rf.postReload(t, rf.token)
		if status != http.StatusOK || !slices.Equal(res.Changed, want) {
			t.Fatalf("reload = %d %+v err=%q, want %q", status, res, errMsg, want)
		}
	}
	useKey()
	original, err := os.ReadFile(rf.configPath)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, rf.configPath, strings.Replace(string(original), "github:\n", "github:\n  app:\n    id: 7\n    private_key_command: [sh, -c, \"echo run >> runs && cat app.pem\"]\n", 1))

	reload("github.app: enabled")
	reload()
	useKey()
	reload("github.app: updated")

	before := rf.server.state()
	if err := os.Remove(keyPath); err != nil {
		t.Fatal(err)
	}
	if status, _, errMsg := rf.postReload(t, rf.token); status != http.StatusBadRequest || !strings.Contains(errMsg, "private key from the command sh") {
		t.Fatalf("status = %d, err = %q", status, errMsg)
	}
	if after := rf.server.state(); after.app != before.app || after.appKeyHash != before.appKeyHash {
		t.Fatal("a failed key command replaced the app")
	}
	if runs, err := os.ReadFile(filepath.Join(rf.dir, "runs")); err != nil || strings.Count(string(runs), "run") != 4 {
		t.Fatalf("four reloads ran the command: %q, err = %v", runs, err)
	}
}
