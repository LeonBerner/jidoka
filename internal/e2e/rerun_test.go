package e2e

import (
	"fmt"
	"path/filepath"
	"testing"

	"connectrpc.com/connect"

	"github.com/LeonBerner/jidoka/internal/tickets"
)

// A failed job runs its preset again from the first step when someone asks.
func TestRerunStartsAFailedJobAgain(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "ran-once")
	s := startWith(t, options{factory: func(t *testing.T, directory string) {
		step := fmt.Sprintf("test -e %q || { touch %q; exit 1; }", marker, marker)
		writeFile(t, filepath.Join(directory, "presets", "flaky.yaml"), fmt.Sprintf("description: Test.\ntimeout: 1m\nsteps:\n  - name: flaky\n    run: '%s'\n", step), 0o600)
	}})
	created := s.createPromptJob(t, "flaky-1", "flaky", "Try it")
	s.waitForState(t, created.Id, tickets.StateFailed)
	if err := s.rerunJob(t, created.Id); err != nil {
		t.Fatalf("rerun: %v", err)
	}
	s.waitForState(t, created.Id, tickets.StateDone)
	if err := s.rerunJob(t, "missing"); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("missing: %v", err)
	}
}
