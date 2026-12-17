package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/jobs"
)

// checkedClaude is the fake claude whose implement step commits a state the
// repository's check refuses, and whose fix-checks step runs fix.
func checkedClaude(fix string) func(output string) string {
	return func(output string) string {
		return "#!/bin/sh\n" + `case "$*" in
*"Your step is to fix the repository's failed checks"*)
  cat > /dev/null
  cp "$JIDOKA_DIR/checks.json" ` + output + `/checks.json
  echo fixed >> ` + output + `/fixes
  ` + fix + `
  exit 0;;
esac
` + fakeLaterSteps(output) + `cat > /dev/null
echo '- Changed the state, because the request asked.' > "$JIDOKA_DIR/assumptions.md"
echo unsafe > state.txt
git commit --quiet --all -m 'change the state'
`
	}
}

func seedRepositoryChecks(t *testing.T, remote, declared string) {
	t.Helper()
	seed := t.TempDir()
	git(t, seed, "clone", "--quiet", remote, ".")
	writeFile(t, filepath.Join(seed, "state.txt"), "safe\n", 0o644)
	writeFile(t, filepath.Join(seed, ".jidoka", "checks.yaml"), declared, 0o644)
	git(t, seed, "add", ".")
	git(t, seed, "commit", "--quiet", "-m", "Check the state")
	git(t, seed, "push", "--quiet", "origin", "main")
}

// A change that fails the repository's checks gets one round to fix them, and
// is pushed only when the second run passes.
func TestRepositoryChecksRunBeforeThePush(t *testing.T) {
	const declared = "checks:\n  - name: state\n    command: echo the state is $(cat state.txt); grep -qx safe state.txt\n"
	for _, test := range []struct {
		name, declared, fix string
		// failure is in the job's result, or empty when the branch is pushed.
		failure string
		fixes   int
	}{
		{"a fix that works", declared, "echo safe > state.txt; git commit --quiet --all -m 'fix the state'", "", 1},
		{"a fix that does not work", declared, "git commit --quiet --allow-empty -m 'try'", "1 of 1 repository checks failed: state", 1},
		{"a fix that is not committed", declared, "echo safe > state.txt", "files still have uncommitted changes after fix-checks", 1},
		{"a file that does not parse", "checks: [", "true", ".jidoka/checks.yaml on origin/HEAD", 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := startWith(t, options{claude: checkedClaude(test.fix)})
			seedRepositoryChecks(t, s.remote, test.declared)
			created := s.createPromptJob(t, "api:checks", "default", "Change the state")
			want, steps := jobs.Done, "checkout=succeeded implement=succeeded check=succeeded publish=succeeded"
			if test.failure != "" {
				want, steps = jobs.Failed, "checkout=succeeded implement=succeeded check=failed"
			}
			s.waitForState(t, created.Id, want)
			history, err := s.runs.ForJob(t.Context(), created.Id)
			if err != nil || len(history) == 0 {
				t.Fatalf("runs = %+v, err = %v", history, err)
			}
			if got := stepStates(history[0]); !strings.HasPrefix(got, steps) || strings.Contains(got, "publish=succeeded") != (test.failure == "") {
				t.Fatalf("steps = %s, want %s", got, steps)
			}
			entries, err := s.store.Entries(t.Context(), created.Id)
			if err != nil || len(entries) == 0 {
				t.Fatalf("entries = %+v, err = %v", entries, err)
			}
			if last := entries[len(entries)-1].Body; !strings.Contains(last, test.failure) {
				t.Fatalf("result = %q, want it to hold %q", last, test.failure)
			}
			if pushed := git(t, s.remote, "branch", "--list", "jidoka/*") != ""; test.failure != "" && pushed {
				t.Fatal("the branch was pushed")
			}
			fixes, _ := os.ReadFile(filepath.Join(s.output, "fixes"))
			if got := strings.Count(string(fixes), "fixed"); got != test.fixes {
				t.Fatalf("fix-checks ran %d times, want %d", got, test.fixes)
			}
			if test.fixes > 0 {
				saw, err := os.ReadFile(filepath.Join(s.output, "checks.json"))
				if err != nil || !strings.Contains(string(saw), `"output": "the state is unsafe\n"`) {
					t.Fatalf("fix-checks saw %s, err = %v", saw, err)
				}
			}
		})
	}
}
