package cli

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/database"
	"github.com/LeonBerner/tsune/internal/fakegh"
	"github.com/LeonBerner/tsune/internal/identity"
)

type listenNotifier struct {
	mu      sync.Mutex
	body    bytes.Buffer
	once    sync.Once
	ready   chan string
	pattern *regexp.Regexp
}

func newListenNotifier() *listenNotifier {
	return &listenNotifier{
		ready:   make(chan string, 1),
		pattern: regexp.MustCompile(`control plane listening on (\S+)`),
	}
}

func (n *listenNotifier) Write(p []byte) (int, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.body.Write(p)
	if match := n.pattern.FindStringSubmatch(n.body.String()); len(match) == 2 {
		n.once.Do(func() { n.ready <- match[1] })
	}
	return len(p), nil
}

func TestReloadCLIGoodBadAndRestartRequired(t *testing.T) {
	fakegh.Install(t, "tsune-bot")
	directory := inTempDirectory(t)

	writeConfigFile(t, directory, "factory/agents/implement.md", "---\nharness: claude\n---\nImplement v1.\n")
	writeConfigFile(t, directory, "factory/pipelines/default.yaml", "description: Default.\nsteps:\n  - name: work\n    agent: implement\n")
	writeConfigFile(t, directory, "config.yaml", `server:
  listen: 127.0.0.1:0
  database: .tsune/jobs.db
  factory: factory
  default_pipeline: default

github:
  handle: tsune-bot
  repositories:
    - owner/one
`)

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	notifier := newListenNotifier()
	startDone := make(chan int, 1)
	go func() {
		startDone <- Execute(ctx, []string{"start"}, strings.NewReader(""), &bytes.Buffer{}, notifier, "test")
	}()

	var boundURL string
	select {
	case boundURL = <-notifier.ready:
	case code := <-startDone:
		t.Fatalf("start exited early with code %d: %s", code, notifier.body.String())
	case <-time.After(15 * time.Second):
		t.Fatalf("timed out waiting for control plane to listen: %s", notifier.body.String())
	}

	writeConfigFile(t, directory, "config.yaml", `server:
  listen: 127.0.0.1:0
  database: .tsune/jobs.db
  factory: factory
  default_pipeline: default

github:
  handle: tsune-bot
  repositories:
    - owner/one
    - owner/two
`)
	writeConfigFile(t, directory, "factory/agents/implement.md", "---\nharness: codex\n---\nImplement v2.\n")
	writeConfigFile(t, directory, "factory/pipelines/quick.yaml", "description: Quick.\nsteps:\n  - name: work\n    run: \"true\"\n")

	var stdout, stderr bytes.Buffer
	if code := Execute(ctx, []string{"reload"}, strings.NewReader(""), &stdout, &stderr, "test"); code != 0 {
		t.Fatalf("good reload failed: code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	for _, want := range []string{
		"Reloaded:",
		"github.repositories: added owner/two",
		"agent updated: implement",
		"pipeline added: quick",
	} {
		if !strings.Contains(stdout.String(), want) {
			t.Fatalf("reload stdout missing %q:\n%s", want, stdout.String())
		}
	}

	stdout.Reset()
	stderr.Reset()
	if code := Execute(ctx, []string{"token", "list"}, strings.NewReader(""), &stdout, &stderr, "test"); code != 0 {
		t.Fatalf("token list failed: code=%d stderr=%q", code, stderr.String())
	}
	if strings.Contains(stdout.String(), "reload-") {
		t.Fatalf("ephemeral reload token leaked into token list:\n%s", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := Execute(ctx, []string{"reload"}, strings.NewReader(""), &stdout, &stderr, "test"); code != 0 || !strings.HasPrefix(stdout.String(), "No changes.\n") {
		t.Fatalf("no-op reload: code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}

	writeConfigFile(t, directory, "factory/pipelines/quick.yaml", "description: Broken.\nsteps:\n  - name: bad\n    agent: missing-agent\n")
	stdout.Reset()
	stderr.Reset()
	if code := Execute(ctx, []string{"reload"}, strings.NewReader(""), &stdout, &stderr, "test"); code == 0 || !strings.Contains(stderr.String(), "missing-agent") {
		t.Fatalf("bad factory reload: code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	writeConfigFile(t, directory, "factory/pipelines/quick.yaml", "description: Quick.\nsteps:\n  - name: work\n    run: \"true\"\n")

	writeConfigFile(t, directory, "config.yaml", `server:
  listen: 127.0.0.1:9999
  database: .tsune/other.db
  factory: factory
  default_pipeline: default

github:
  handle: updated-bot
  repositories:
    - owner/one
    - owner/two
`)
	stdout.Reset()
	stderr.Reset()
	if code := Execute(ctx, []string{"reload"}, strings.NewReader(""), &stdout, &stderr, "test"); code != 0 {
		t.Fatalf("restart-needed reload failed: code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	for _, want := range []string{
		"Reloaded:",
		"github.handle: tsune-bot -> updated-bot",
		"Restart required to apply:",
		"server.listen",
		"server.database",
	} {
		if !strings.Contains(stdout.String(), want) {
			t.Fatalf("restart-needed stdout missing %q:\n%s", want, stdout.String())
		}
	}

	db, err := database.Open(filepath.Join(directory, ".tsune", "jobs.db"))
	if err != nil {
		t.Fatal(err)
	}
	store := identityOn(db)
	opToken, err := store.CreateToken(ctx, "ops", identity.RoleOperator)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()

	stdout.Reset()
	stderr.Reset()
	if code := Execute(ctx, []string{"reload", "--url=" + boundURL, "--token=" + opToken}, strings.NewReader(""), &stdout, &stderr, "test"); code != 0 {
		t.Fatalf("remote reload failed: code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "No reloadable changes applied.") || !strings.Contains(stdout.String(), "server.listen") {
		t.Fatalf("remote reload stdout = %q", stdout.String())
	}

	cancel()
	if code := <-startDone; code != 0 {
		t.Fatalf("start exit code = %d, stderr = %s", code, notifier.body.String())
	}
	if _, err := os.Stat(filepath.Join(directory, ".tsune", controlPlaneStateFile)); !os.IsNotExist(err) {
		t.Fatalf("control-plane state file was not cleaned up: err = %v", err)
	}

	stdout.Reset()
	stderr.Reset()
	if code := Execute(t.Context(), []string{"reload", "--url=" + boundURL, "--token=" + opToken}, strings.NewReader(""), &stdout, &stderr, "test"); code == 0 || !strings.Contains(stderr.String(), "could not reach control plane") {
		t.Fatalf("stopped reload: code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}

func TestATokenACommandMakesGoesOnlyToThisMachineAndExpires(t *testing.T) {
	t.Setenv("TSUNE_URL", "")
	t.Setenv("TSUNE_TOKEN", "")
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "jobs.db")
	options := &commandOptions{configPath: filepath.Join(dir, "config.yaml")}
	if err := os.WriteFile(options.configPath, []byte("server:\n  database: "+dbPath+"\ngithub:\n  handle: bot\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, remote := range []string{"http://tsune.example.com:8080", "https://10.0.0.5:8080", "http://[2001:db8::1]:8080"} {
		if _, err := dialControlPlane(t.Context(), options, remote, "", "reload"); err == nil || !strings.Contains(err.Error(), "not on this machine") {
			t.Fatalf("dial %s with a token of its own: err = %v, want a refusal", remote, err)
		}
	}
	server := serveServer(t, atRevision(clientRevision))
	port := server.Listener.Addr().(*net.TCPAddr).Port
	// Go dials the unspecified address as this machine, but it is no loopback address.
	plane, err := dialControlPlane(t.Context(), options, fmt.Sprintf("http://0.0.0.0:%d", port), "an-operator-token", "reload")
	if err != nil || plane.token != "an-operator-token" {
		t.Fatalf("a token the operator gave goes where they say: plane = %+v, err = %v", plane, err)
	}

	if !isLoopbackHost("::1") {
		t.Error("::1 is not this machine")
	}
	for _, local := range []string{fmt.Sprintf("http://127.0.0.1:%d", port), fmt.Sprintf("http://localhost:%d", port)} {
		plane, err := dialControlPlane(t.Context(), options, local, "", "reload")
		if err != nil {
			t.Fatalf("dial %s: %v", local, err)
		}
		db, err := database.Open(dbPath)
		if err != nil {
			t.Fatal(err)
		}
		var expires *string
		if err := db.Pool().QueryRowContext(t.Context(), `SELECT expires_at FROM tokens WHERE revoked_at IS NULL`).Scan(&expires); err != nil || expires == nil {
			t.Fatalf("the token %s made: expires_at = %v, err = %v; want an expiry", local, expires, err)
		}
		db.Close()
		plane.close()
	}
}

func TestReloadThatTimesOutNamesTheControlPlane(t *testing.T) {
	hung := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer hung.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()

	_, err := postReload(ctx, controlPlane{url: hung.URL, token: "token"})

	if err == nil || !strings.Contains(err.Error(), "could not reach control plane at "+hung.URL) {
		t.Fatalf("err = %v, want it to name the control plane it could not reach", err)
	}
}

func TestWriteControlPlaneStateOmitsPostgresURL(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte("server:\n  database: postgres://user:supersecret@db.example.com:5432/tsune\ngithub:\n  handle: bot\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := config.LoadConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	cleanup := writeControlPlaneState(loaded, ln.Addr())
	defer cleanup()

	statePath := filepath.Join(dir, config.StateDir, controlPlaneStateFile)
	raw, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("read state file: %v", err)
	}
	if strings.Contains(string(raw), "supersecret") || strings.Contains(string(raw), "postgres://") {
		t.Fatalf("control-plane.json leaked postgres DSN: %s", string(raw))
	}
	if state, ok := findControlPlaneState(cfgPath); !ok || state.Database != "" {
		t.Fatalf("findControlPlaneState = (%+v, %v), want empty database", state, ok)
	}
}
