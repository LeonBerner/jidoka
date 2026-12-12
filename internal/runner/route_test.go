package runner

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// writeRoute is a step that leaves body in route.json.
func writeRoute(body string) runnerv1.Step {
	return runnerv1.Step{Name: "implement", Run: `cat > "$JIDOKA_DIR/route.json" <<'EOF'` + "\n" + body + "\nEOF"}
}

func TestARunReportsTheRouteItsAgentLeftHoweverItEnds(t *testing.T) {
	route := `{"playbook":"bug-fix","reason":"The handler returned 500.","principles":["fix-root-causes"],"checks":["go test ./..."]}`
	want := &runnerv1.Route{
		Playbook:      "bug-fix",
		PlaybookTitle: "Bug fix",
		Reason:        "The handler returned 500.",
		Principles:    []runnerv1.RoutePrinciple{{Name: "fix-root-causes", Title: "Fix root causes"}},
		Checks:        []string{"go test ./..."},
	}
	succeeded, _ := run(t, stepsRequest(writeRoute(route)))
	if succeeded.State != StateSucceeded || !reflect.DeepEqual(succeeded.Route, want) {
		t.Fatalf("state = %s, route = %+v", succeeded.State, succeeded.Route)
	}
	failed, _ := run(t, stepsRequest(writeRoute(route), runnerv1.Step{Name: "test", Run: "exit 1"}))
	if failed.State != StateFailed || !reflect.DeepEqual(failed.Route, want) {
		t.Fatalf("a run that failed after its agent wrote the route: state = %s, route = %+v", failed.State, failed.Route)
	}
	none, _ := run(t, stepsRequest(runnerv1.Step{Name: "test", Run: "true"}))
	if none.Route != nil {
		t.Fatalf("a run with no route.json reports %+v", none.Route)
	}
}

func TestARouteThatIsNotValidSaysWhyAndHidesSecrets(t *testing.T) {
	invalid, _ := run(t, stepsRequest(writeRoute(`{"playbook":"guess","reason":"r"}`)))
	if invalid.Route == nil || invalid.Route.Playbook != "" || invalid.Route.Invalid != `route.json has an unknown playbook "guess"` {
		t.Fatalf("route = %+v", invalid.Route)
	}

	const token = "forge-token-0123456789abcdef"
	request := stepsRequest(runnerv1.Step{Name: "implement", Run: `printf '{"playbook":"feature","reason":"r","checks":["curl -H %s"]}' "$GH_TOKEN" > "$JIDOKA_DIR/route.json"`})
	root := t.TempDir()
	workspace, err := PrepareWorkspace(WorkspaceOptions{Request: request, Root: root, GitHubToken: token, Environment: []string{"PATH=" + os.Getenv("PATH")}, Home: filepath.Join(root, "home")})
	if err != nil {
		t.Fatal(err)
	}
	masked := RunSteps(t.Context(), request, workspace, t.TempDir())
	if masked.Route == nil || !reflect.DeepEqual(masked.Route.Checks, []string{"curl -H ***"}) {
		t.Fatalf("route = %+v", masked.Route)
	}
}

// A step can leave anything in its control directory. A route.json that is a
// link is not followed: the run says why it has no route.
func TestARouteThatIsALinkIsNotFollowed(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "route.json")
	if err := os.WriteFile(outside, []byte(`{"playbook":"feature","reason":"read through a link"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	linked, _ := run(t, stepsRequest(runnerv1.Step{Name: "implement", Run: `ln -s '` + outside + `' "$JIDOKA_DIR/route.json"`}))
	if linked.Route == nil || linked.Route.Playbook != "" || !strings.Contains(linked.Route.Invalid, "route.json") {
		t.Fatalf("route = %+v", linked.Route)
	}
}
