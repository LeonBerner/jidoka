package runner

import (
	"os"
	"path/filepath"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// A step gets the issue its job works on as JIDOKA_ISSUE, and a step of a job
// with no issue gets none.
func TestAStepGetsTheIssueOfItsJob(t *testing.T) {
	for _, issue := range []string{"#12", ""} {
		request := stepsRequest(runnerv1.Step{Name: "env", Run: `printf '%s|%s' "${JIDOKA_ISSUE-unset}" "${JIDOKA_ISSUE+set}" > out`})
		request.Issue = issue
		result, workspace := run(t, request)
		if result.State != StateSucceeded {
			t.Fatalf("result = %+v", result)
		}
		got, err := os.ReadFile(filepath.Join(workspace.Directory, "out"))
		if err != nil {
			t.Fatal(err)
		}
		want := "#12|set"
		if issue == "" {
			want = "unset|"
		}
		if string(got) != want {
			t.Fatalf("issue %q: a step saw %q, want %q", issue, got, want)
		}
	}
}
