package cli

import (
	"bytes"
	"context"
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

func (n *listenNotifier) String() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.body.String()
}

func TestReloadCLIGoodBadAndRestartRequired(t *testing.T) {
	fakegh.Install(t, "tsune-bot")
	directory := inTempDirectory(t)

	writeConfigFile(t, directory, "factory/agents/implement.md", "---\nharness: claude\n---\nImplement v1.\n")
	writeConfigFile(t, directory, "factory/pipelines/default.yaml", "description: Default.\nsteps:\n  - name: work\n    agent: implement\n")
	writeConfigFile(t, directory, "config.yaml", `server:
  listen: 127.0.0.1:0
  database: state/jobs.db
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
  database: state/jobs.db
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
	if rows := strings.Split(strings.TrimSpace(stdout.String()), "\n"); len(rows) != 2 || !strings.HasPrefix(rows[1], "local-commands ") {
		t.Fatalf("the list has more or less than the token of the commands of this machine:\n%s", stdout.String())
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

	t.Setenv(config.ListenEnv, "")
	writeConfigFile(t, directory, "config.yaml", `server:
  listen: 127.0.0.1:9999
  database: state/other.db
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

	db, err := database.Open(filepath.Join(directory, "state", "jobs.db"))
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
	stdout.Reset()
	stderr.Reset()
	if code := Execute(t.Context(), []string{"reload", "--url=" + boundURL, "--token=" + opToken}, strings.NewReader(""), &stdout, &stderr, "test"); code == 0 || !strings.Contains(stderr.String(), "could not reach control plane") {
		t.Fatalf("stopped reload: code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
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

func TestTheStateFileHoldsOnlyTheAddressAsAnIP(t *testing.T) {
	for name, databasePath := range map[string]string{"SQLite": "jobs.db", "PostgreSQL": "postgres://user:supersecret@db.example.com:5432/tsune"} {
		t.Run(name, func(t *testing.T) {
			directory := t.TempDir()
			t.Setenv(config.ListenEnv, "")
			loaded, err := config.LoadConfig(writeConfigFile(t, directory, "config.yaml", "server:\n  listen: localhost:4321\n  database: "+databasePath+"\ngithub:\n  handle: bot\n"))
			if err != nil {
				t.Fatal(err)
			}

			release, err := writeControlPlaneState(loaded, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 4321})
			if err != nil {
				t.Fatal(err)
			}
			defer release()

			raw, err := os.ReadFile(filepath.Join(directory, config.StateDir, controlPlaneStateFile))
			if want := "{\"url\":\"http://127.0.0.1:4321\"}\n"; err != nil || string(raw) != want {
				t.Errorf("state = %q, err = %v; want %q", raw, err, want)
			}
			if _, err := os.Stat(filepath.Join(directory, controlPlaneStateFile)); !os.IsNotExist(err) {
				t.Errorf("a second state file lies beside the database: err = %v", err)
			}
		})
	}
}
