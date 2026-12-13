package runner

import (
	"os"
	"path/filepath"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// A step gets the job's issue as JIDOKA_ISSUE, and a job with no issue none.
func TestAStepGetsTheJobsIssue(t *testing.T) {
	for _, test := range []struct{ issue, want string }{
		{issue: "#12", want: "set:#12"},
		{issue: "ENG-123", want: "set:ENG-123"},
		{want: "unset"},
	} {
		t.Run(test.want, func(t *testing.T) {
			req := stepsRequest(runnerv1.Step{
				Name: "env",
				Run:  `if [ "${JIDOKA_ISSUE+x}" = x ]; then printf 'set:%s' "$JIDOKA_ISSUE"; else printf unset; fi > out`,
			})
			req.Issue = test.issue
			res, ws := run(t, req)
			if res.State != StateSucceeded {
				t.Fatalf("result = %+v", res)
			}
			got, err := os.ReadFile(filepath.Join(ws.Directory, "out"))
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != test.want {
				t.Fatalf("JIDOKA_ISSUE = %q, want %q", got, test.want)
			}
		})
	}
}
