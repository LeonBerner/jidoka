package e2e

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/jobs"
)

// A project that declares .jidoka/setup.yaml gets a warm workspace on a
// runner that keeps them. The job's first run builds it and its merge gate
// run starts from a copy, and every agent finds what the setup installed in a
// workspace that checkout brought up to date rather than cloned again.
func TestARunStartsFromTheWarmWorkspaceItsProjectsSetupLeft(t *testing.T) {
	s := startWith(t, options{warm: true, claude: func(output string) string {
		// Each agent says what it found of the setup's install.
		return strings.Replace(claudeScript(output), "#!/bin/sh\n", "#!/bin/sh\n{ cat deps/log 2>/dev/null || echo missing; } >> "+output+"/deps\n", 1)
	}})
	clone := t.TempDir()
	git(t, clone, "clone", "--quiet", s.remote, ".")
	writeFile(t, filepath.Join(clone, ".gitignore"), "deps/\n", 0o600)
	// The fake forge serves no Git over HTTPS, so the setup points the clone
	// at the test's remote, for checkout's fetch and publish's push.
	writeFile(t, filepath.Join(clone, ".jidoka", "setup.yaml"), "run: |\n  git config url."+s.remote+".insteadOf https://github.com/owner/repo.git\n  mkdir deps\n  echo installed >> deps/log\n", 0o600)
	git(t, clone, "add", ".")
	git(t, clone, "commit", "--quiet", "-m", "Set up")
	git(t, clone, "push", "--quiet", "origin", "main")

	job := s.createJobRecord(t)
	s.waitForState(t, job.ID, jobs.Done)
	history, err := s.runs.ForJob(t.Context(), job.ID)
	if err != nil || len(history) != 2 {
		t.Fatalf("runs = %+v, err = %v; want the run that opened the pull request and its merge gate run", history, err)
	}
	for run, how := range map[string]string{history[0].ID: "built for it", history[1].ID: "kept"} {
		if want := "jidoka: run " + run + " started from a warm workspace its runner " + how + "\n"; !strings.Contains(s.log.String(), want) {
			t.Fatalf("the log does not say %q:\n%s", want, s.log.String())
		}
	}
	if seen := s.read(t, "deps"); seen != "installed\ninstalled\ninstalled\n" {
		t.Fatalf("the implement, publish and merge gate agents found %q", seen)
	}
}
