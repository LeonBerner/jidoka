package ship

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
)

var (
	failedTest = forge.Check{Name: "test", State: forge.CheckFail, Link: "https://github.com/o/r/actions/runs/5/job/1"}
	flaky      = runnerv1.CheckCause{Cause: runnerv1.CauseFlaky, Evidence: "TestDial timed out on a port the base branch also fails to bind now and then."}
)

func TestParseCheckCauseReadsOneValidCause(t *testing.T) {
	got, err := ParseCheckCause([]byte(`{"cause":"flaky","evidence":"  TestDial timed out\n on a busy port. ","paths":["net/dial_test.go"]}`))
	if err != nil || got.Cause != runnerv1.CauseFlaky || got.Evidence != "TestDial timed out on a busy port." || !slices.Equal(got.Paths, []string{"net/dial_test.go"}) {
		t.Fatalf("ParseCheckCause = %+v, %v", got, err)
	}
	for name, body := range map[string]string{
		"an unknown cause":    `{"cause":"weather","evidence":"It rained."}`,
		"no cause":            `{"evidence":"It rained."}`,
		"no evidence":         `{"cause":"flaky","evidence":"  "}`,
		"an unknown field":    `{"cause":"flaky","evidence":"x","merge":true}`,
		"two objects":         `{"cause":"flaky","evidence":"x"}{}`,
		"a path outside":      `{"cause":"flaky","evidence":"x","paths":["../secret_test.go"]}`,
		"an absolute path":    `{"cause":"flaky","evidence":"x","paths":["/etc/passwd"]}`,
		"a path not cleaned":  `{"cause":"flaky","evidence":"x","paths":["a//b_test.go"]}`,
		"evidence too long":   `{"cause":"flaky","evidence":"` + strings.Repeat("x", runnerv1.MaxCauseEvidenceRunes+1) + `"}`,
		"not a JSON object":   `"flaky"`,
		"more than the paths": `{"cause":"flaky","evidence":"x","paths":[` + strings.Repeat(`"a_test.go",`, runnerv1.MaxCausePaths) + `"b_test.go"]}`,
	} {
		if got, err := ParseCheckCause([]byte(body)); err == nil {
			t.Errorf("%s: ParseCheckCause = %+v, want an error", name, got)
		}
	}
}

// A check that an agent called flaky runs again at the same head, with no push.
// The pull request merges only once the new run passes.
func TestAFlakyCheckRunsAgainAndMergesOnlyWhenItPasses(t *testing.T) {
	again := forge.Check{Name: "test", State: forge.CheckPending, Link: "https://github.com/o/r/actions/runs/5/job/2"}
	passedAgain := forge.Check{Name: "test", State: forge.CheckPass, Link: again.Link}
	github := &fakeGitHub{
		views:    []forge.PullRequest{open("sha1", forge.MergeReady)},
		checks:   [][]forge.Check{{failedTest}, {again}, {passedAgain}},
		mergeSHA: "landed",
	}
	watch := RerunFlaky(Watch{Since: start, Head: "sha1"}, failedTest, flaky)
	asked := look(t, github, watch, start.Add(time.Minute))
	if asked.Outcome != Waiting || asked.Watch.Reruns != 1 || !slices.Equal(github.reran, []forge.Check{{Name: "test", Link: failedTest.Link}}) {
		t.Fatalf("first look = %+v, reran %v", asked, github.reran)
	}
	// The forge still shows the old failure for a moment.
	old := look(t, github, asked.Watch, start.Add(2*time.Minute))
	if old.Outcome != Waiting || old.Steward != nil || len(github.merged) != 0 {
		t.Fatalf("a look at the old failure = %+v", old)
	}
	running := look(t, github, old.Watch, start.Add(3*time.Minute))
	if running.Outcome != Waiting || running.Watch.Rerun != nil {
		t.Fatalf("a look at the new run = %+v", running)
	}
	merged := look(t, github, running.Watch, start.Add(4*time.Minute))
	if merged.Outcome != Merged || !slices.Equal(github.merged, []string{"sha1"}) || len(github.reran) != 1 {
		t.Fatalf("a look once the new run passed = %+v, merged %v, reran %v", merged, github.merged, github.reran)
	}
}

func TestACheckThatFailsAgainIsAFailureOfItsOwn(t *testing.T) {
	failedAgain := forge.Check{Name: "test", State: forge.CheckFail, Link: "https://github.com/o/r/actions/runs/5/job/2"}
	github := &fakeGitHub{views: []forge.PullRequest{open("sha1", forge.MergeReady)}, checks: [][]forge.Check{{failedAgain}}}
	watch := RerunFlaky(Watch{Since: start, Head: "sha1"}, failedTest, flaky)
	asked := look(t, github, watch, start.Add(time.Minute))
	got := look(t, github, asked.Watch, start.Add(2*time.Minute))
	if got.Outcome != CheckFailed || got.Steward == nil || got.Steward.Link != failedAgain.Link || len(github.merged) != 0 {
		t.Fatalf("look = %+v, merged %v", got, github.merged)
	}
	if got.Watch.Reruns != 1 || got.Watch.Rerun != nil {
		t.Fatalf("the failed look keeps watch %+v, want one rerun and none waiting", got.Watch)
	}
}

func TestARerunThatNeverStartsLeavesThePullRequestOpen(t *testing.T) {
	github := &fakeGitHub{views: []forge.PullRequest{open("sha1", forge.MergeReady)}, checks: [][]forge.Check{{failedTest}}}
	asked := look(t, github, RerunFlaky(Watch{Since: start, Head: "sha1"}, failedTest, flaky), start)
	got := look(t, github, asked.Watch, start.Add(StartGrace))
	if got.Outcome != LeftOpen || !strings.Contains(got.Message, `check "test" did not start again`) {
		t.Fatalf("look = %+v", got)
	}
}

// What an agent says never runs a test the change wrote again as flaky.
func TestAFailureInATestTheChangeEditsIsNeverFlaky(t *testing.T) {
	diff := "diff --git a/net/dial_test.go b/net/dial_test.go\n--- a/net/dial_test.go\n+++ b/net/dial_test.go\n@@ -1 +1 @@\n-a\n+b\n" +
		"diff --git a/net/dial.go b/net/dial.go\n--- a/net/dial.go\n+++ b/net/dial.go\n@@ -1 +1 @@\n-a\n+b\n"
	for name, setup := range map[string]struct {
		output forge.CheckOutput
		paths  []string
	}{
		"the agent names it":     {paths: []string{"net/dial_test.go"}},
		"the check annotates":    {output: forge.CheckOutput{Annotations: []forge.Annotation{{Path: "net/dial_test.go", Line: 9, Level: forge.AnnotationFailure, Message: "boom"}}}},
		"the log has its path":   {output: forge.CheckOutput{Log: "FAIL net/dial_test.go\n"}},
		"the log names it as Go": {output: forge.CheckOutput{Log: "    dial_test.go:9: timed out\n"}},
	} {
		github := &fakeGitHub{views: []forge.PullRequest{open("sha1", forge.MergeReady)}, checks: [][]forge.Check{{failedTest}}, diff: diff, output: setup.output}
		cause := flaky
		cause.Paths = setup.paths
		got := look(t, github, RerunFlaky(Watch{Since: start, Head: "sha1"}, failedTest, cause), start)
		if got.Outcome != LeftOpen || len(github.reran) != 0 || !strings.Contains(got.Message, "it failed in net/dial_test.go, a test file the change adds or edits") || !strings.Contains(got.Message, "PR Steward said check \"test\" is flaky") {
			t.Errorf("%s: look = %+v, reran %v", name, got, github.reran)
		}
	}
	// A failure in a file the change does not touch may be flaky.
	github := &fakeGitHub{views: []forge.PullRequest{open("sha1", forge.MergeReady)}, checks: [][]forge.Check{{failedTest}}, diff: diff, output: forge.CheckOutput{Log: "    server_test.go:9: timed out\n"}}
	if got := look(t, github, RerunFlaky(Watch{Since: start, Head: "sha1"}, failedTest, flaky), start); got.Outcome != Waiting || len(github.reran) != 1 {
		t.Fatalf("a failure in an untouched test: look = %+v, reran %v", got, github.reran)
	}
}

func TestAHeadRunsChecksAgainAtMostMaxRerunsTimes(t *testing.T) {
	github := &fakeGitHub{views: []forge.PullRequest{open("sha1", forge.MergeReady)}, checks: [][]forge.Check{{failedTest}}}
	watch := RerunFlaky(Watch{Since: start, Head: "sha1", Reruns: MaxReruns}, failedTest, flaky)
	got := look(t, github, watch, start)
	if got.Outcome != LeftOpen || len(github.reran) != 0 || !strings.Contains(got.Message, "checks already ran again 2 times at this head") {
		t.Fatalf("look = %+v, reran %v", got, github.reran)
	}
	cancelled := forge.Check{Name: "test", State: forge.CheckCancelled, Link: failedTest.Link}
	github = &fakeGitHub{views: []forge.PullRequest{open("sha1", forge.MergeReady)}, checks: [][]forge.Check{{cancelled}}}
	if got := look(t, github, Watch{Since: start, Head: "sha1", Reruns: MaxReruns}, start); got.Outcome != CheckFailed || got.Steward == nil || len(github.reran) != 0 {
		t.Fatalf("a cancelled check past the cap: look = %+v, reran %v", got, github.reran)
	}
}

func TestAFlakyCheckTheForgeCannotRunAgainIsLeftForAPerson(t *testing.T) {
	for _, refusal := range []error{forge.ErrCannotRerun, forge.Classify(forge.Permanent, errors.New("Resource not accessible by integration"))} {
		github := &fakeGitHub{views: []forge.PullRequest{open("sha1", forge.MergeReady)}, checks: [][]forge.Check{{failedTest}}, rerunErr: refusal}
		got := look(t, github, RerunFlaky(Watch{Since: start, Head: "sha1"}, failedTest, flaky), start)
		if got.Outcome != LeftOpen || got.Steward != nil || !strings.Contains(got.Message, `check "test" again`) {
			t.Errorf("%v: look = %+v", refusal, got)
		}
	}
	github := &fakeGitHub{views: []forge.PullRequest{open("sha1", forge.MergeReady)}, checks: [][]forge.Check{{failedTest}}, rerunErr: forge.Classify(forge.Transient, errors.New("timeout"))}
	watch := RerunFlaky(Watch{Since: start, Head: "sha1"}, failedTest, flaky)
	if got, err := LookOnce(t.Context(), github, watch, start); err == nil || got.Outcome != Waiting || got.Watch.Rerun == nil || !got.Watch.Rerun.At.IsZero() {
		t.Fatalf("a transient failure: look = %+v, %v; want to ask again", got, err)
	}
}

// A cancelled check runs again before any agent is sent to fix it.
func TestACancelledCheckRunsAgainBeforePRSteward(t *testing.T) {
	cancelled := forge.Check{Name: "test", State: forge.CheckCancelled, Link: failedTest.Link}
	again := forge.Check{Name: "test", State: forge.CheckPass, Link: "https://github.com/o/r/actions/runs/5/job/2"}
	github := &fakeGitHub{views: []forge.PullRequest{open("sha1", forge.MergeReady)}, checks: [][]forge.Check{{cancelled}, {cancelled}, {again}}, mergeSHA: "landed"}
	first := look(t, github, Watch{Since: start, Head: "sha1"}, start)
	if first.Outcome != Waiting || first.Steward != nil || first.Watch.Reruns != 1 || len(github.reran) != 1 {
		t.Fatalf("first look = %+v, reran %v", first, github.reran)
	}
	if second := look(t, github, first.Watch, start.Add(time.Minute)); second.Outcome != Waiting || len(github.reran) != 1 {
		t.Fatalf("a look at the old cancellation = %+v, reran %v", second, github.reran)
	} else if third := look(t, github, second.Watch, start.Add(2*time.Minute)); third.Outcome != Merged {
		t.Fatalf("a look once it passed = %+v", third)
	}
}

// A branch update makes a new head, whose checks may run again afresh.
func TestABranchUpdateStartsTheRerunsAfresh(t *testing.T) {
	github := updatedTo("sha2", []string{"sha1", "base1"})
	got := look(t, github, Watch{Since: start, Head: "sha1", Reruns: MaxReruns}, start)
	if got.Outcome != Waiting || got.Watch.OldHead != "sha1" || got.Watch.Reruns != 0 || got.Watch.Rerun != nil {
		t.Fatalf("the look that updates the branch = %+v", got)
	}
}
