package runner

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

func TestAStepWhosePushWasHeldReportsItWithACheckpoint(t *testing.T) {
	bare := initBareRemote(t)
	hold := `echo '{"findings":["changes protected path go.mod","found ghp_0123456789abcdefABCDEF0123456789abcd"]}' > "$JIDOKA_DIR/push-held.json"`
	request := stepsRequest(
		runnerv1.Step{Name: "checkout", Run: checkoutScript(bare)},
		runnerv1.Step{Name: "publish", Run: hold + "; echo 'Push held: changes protected path go.mod' >&2; exit 1"},
	)
	result, _ := run(t, request)
	if result.State != StateFailed || result.FailedStep != "publish" || result.Checkpoint == nil {
		t.Fatalf("result = %+v", result)
	}
	if result.PushHeld == nil || !slices.Equal(result.PushHeld.Findings, []string{"changes protected path go.mod", "found ***"}) {
		t.Fatalf("held = %+v, want its findings, masked", result.PushHeld)
	}

	// Only the step that fails says so: an earlier step's file, and one that is
	// not what jidoka push writes, count for nothing.
	for name, steps := range map[string][]runnerv1.Step{
		"an earlier step":   {{Name: "early", Run: hold}, {Name: "publish", Run: "exit 1"}},
		"a step that works": {{Name: "publish", Run: hold}},
		"an invalid file":   {{Name: "publish", Run: `echo '{"findings":[]}' > "$JIDOKA_DIR/push-held.json"; exit 1`}},
	} {
		if result, _ := run(t, stepsRequest(steps...)); result.PushHeld != nil {
			t.Errorf("%s: held = %+v", name, result.PushHeld)
		}
	}
}

// The policy comes from the request, whatever a runner's own environment says,
// and only the step a person allowed the push at hears that they did.
func TestStepsGetThePushGuardAndOnlyTheResumedOneThePermission(t *testing.T) {
	const record = `echo "guard=$JIDOKA_PUSH_GUARD names=$JIDOKA_SECRET_NAMES allowed=$JIDOKA_PUSH_ALLOWED_BY" >> "$JIDOKA_DIR/../seen"`
	request := stepsRequest(
		runnerv1.Step{Name: "checkout", Run: record},
		runnerv1.Step{Name: "publish", Run: record},
		runnerv1.Step{Name: "after", Run: record},
	)
	request.PushGuard = &runnerv1.PushGuard{Protect: []string{"go.mod"}, MaxFiles: 1, MaxBytes: 2}
	request.PushAllowedBy, request.ResumeFromStep = "ana", "publish"
	request.Checkpoint = &runnerv1.Checkpoint{FailedStep: "publish"}
	root := t.TempDir()
	workspace, err := PrepareWorkspace(WorkspaceOptions{
		Request: request, Root: root, GitHubToken: "token", Home: filepath.Join(root, "home"),
		Environment: []string{"PATH=" + os.Getenv("PATH"), "JIDOKA_PUSH_GUARD={}", "MY_API_KEY=x"}, SecretNames: []string{"MY_API_KEY"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result := RunSteps(t.Context(), request, workspace, t.TempDir()); result.State != StateSucceeded {
		t.Fatalf("result = %+v", result)
	}
	seen, err := os.ReadFile(filepath.Join(workspace.Control, "..", "seen"))
	if err != nil {
		t.Fatal(err)
	}
	const policy = `guard={"protect":["go.mod"],"max_files":1,"max_bytes":2} names=MY_API_KEY allowed=`
	if want := policy + "\n" + policy + "ana\n" + policy + "\n"; string(seen) != want {
		t.Fatalf("steps saw\n%s\nwant\n%s", seen, want)
	}
}
