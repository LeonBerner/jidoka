package runner

import (
	"bytes"
	"context"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

// prefixSandbox stands in for a real sandbox: it runs the command through
// env, which sets a variable the command can see. Its watch reports denied
// when a failed process asks what was denied.
type prefixSandbox struct {
	got    []string
	denied string
	// watches counts started watches, stops the stopped ones and explains
	// those asked to explain a failure.
	watches, stops, explains int
}

func (s *prefixSandbox) Wrap(command []string) []string {
	s.got = slices.Clone(command)
	return append([]string{"/usr/bin/env", "SANDBOXED=yes"}, command...)
}

func (s *prefixSandbox) Watch() func(explain bool) string {
	s.watches++
	return func(explain bool) string {
		s.stops++
		if !explain {
			return ""
		}
		s.explains++
		return s.denied
	}
}

func TestExecuteStartsTheCommandTheSandboxWraps(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal(err)
	}
	sandbox := &prefixSandbox{}
	var stdout bytes.Buffer
	result, err := Execute(t.Context(), Options{
		Directory:     t.TempDir(),
		DataDirectory: t.TempDir(),
		// The sandbox launcher searches the step's PATH, where a step's own
		// script could be called sh. The program is found with the runner's.
		Environment: []string{"PATH=/nowhere"},
		Command:     Command{Name: "wrapped", Args: []string{"sh", "-c", `printf %s "$SANDBOXED"`}, Timeout: testTimeout},
		Stdout:      &stdout,
		Stderr:      &bytes.Buffer{},
		Sandbox:     sandbox,
	})
	if err != nil || result.State != StateSucceeded {
		t.Fatalf("result = %+v, err = %v", result, err)
	}
	if want := []string{sh, "-c", `printf %s "$SANDBOXED"`}; !slices.Equal(sandbox.got, want) {
		t.Fatalf("sandbox wrapped %q, want %q", sandbox.got, want)
	}
	if stdout.String() != "yes" || result.Command != "wrapped" {
		t.Fatalf("stdout = %q, command = %q", stdout.String(), result.Command)
	}
}

func TestExecuteReportsASandboxedProgramItCannotFind(t *testing.T) {
	result, err := Execute(t.Context(), Options{
		Directory:     t.TempDir(),
		DataDirectory: t.TempDir(),
		Command:       Command{Name: "missing", Args: []string{"jidoka-no-such-program"}, Timeout: testTimeout},
		Stdout:        &bytes.Buffer{},
		Stderr:        &bytes.Buffer{},
		Sandbox:       &prefixSandbox{},
	})
	if err == nil || result.State != StateFailed || !strings.Contains(err.Error(), `start command "jidoka-no-such-program"`) {
		t.Fatalf("result = %+v, err = %v", result, err)
	}
}

func TestExecuteAppendsWhatTheSandboxDeniedAFailedProcess(t *testing.T) {
	const denied = "jidoka: sandbox denied 1 operation during this step:\n  file-read-data /secret (cat)\n"
	sandbox := &prefixSandbox{denied: denied}
	var stderr bytes.Buffer
	result, err := Execute(t.Context(), Options{
		Directory:     t.TempDir(),
		DataDirectory: t.TempDir(),
		Command:       Command{Name: "denied", Args: []string{"sh", "-c", "echo cannot read >&2; exit 3"}, Timeout: testTimeout},
		Stdout:        &bytes.Buffer{},
		Stderr:        &stderr,
		Sandbox:       sandbox,
	})
	if result.State != StateFailed || result.ExitCode != 3 || err == nil || err.Error() != "command exited with status 3" {
		t.Fatalf("result = %+v, err = %v", result, err)
	}
	if recorded := outputFor(t, readEvents(t, result.EventsPath), "stderr"); recorded != "cannot read\n"+denied {
		t.Fatalf("recorded stderr = %q", recorded)
	}
	// The live stream ends with the process's own last line, which a failed
	// step's error quotes.
	if stderr.String() != "cannot read\n" {
		t.Fatalf("live stderr = %q", stderr.String())
	}
	if sandbox.watches != 1 || sandbox.stops != 1 || sandbox.explains != 1 {
		t.Fatalf("watches = %d, stops = %d, explains = %d", sandbox.watches, sandbox.stops, sandbox.explains)
	}
}

func TestExecuteDoesNotAskWhatTheSandboxDeniedASucceededProcess(t *testing.T) {
	sandbox := &prefixSandbox{denied: "jidoka: sandbox denied 1 operation during this step:\n"}
	result, err := Execute(t.Context(), Options{
		Directory:     t.TempDir(),
		DataDirectory: t.TempDir(),
		Command:       Command{Name: "fine", Args: []string{"sh", "-c", "echo fine >&2"}, Timeout: testTimeout},
		Stdout:        &bytes.Buffer{},
		Stderr:        &bytes.Buffer{},
		Sandbox:       sandbox,
	})
	if err != nil || result.State != StateSucceeded {
		t.Fatalf("result = %+v, err = %v", result, err)
	}
	if recorded := outputFor(t, readEvents(t, result.EventsPath), "stderr"); recorded != "fine\n" {
		t.Fatalf("recorded stderr = %q", recorded)
	}
	if sandbox.watches != 1 || sandbox.stops != 1 || sandbox.explains != 0 {
		t.Fatalf("watches = %d, stops = %d, explains = %d", sandbox.watches, sandbox.stops, sandbox.explains)
	}
}

func TestExecuteDoesNotAskWhatTheSandboxDeniedACancelledProcess(t *testing.T) {
	sandbox := &prefixSandbox{denied: "jidoka: sandbox denied 1 operation during this step:\n"}
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(200*time.Millisecond, cancel)
	result, _ := Execute(ctx, Options{
		Directory:     t.TempDir(),
		DataDirectory: t.TempDir(),
		Command:       Command{Name: "cancelled", Args: []string{"sh", "-c", "sleep 30"}, Timeout: testTimeout},
		Stdout:        &bytes.Buffer{},
		Stderr:        &bytes.Buffer{},
		Sandbox:       sandbox,
	})
	if result.State != StateCancelled || sandbox.stops != 1 || sandbox.explains != 0 {
		t.Fatalf("result = %+v, stops = %d, explains = %d", result, sandbox.stops, sandbox.explains)
	}
}
