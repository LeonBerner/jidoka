package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LeonBerner/tsune/internal/jobs"
)

func seedFormalCheck(t *testing.T, remote string) {
	t.Helper()
	seed := t.TempDir()
	git(t, seed, "clone", "--quiet", remote, ".")
	writeFile(t, filepath.Join(seed, "state.txt"), "safe\n", 0o644)
	git(t, seed, "add", ".")
	git(t, seed, "commit", "--quiet", "-m", "Add the state")
	synced := git(t, seed, "rev-parse", "HEAD")
	writeFile(t, filepath.Join(seed, ".tsune", "verify", "state", "SKILL.md"), "---\nname: state\ndescription: Use when changing state.txt.\n"+
		"tool: grep\ncommand: grep -qx safe state.txt\ncovers:\n  - state.txt\nsync_commit: "+synced+"\n---\nProperty: the state is safe.\n", 0o644)
	git(t, seed, "add", ".")
	git(t, seed, "commit", "--quiet", "-m", "Check the state")
	git(t, seed, "push", "--quiet", "origin", "main")
}

func stateClaude(change string) func(output string) string {
	return func(output string) string {
		return "#!/bin/sh\n" + fakeLaterSteps(output) + `cat > /dev/null
echo '- Changed the state, because the request asked.' > "$TSUNE_DIR/assumptions.md"
` + change + `
git add --all
git commit --quiet -m 'change the state'
`
	}
}

func installFormalVerify(t *testing.T, directory string) {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("..", "..", "examples", "pipelines", "formal-verify.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(directory, "pipelines", "formal-verify.yaml"), string(body), 0o600)
}

func TestFormalChecksHoldAPullRequestThatBreaksAProperty(t *testing.T) {
	for _, test := range []struct {
		name, change, hold string
	}{
		{"a change that breaks the property", "echo unsafe > state.txt", "Left open: formal check state failed: grep -qx safe state.txt failed: exit status 1."},
		{"a change to the check", "echo 'Checked again.' >> .tsune/verify/state/SKILL.md", "Left open: merge gate requires human review (high risk): Tripwire: modifies formal check .tsune/verify/state/SKILL.md."},
		{"a change the check does not cover", "echo hello > other.txt", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := startWith(t, options{claude: stateClaude(test.change), factory: installFormalVerify})
			seedFormalCheck(t, s.remote)
			created := s.createPromptJob(t, "api:formal-verify", "formal-verify", "Change the state")
			want := jobs.Done
			if test.hold != "" {
				want = jobs.PRReady
			}
			s.waitForState(t, created.Id, want)
			if merged := len(s.github.Merged()) == 1; merged != (test.hold == "") {
				t.Fatalf("merged = %v", s.github.Merged())
			}
			history, err := s.store.RunsOf(t.Context(), created.Id)
			if err != nil || len(history) != 2 {
				t.Fatalf("runs = %+v, err = %v", history, err)
			}
			if got := stepStates(history[1]); got != "checkout=succeeded merge-gate=succeeded verify=succeeded merge=succeeded" {
				t.Fatalf("merge gate run = %s", got)
			}
			if summary := history[1].Report.Summary; test.hold != "" && !strings.HasPrefix(summary, test.hold) {
				t.Fatalf("summary = %q, want it to start %q", summary, test.hold)
			}
		})
	}
}
