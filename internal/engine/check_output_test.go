package engine_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/ship"
)

func TestAFixRunStartsWithWhatItsCheckPrinted(t *testing.T) {
	printed := forge.CheckOutput{Step: "Run tests", Log: "--- FAIL: TestAdd\n"}
	for name, test := range map[string]struct {
		output forge.CheckOutput
		err    error
		quoted bool
		logged string
	}{
		"read":          {output: printed, quoted: true},
		"partly read":   {output: printed, err: errors.New("no annotations"), quoted: true, logged: "no annotations"},
		"timed out":     {err: context.DeadlineExceeded, logged: "deadline exceeded"},
		"has no output": {err: forge.ErrNoCheckOutput},
	} {
		t.Run(name, func(t *testing.T) {
			e, pull, job := handedOver(t, true, &runnerv1.Ship{Verdict: ship.Accepted, Head: "sha1"})
			log := &bytes.Buffer{}
			e.Log = log
			setStewardRetries(e, 2)
			pull.Checks = []forge.Check{{Name: "lint", State: forge.CheckPass}, {Name: "test", State: forge.CheckFail, Link: "https://ci.example.test/99"}}
			fakeForge(e).CheckOutputFunc = func(ctx context.Context, _ forge.RepoRef, number int, check forge.Check) (forge.CheckOutput, error) {
				if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 20*time.Second {
					t.Error("the read may hold up the fix run")
				}
				if number != 42 || check.Name != "test" || check.Link != "https://ci.example.test/99" {
					t.Errorf("read the output of %+v on #%d", check, number)
				}
				return test.output, test.err
			}
			checkPRs(t, e)

			if got := jobOf(t, e, job.ID); got.State != jobs.Working || got.Retried[jobs.ChecksFailed] != 1 {
				t.Fatalf("job = %+v", got)
			}
			prompt := assignRun(t, e).Prompt
			const block = "```\nAll of the log of the step \"Run tests\":\n--- FAIL: TestAdd\n```\n\nBefore you change any code"
			if strings.Contains(prompt, block) != test.quoted || strings.Contains(prompt, "What the check printed") != test.quoted || !strings.Contains(prompt, "reproducing the failure locally") {
				t.Errorf("prompt = %s", prompt)
			}
			if read := "read the output of check"; strings.Contains(log.String(), read) != (test.logged != "") || !strings.Contains(log.String(), test.logged) {
				t.Errorf("log = %s", log)
			}
		})
	}
}

func TestAFixRunForAConflictReadsNoCheckOutput(t *testing.T) {
	e, pull, job := handedOver(t, true, &runnerv1.Ship{Verdict: ship.Accepted, Head: "sha1"})
	setStewardRetries(e, 2)
	pull.PR.MergeState = forge.MergeConflicting
	fakeForge(e).CheckOutputFunc = func(context.Context, forge.RepoRef, int, forge.Check) (forge.CheckOutput, error) {
		t.Error("a conflict has no check")
		return forge.CheckOutput{}, nil
	}
	checkPRs(t, e)
	if got := jobOf(t, e, job.ID); got.State != jobs.Working {
		t.Fatalf("job = %+v", got)
	}
}
