package e2e

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/jobs"
)

// seedFormalCheck commits state.txt, which says safe, to the remote's main
// branch, then the formal check state, which holds that it does and was in
// sync at that commit.
func seedFormalCheck(t *testing.T, remote string) {
	t.Helper()
	seed := t.TempDir()
	git(t, seed, "clone", "--quiet", remote, ".")
	writeFile(t, filepath.Join(seed, "state.txt"), "safe\n", 0o644)
	git(t, seed, "add", ".")
	git(t, seed, "commit", "--quiet", "-m", "Add the state")
	synced := git(t, seed, "rev-parse", "HEAD")
	writeFile(t, filepath.Join(seed, ".jidoka", "verify", "state", "SKILL.md"), "---\nname: state\ndescription: Use when changing state.txt.\n"+
		"tool: grep\ncommand: grep -qx safe state.txt\ncovers:\n  - state.txt\nsync_commit: "+synced+"\n---\nProperty: the state is safe.\n", 0o644)
	git(t, seed, "add", ".")
	git(t, seed, "commit", "--quiet", "-m", "Check the state")
	git(t, seed, "push", "--quiet", "origin", "main")
}

// stateClaude is the fake claude whose implement step runs change in the
// workspace and commits what it did.
func stateClaude(change string) func(output string) string {
	return func(output string) string {
		return "#!/bin/sh\n" + fakeLaterSteps(output) + `cat > /dev/null
echo '- Changed the state, because the request asked.' > "$JIDOKA_DIR/assumptions.md"
` + change + `
git add --all
git commit --quiet -m 'change the state'
`
	}
}

// The formal-verify pipeline runs the formal checks a change touches before the
// merge. A change that breaks a checked property, or edits a check, stays open
// for a person even when the merge gate approves. A change that touches no
// covered code merges as it does on the default pipeline.
func TestFormalChecksHoldAPullRequestThatBreaksAProperty(t *testing.T) {
	for _, test := range []struct {
		name, change, hold string
	}{
		{"a change that breaks the property", "echo unsafe > state.txt", "Left open: formal check state failed: grep -qx safe state.txt failed: exit status 1."},
		{"a change to the check", "echo 'Checked again.' >> .jidoka/verify/state/SKILL.md", "Left open: merge gate requires human review (high risk): Tripwire: modifies formal check .jidoka/verify/state/SKILL.md."},
		{"a change the check does not cover", "echo hello > other.txt", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := startWith(t, options{claude: stateClaude(test.change)})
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
			history, err := s.runs.ForJob(t.Context(), created.Id)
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
