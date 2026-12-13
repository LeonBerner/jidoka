package runner

import (
	"path/filepath"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// A step gets its job's issue as JIDOKA_ISSUE, and a job with none gets none.
func TestAStepGetsItsJobsIssue(t *testing.T) {
	for _, issue := range []string{"#12", ""} {
		t.Run("issue "+issue, func(t *testing.T) {
			root := t.TempDir()
			req := runnerv1.RunRequest{
				RunID:         "run_111122223333444455556666",
				JobID:         "j_issue",
				Pipeline:      "default",
				Branch:        "jidoka/j_issue",
				Issue:         issue,
				Prompt:        "Fix it",
				TimeoutMillis: 30_000,
				GitName:       "bot",
				GitEmail:      "bot@example.com",
				Steps: []runnerv1.Step{
					{Name: "check-env", Run: `printf "[%s|%s]" "$JIDOKA_ISSUE" "${JIDOKA_ISSUE+set}" > "$JIDOKA_DIR/result.md"`},
				},
			}
			ws, err := PrepareWorkspace(WorkspaceOptions{Request: req, Root: root, Home: filepath.Join(root, "home")})
			if err != nil {
				t.Fatalf("PrepareWorkspace: %v", err)
			}
			res := RunSteps(t.Context(), req, ws, t.TempDir())
			want := "[|]"
			if issue != "" {
				want = "[" + issue + "|set]"
			}
			if res.State != StateSucceeded || res.Report == nil || res.Report.Summary != want {
				t.Fatalf("State = %s, err = %q, report = %+v, want %s", res.State, res.Error, res.Report, want)
			}
		})
	}
}
