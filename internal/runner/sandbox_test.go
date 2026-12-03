package runner

import (
	"bytes"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// prefixSandbox stands in for a real sandbox: it runs the command through
// env, which sets a variable the command can see.
type prefixSandbox struct{ got []string }

func (s *prefixSandbox) Wrap(command []string) []string {
	s.got = slices.Clone(command)
	return append([]string{"/usr/bin/env", "SANDBOXED=yes"}, command...)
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
