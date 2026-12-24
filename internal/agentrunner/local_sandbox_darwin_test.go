package agentrunner

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/runner"
	"github.com/LeonBerner/jidoka/internal/sandbox"
)

var sandboxDenial = regexp.MustCompile(`Operation not permitted`)

// Every Mac has Seatbelt, so the sandbox tests fail where it cannot run.
func requireSandbox(*testing.T) {}

func (s sandboxedRunner) recordedStderr(t *testing.T, runID string) string {
	t.Helper()
	file, err := os.Open(filepath.Join(s.data, "runs", runID, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var recorded strings.Builder
	lines := bufio.NewScanner(file)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		var event runner.Event
		if err := json.Unmarshal(lines.Bytes(), &event); err != nil {
			t.Fatal(err)
		}
		if event.Type == "process.output" && event.Stream == "stderr" {
			chunk, err := base64.StdEncoding.DecodeString(event.Data)
			if err != nil {
				t.Fatal(err)
			}
			recorded.Write(chunk)
		}
	}
	return recorded.String()
}

func requireLogStream(t *testing.T) {
	t.Helper()
	current, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	groups, err := current.GroupIds()
	if err != nil {
		t.Fatal(err)
	}
	const admin = "80"
	if !slices.Contains(groups, admin) {
		t.Skip("macOS streams its log only to an admin, and this account is not one")
	}
}

func TestSandboxedStepThatFailsRecordsWhatTheSandboxDenied(t *testing.T) {
	requireLogStream(t)
	s := newSandboxedRunner(t, config.Sandbox{}, "")
	secret := filepath.Join(s.home, ".ssh", "id_ed25519")
	request := sandboxedRequest("cat " + quote(secret) + " || exit 1")
	result := s.local.Execute(t.Context(), request)
	if result.State != runner.StateFailed || !strings.Contains(result.Error, "Operation not permitted") {
		t.Fatalf("result = %+v", result)
	}
	recorded := s.recordedStderr(t, request.RunID)
	for _, want := range []string{
		"jidoka: sandbox denied ",
		"  file-read-data " + secret + " (cat)\n",
		"Allow paths with sandbox.read / sandbox.write in runner.yaml.\n",
	} {
		if !strings.Contains(recorded, want) {
			t.Fatalf("recorded stderr lacks %q:\n%s", want, recorded)
		}
	}
}

func TestSandboxCheckHelper(t *testing.T) {
	if os.Getenv("JIDOKA_SANDBOX_CHECK_HELPER") == "" {
		t.Skip("helper process")
	}
	_, err := NewLocal(config.Runner{DataDirectory: t.TempDir(), Sandbox: config.Sandbox{Enabled: true}}, io.Discard)
	if err == nil {
		os.Stdout.WriteString("started")
		os.Exit(0)
	}
	os.Stdout.WriteString(err.Error())
	os.Exit(3)
}

func TestSandboxRefusesToStartInsideAnotherSandbox(t *testing.T) {
	// Anything but (allow default) alone stops Seatbelt applying a second profile.
	outer := `(version 1)(allow default)(deny file-write* (literal "/private/var/empty/jidoka"))`
	command := exec.Command(sandbox.SandboxExec, "-p", outer, os.Args[0], "-test.run=^TestSandboxCheckHelper$")
	command.Env = append(os.Environ(), "JIDOKA_SANDBOX_CHECK_HELPER=1")
	output, err := command.Output()
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 3 {
		t.Fatalf("the runner started inside a sandbox: %v\n%s", err, output)
	}
	for _, want := range []string{"sandbox: /usr/bin/sandbox-exec cannot apply a profile", "Operation not permitted", "do not nest", "sandbox.enabled: false"} {
		if !strings.Contains(string(output), want) {
			t.Fatalf("message %q lacks %q", output, want)
		}
	}
}
