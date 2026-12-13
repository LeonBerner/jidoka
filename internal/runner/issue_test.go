package runner

import (
	"os"
	"path/filepath"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// A step gets the issue its job works on as JIDOKA_ISSUE, and an empty one when the job works
// on none, whatever the runner's own environment says.
func TestAStepGetsTheIssueItsJobWorksOn(t *testing.T) {
	for _, issue := range []string{"#12", "owner/tracker#12", "ENG-123", ""} {
		t.Run(issue, func(t *testing.T) {
			req := stepsRequest(runnerv1.Step{Name: "env", Run: `printf '%s' "$JIDOKA_ISSUE" > out`})
			req.Issue = issue
			root := t.TempDir()
			ws, err := PrepareWorkspace(WorkspaceOptions{
				Request: req, Root: root, GitHubToken: "token", Home: filepath.Join(root, "home"),
				Environment: []string{"PATH=" + os.Getenv("PATH"), "JIDOKA_ISSUE=#999"},
			})
			if err != nil {
				t.Fatal(err)
			}
			res := RunSteps(t.Context(), req, ws, t.TempDir())
			if res.State != StateSucceeded {
				t.Fatalf("result = %+v", res)
			}
			got, err := os.ReadFile(filepath.Join(ws.Directory, "out"))
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != issue {
				t.Fatalf("JIDOKA_ISSUE = %q, want %q", got, issue)
			}
		})
	}
}

func TestAWorkspaceRefusesAnIssueThatIsNotAReference(t *testing.T) {
	req := stepsRequest(runnerv1.Step{Name: "env", Run: "true"})
	req.Issue = "#12\nCloses #13"
	root := t.TempDir()
	if _, err := PrepareWorkspace(WorkspaceOptions{Request: req, Root: root, GitHubToken: "tok", Home: filepath.Join(root, "home")}); err == nil {
		t.Fatal("PrepareWorkspace took an issue that is not a reference")
	}
}
