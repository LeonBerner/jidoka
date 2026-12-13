package runner

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// writeHoldout is a step that leaves body as holdout.json.
func writeHoldout(body string) runnerv1.Step {
	return runnerv1.Step{Name: "holdout", Run: `printf '%s' '` + body + `' > "$JIDOKA_DIR/holdout.json"`}
}

// A run reports the held-out tests jidoka holdout ran, however it ends, and
// nothing for a holdout.json that is not one jidoka holdout could write or
// that is a link.
func TestARunReportsItsHeldOutTestsHoweverItEnds(t *testing.T) {
	body := `{"pull_request":7,"files":["calc_test.go"],"command":["go","test","./..."],"exit_code":1,"passed":false,"output":"--- FAIL"}`
	want := &runnerv1.Holdout{PullRequest: 7, Files: []string{"calc_test.go"}, Command: []string{"go", "test", "./..."}, ExitCode: 1, Output: "--- FAIL"}
	succeeded, _ := run(t, stepsRequest(writeHoldout(body)))
	if succeeded.State != StateSucceeded || !reflect.DeepEqual(succeeded.Holdout, want) {
		t.Fatalf("state = %s, holdout = %+v", succeeded.State, succeeded.Holdout)
	}
	failed, _ := run(t, stepsRequest(writeHoldout(body), runnerv1.Step{Name: "after", Run: "exit 1"}))
	if failed.State != StateFailed || !reflect.DeepEqual(failed.Holdout, want) {
		t.Fatalf("a run that failed after its held-out tests: state = %s, holdout = %+v", failed.State, failed.Holdout)
	}

	forged, _ := run(t, stepsRequest(writeHoldout(`{"pull_request":7,"files":["calc_test.go"],"command":["true"],"exit_code":1,"passed":true}`)))
	if forged.Holdout != nil {
		t.Fatalf("a holdout that passed with exit code 1 is reported: %+v", forged.Holdout)
	}
	outside := filepath.Join(t.TempDir(), "holdout.json")
	if err := os.WriteFile(outside, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	linked, _ := run(t, stepsRequest(runnerv1.Step{Name: "holdout", Run: `ln -s '` + outside + `' "$JIDOKA_DIR/holdout.json"`}))
	if linked.Holdout != nil {
		t.Fatalf("a holdout.json that is a link is followed: %+v", linked.Holdout)
	}
	none, _ := run(t, stepsRequest(runnerv1.Step{Name: "test", Run: "true"}))
	if none.Holdout != nil {
		t.Fatalf("a run with no holdout.json reports %+v", none.Holdout)
	}
}

func TestHeldOutTestOutputHidesSecrets(t *testing.T) {
	const token = "forge-token-0123456789abcdef"
	request := stepsRequest(runnerv1.Step{Name: "holdout", Run: `printf '{"pull_request":7,"files":["a_test.go"],"command":["curl","%s"],"exit_code":1,"passed":false,"output":"token %s"}' "$GH_TOKEN" "$GH_TOKEN" > "$JIDOKA_DIR/holdout.json"`})
	root := t.TempDir()
	workspace, err := PrepareWorkspace(WorkspaceOptions{Request: request, Root: root, GitHubToken: token, Environment: []string{"PATH=" + os.Getenv("PATH")}, Home: filepath.Join(root, "home")})
	if err != nil {
		t.Fatal(err)
	}
	masked := RunSteps(t.Context(), request, workspace, t.TempDir())
	if masked.Holdout == nil || masked.Holdout.Output != "token ***" || !reflect.DeepEqual(masked.Holdout.Command, []string{"curl", "***"}) {
		t.Fatalf("holdout = %+v", masked.Holdout)
	}
}
