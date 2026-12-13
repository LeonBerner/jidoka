package runner

import (
	"os"
	"path/filepath"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// A step gets the job's issue as JIDOKA_ISSUE, empty when the job has none,
// and a run whose issue is not a reference is refused.
func TestStepEnvironmentCarriesTheIssue(t *testing.T) {
	for _, issue := range []string{"", "#12", "ENG-123"} {
		t.Run("issue "+issue, func(t *testing.T) {
			req := stepsRequest(runnerv1.Step{Name: "env", Run: `printf '%s|%s' "${JIDOKA_ISSUE-unset}" "$JIDOKA_ISSUE" > out`})
			req.Issue = issue
			res, ws := run(t, req)
			if res.State != StateSucceeded {
				t.Fatalf("result = %+v", res)
			}
			got, err := os.ReadFile(filepath.Join(ws.Directory, "out"))
			if err != nil {
				t.Fatal(err)
			}
			if want := issue + "|" + issue; string(got) != want {
				t.Fatalf("env output = %q, want %q", got, want)
			}
		})
	}
	t.Run("invalid issue rejected", func(t *testing.T) {
		req := stepsRequest(runnerv1.Step{Name: "env", Run: "true"})
		req.Issue = "#12\nCloses #13"
		root := t.TempDir()
		if _, err := PrepareWorkspace(WorkspaceOptions{
			Request:     req,
			Root:        root,
			GitHubToken: "tok",
			Home:        filepath.Join(root, "home"),
		}); err == nil {
			t.Fatal("expected PrepareWorkspace to reject an invalid Issue")
		}
	})
}
