package e2e

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/tickets"
)

// A finished run that cannot be recorded, here because GitHub refuses the pull
// request lookup, says why in the control plane's log. Once GitHub answers, the
// runner's retry records it.
func TestAFailedCompletionIsLoggedAndRetried(t *testing.T) {
	s := startWith(t, options{factory: func(t *testing.T, directory string) {
		writeFile(t, filepath.Join(directory, "presets", "quick.yaml"), "description: Test.\ntimeout: 1m\nsteps:\n  - name: quick\n    run: \"true\"\n", 0o600)
	}})
	s.github.FailOn("pr list", "HTTP 401: Bad credentials")
	created := s.createPromptJob(t, "quick-1", "quick", "Say hello")
	deadline := time.Now().Add(20 * time.Second)
	for !strings.Contains(s.log.String(), "recording it failed and the runner will retry") {
		if time.Now().After(deadline) {
			t.Fatalf("log:\n%s", s.log.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !strings.Contains(s.log.String(), "Bad credentials") {
		t.Fatalf("the log does not say why:\n%s", s.log.String())
	}
	if view := s.job(t, created.Id); view.State != jidokav1.JobState_JOB_STATE_RUNNING {
		t.Fatalf("job = %v", view)
	}
	s.github.Recover()
	s.waitForState(t, created.Id, tickets.StateDone)
}
