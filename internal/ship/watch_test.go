package ship

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/forge"
)

type fakeGitHub struct {
	views      []forge.PullRequest
	checks     [][]forge.Check
	refuse     []string
	mergeSHA   string
	mergeErr   error
	updateErr  error
	diff       string
	diffErr    error
	diffs      map[string]string
	readErr    error
	readErrs   []error
	merged     []string
	updates    int
	viewCount  int
	checkCount int
	parents    map[string][]string
	base       []string
	output     forge.CheckOutput
	rerunErr   error
	reran      []forge.Check
	required   []forge.RequiredCheck
	requireErr error
}

func (f *fakeGitHub) CheckOutput(context.Context, forge.Check) (forge.CheckOutput, error) {
	if f.output.Empty() {
		return f.output, forge.ErrNoCheckOutput
	}
	return f.output, nil
}

func (f *fakeGitHub) RerunCheck(_ context.Context, check forge.Check) error {
	if f.rerunErr != nil {
		return f.rerunErr
	}
	f.reran = append(f.reran, check)
	return nil
}

func (f *fakeGitHub) Parents(_ context.Context, sha string) ([]string, error) {
	parents, ok := f.parents[sha]
	if !ok {
		return nil, forge.Classify(forge.NotFound, errors.New("no commit "+sha))
	}
	return parents, nil
}

func (f *fakeGitHub) OnBase(_ context.Context, sha string) (bool, error) {
	return slices.Contains(f.base, sha), nil
}

func (f *fakeGitHub) Read(context.Context) (forge.PullRequest, error) {
	if f.readErr != nil {
		return forge.PullRequest{}, f.readErr
	}
	if f.viewCount < len(f.readErrs) && f.readErrs[f.viewCount] != nil {
		err := f.readErrs[f.viewCount]
		f.viewCount++
		return forge.PullRequest{}, err
	}
	pr := f.views[min(f.viewCount, len(f.views)-1)]
	f.viewCount++
	return pr, nil
}

func (*fakeGitHub) UnmetRules(context.Context, forge.Account) ([]string, error) { return nil, nil }

func (f *fakeGitHub) RequiredChecks(context.Context) ([]forge.RequiredCheck, error) {
	return f.required, f.requireErr
}

func (f *fakeGitHub) Checks(context.Context) ([]forge.Check, error) {
	checks := f.checks[min(f.checkCount, len(f.checks)-1)]
	f.checkCount++
	return checks, nil
}

func (f *fakeGitHub) Merge(_ context.Context, head string) (forge.MergeResult, error) {
	attempt := len(f.merged)
	f.merged = append(f.merged, head)
	if f.mergeErr != nil {
		return forge.MergeResult{}, f.mergeErr
	}
	if len(f.refuse) > 0 {
		if answer := f.refuse[min(attempt, len(f.refuse)-1)]; answer != "" {
			return forge.MergeResult{}, errors.New(answer)
		}
	}
	return forge.MergeResult{MergeSHA: f.mergeSHA}, nil
}

func (f *fakeGitHub) DeleteBranch(context.Context) error { return nil }

func (f *fakeGitHub) Name() string { return "GitHub" }

func (f *fakeGitHub) Diff(context.Context) (string, error) {
	if f.viewCount > 0 {
		if diff, ok := f.diffs[f.views[min(f.viewCount, len(f.views))-1].HeadSHA]; ok {
			return diff, f.diffErr
		}
	}
	return f.diff, f.diffErr
}

func (f *fakeGitHub) UpdateBranch(context.Context) error {
	f.updates++
	return f.updateErr
}

func open(head string, mergeState forge.MergeState) forge.PullRequest {
	return forge.PullRequest{Number: 7, URL: "https://github.com/o/r/pull/7", State: forge.PROpen, MergeState: mergeState, HeadSHA: head}
}

var (
	passed  = []forge.Check{{Name: "test", State: forge.CheckPass}, {Name: "lint", State: forge.CheckSkipped}}
	running = []forge.Check{{Name: "test", State: forge.CheckPending}, {Name: "lint", State: forge.CheckPass}}
	start   = time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC)
)

func look(t *testing.T, github *fakeGitHub, watch Watch, now time.Time) Look {
	t.Helper()
	got, err := LookOnce(t.Context(), github, watch, now)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestLookMergesTheCheckedHeadOnceEveryCheckPassed(t *testing.T) {
	github := &fakeGitHub{views: []forge.PullRequest{open("sha1", forge.MergeReady)}, checks: [][]forge.Check{running, passed}, mergeSHA: "landedsha123"}
	watch := Watch{Since: start, Head: "sha1"}
	first := look(t, github, watch, start.Add(time.Minute))
	if first.Outcome != Waiting || len(github.merged) != 0 {
		t.Fatalf("first look = %+v, merged %v", first, github.merged)
	}
	second := look(t, github, first.Watch, start.Add(2*time.Minute))
	if second.Outcome != Merged || second.MergeSHA != "landedsha123" || second.Message != "Merged: https://github.com/o/r/pull/7" || !slices.Equal(github.merged, []string{"sha1"}) {
		t.Fatalf("second look = %+v, merged %v", second, github.merged)
	}
}

func TestLookRunsTheTripwireOnTheForgesDiffBeforeMerging(t *testing.T) {
	workflow := "diff --git a/.github/workflows/ci.yml b/.github/workflows/ci.yml\n--- a/.github/workflows/ci.yml\n+++ b/.github/workflows/ci.yml\n@@ -1 +1 @@\n-on: push\n+on: pull_request\n"
	github := &fakeGitHub{views: []forge.PullRequest{open("sha1", forge.MergeReady)}, checks: [][]forge.Check{passed}, diff: workflow}
	got := look(t, github, Watch{Since: start, Head: "sha1"}, start)
	if got.Outcome != LeftOpen || len(github.merged) != 0 || got.Message != "Left open: Tripwire: modifies workflow file .github/workflows/ci.yml. https://github.com/o/r/pull/7" {
		t.Fatalf("look = %+v, merged %v", got, github.merged)
	}
}

func TestLookLeavesAPullRequestOpenWhenItsDiffCannotBeRead(t *testing.T) {
	github := &fakeGitHub{views: []forge.PullRequest{open("sha1", forge.MergeReady)}, checks: [][]forge.Check{passed}, diffErr: errors.New("diff too large")}
	got := look(t, github, Watch{Since: start, Head: "sha1"}, start)
	if got.Outcome != LeftOpen || len(github.merged) != 0 || !strings.Contains(got.Message, "diff too large") {
		t.Fatalf("look = %+v, merged %v", got, github.merged)
	}
	github.diffErr = forge.Classify(forge.Transient, errors.New("timeout"))
	got, err := LookOnce(t.Context(), github, Watch{Since: start, Head: "sha1"}, start)
	if err == nil || got.Outcome != Waiting || len(github.merged) != 0 {
		t.Fatalf("look = %+v, err %v, merged %v", got, err, github.merged)
	}
}

func TestLookFailsOnAFailedCheckEvenWhenTheChangeStaysOpen(t *testing.T) {
	for _, hold := range []string{"", "auto-merge is off"} {
		github := &fakeGitHub{views: []forge.PullRequest{open("sha1", forge.MergeReady)}, checks: [][]forge.Check{{{Name: "lint", State: forge.CheckPass}, {Name: "test", State: forge.CheckFail, Link: "https://ci/2"}}}}
		got := look(t, github, Watch{Hold: hold, Since: start}, start)
		if got.Outcome != CheckFailed || got.Message != `Left open: check "test" failed: https://ci/2. https://github.com/o/r/pull/7` || len(github.merged) != 0 {
			t.Fatalf("hold %q: look = %+v, merged %v", hold, got, github.merged)
		}
	}
	cancelled := &fakeGitHub{views: []forge.PullRequest{open("sha1", forge.MergeReady)}, checks: [][]forge.Check{{{Name: "test", State: forge.CheckCancelled}}}, rerunErr: forge.ErrCannotRerun}
	if got := look(t, cancelled, Watch{Since: start, Head: "sha1"}, start); got.Outcome != CheckFailed {
		t.Fatalf("a cancelled check: %+v", got)
	}
}

func TestLookLeavesAHeldPullRequestOpenOnceChecksPass(t *testing.T) {
	github := &fakeGitHub{views: []forge.PullRequest{open("sha1", forge.MergeReady)}, checks: [][]forge.Check{passed}}
	got := look(t, github, Watch{Hold: "auto-merge is off", Since: start}, start)
	if got.Outcome != LeftOpen || got.Message != "" || len(github.merged) != 0 {
		t.Fatalf("look = %+v, merged %v", got, github.merged)
	}
}

func TestLookWaitsForChecksToStartThenGoesOnWithoutAny(t *testing.T) {
	github := &fakeGitHub{views: []forge.PullRequest{open("sha1", forge.MergeReady)}, checks: [][]forge.Check{nil}}
	if got := look(t, github, Watch{Since: start, Head: "sha1"}, start.Add(StartGrace-time.Second)); got.Outcome != Waiting || len(github.merged) != 0 {
		t.Fatalf("early look = %+v", got)
	}
	if got := look(t, github, Watch{Since: start, Head: "sha1"}, start.Add(StartGrace)); got.Outcome != Merged {
		t.Fatalf("late look = %+v", got)
	}
}

func TestLookUpdatesABranchThatFellBehindAndMergesItsNewHead(t *testing.T) {
	github := &fakeGitHub{
		views:   []forge.PullRequest{open("sha1", forge.MergeBehind), open("sha1", forge.MergeReady), open("sha2", forge.MergeReady)},
		checks:  [][]forge.Check{passed, {{Name: "lint", State: forge.CheckPass}}, running, passed},
		parents: map[string][]string{"sha2": {"sha1", "base1"}},
		base:    []string{"base1"},
	}
	now := start
	got := look(t, github, Watch{Since: start, Head: "sha1"}, now)
	if got.Outcome != Waiting || github.updates != 1 || got.Watch.OldHead != "sha1" || got.Watch.Head != "sha1" || got.Watch.Updates != 1 || !slices.Equal(got.Watch.Seen, []string{"test", "lint"}) {
		t.Fatalf("first look = %+v, updates %d", got, github.updates)
	}
	now = now.Add(time.Minute)
	if got = look(t, github, got.Watch, now); got.Outcome != Waiting || github.checkCount != 1 {
		t.Fatalf("look at the old head = %+v", got)
	}
	for range 2 {
		now = now.Add(time.Minute)
		if got = look(t, github, got.Watch, now); got.Outcome != Waiting || len(github.merged) != 0 {
			t.Fatalf("look at the new head = %+v", got)
		}
	}
	if got.Watch.Head != "sha2" {
		t.Fatalf("the updated head was not kept: %+v", got.Watch)
	}
	now = now.Add(time.Minute)
	if got = look(t, github, got.Watch, now); got.Outcome != Merged || !slices.Equal(github.merged, []string{"sha2"}) {
		t.Fatalf("last look = %+v, merged %v", got, github.merged)
	}
}

func TestLookAdoptsOnlyTheMergeABranchUpdateMade(t *testing.T) {
	for name, parents := range map[string][]string{
		"a commit on top of the update":                  {"sha2"},
		"a merge of another branch":                      {"sha1", "other"},
		"a merge of the base into another":               {"sha0", "base1"},
		"a merge of the old head and the base, and more": {"sha1", "base1", "other"},
	} {
		github := updatedTo("sha3", parents)
		got := look(t, github, updated(t, github), start.Add(time.Minute))
		if got.Outcome != LeftOpen || got.Message != "Left open: the branch has commits pushed after Jidoka updated it. https://github.com/o/r/pull/7" || len(github.merged) != 0 {
			t.Fatalf("%s: look = %+v, merged %v", name, got, github.merged)
		}
	}
	github := updatedTo("sha3", []string{"base1", "sha1"})
	if got := look(t, github, updated(t, github), start.Add(time.Minute)); got.Outcome != Merged || !slices.Equal(github.merged, []string{"sha3"}) {
		t.Fatalf("the update's own merge: look = %+v, merged %v", got, github.merged)
	}
}

func updatedTo(head string, parents []string) *fakeGitHub {
	return &fakeGitHub{
		views:   []forge.PullRequest{open("sha1", forge.MergeBehind), open(head, forge.MergeReady)},
		checks:  [][]forge.Check{passed},
		parents: map[string][]string{head: parents},
		base:    []string{"base1"},
	}
}

func updated(t *testing.T, github *fakeGitHub) Watch {
	t.Helper()
	got := look(t, github, Watch{Since: start, Head: "sha1"}, start)
	if got.Outcome != Waiting || got.Watch.OldHead != "sha1" || github.updates != 1 {
		t.Fatalf("the look that updates the branch = %+v, updates %d", got, github.updates)
	}
	return got.Watch
}

// The pull request's diff before a branch update. It has two hunks in main.go,
// a renamed file, a file whose unchanged last line has no newline, and a
// binary file.
const diffBeforeUpdate = `diff --git a/main.go b/main.go
index 1111111..2222222 100644
--- a/main.go
+++ b/main.go
@@ -10,7 +10,8 @@ func main() {
 a := 1
 b := 2
 c := 3
-fmt.Println(a)
+fmt.Println(a, b)
+fmt.Println(c)
 d := 4
 e := 5
 f := 6
@@ -40,6 +41,7 @@ func helper() {
 x := 1
 y := 2
 z := 3
+return
 u := 4
 v := 5
 w := 6
diff --git a/old.go b/new.go
similarity index 90%
rename from old.go
rename to new.go
index 3333333..4444444 100644
--- a/old.go
+++ b/new.go
@@ -1,3 +1,3 @@
 package x
-var a = 1
+var a = 2
 func f() {}
diff --git a/notes.txt b/notes.txt
index 5555555..6666666 100644
--- a/notes.txt
+++ b/notes.txt
@@ -1,2 +1,3 @@
+zero
 one
 two
\ No newline at end of file
diff --git a/logo.png b/logo.png
index 7777777..8888888 100644
Binary files a/logo.png and b/logo.png differ
`

// The same edits once the update merged a base that changed lines near them:
// other line numbers, unchanged lines, blob ids and rename similarity.
const diffAfterUpdate = `diff --git a/main.go b/main.go
index 9999999..aaaaaaa 100644
--- a/main.go
+++ b/main.go
@@ -15,7 +15,8 @@ func main() {
 a := 10
 b := 2
 c := 3
-fmt.Println(a)
+fmt.Println(a, b)
+fmt.Println(c)
 d := 4
 e := 5
 f := 6
@@ -48,6 +49,7 @@ func helper(name string) {
 x := 1
 y := 2
 z := 3
+return
 u := 4
 v := 5
 w := 60
diff --git a/old.go b/new.go
similarity index 85%
rename from old.go
rename to new.go
index bbbbbbb..ccccccc 100644
--- a/old.go
+++ b/new.go
@@ -1,3 +1,3 @@
 package x
-var a = 1
+var a = 2
 func f() {}
diff --git a/notes.txt b/notes.txt
index ddddddd..eeeeeee 100644
--- a/notes.txt
+++ b/notes.txt
@@ -1,2 +1,3 @@
+zero
 one
 two
diff --git a/logo.png b/logo.png
index 7777777..8888888 100644
Binary files a/logo.png and b/logo.png differ
`

func TestLookAdoptsABranchUpdateOnlyWhenThePullRequestsDiffIsUnchanged(t *testing.T) {
	edit := func(replacements ...string) string {
		return strings.NewReplacer(replacements...).Replace(diffAfterUpdate)
	}
	for _, tc := range []struct {
		name    string
		after   string
		adopted bool
	}{
		{"the same edits at other lines", diffAfterUpdate, true},
		{"an added line more", edit("@@ -15,7 +15,8 @@", "@@ -15,7 +15,9 @@", "+fmt.Println(c)\n", "+fmt.Println(c)\n+fmt.Println(d)\n"), false},
		{"a removed line fewer", edit("@@ -15,7 +15,8 @@", "@@ -15,6 +15,8 @@", "-fmt.Println(a)\n", ""), false},
		{"an added line moved past an unchanged one", edit("+fmt.Println(c)\n d := 4\n", " d := 4\n+fmt.Println(c)\n"), false},
		{"an added line that ends in CRLF", edit("+return\n", "+return\r\n"), false},
		{"a binary file with other contents", edit("index 7777777..8888888", "index 7777777..fffffff"), false},
		{"a mode change", edit("diff --git a/main.go b/main.go\n", "diff --git a/main.go b/main.go\nold mode 100644\nnew mode 100755\n"), false},
		{"a file more", diffAfterUpdate + "diff --git a/extra.go b/extra.go\nnew file mode 100644\nindex 0000000..1234567\n--- /dev/null\n+++ b/extra.go\n@@ -0,0 +1 @@\n+package x\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			github := updatedTo("sha2", []string{"sha1", "base1"})
			github.diffs = map[string]string{"sha1": diffBeforeUpdate, "sha2": tc.after}
			got := look(t, github, updated(t, github), start.Add(time.Minute))
			if tc.adopted {
				if got.Outcome != Merged || !slices.Equal(github.merged, []string{"sha2"}) {
					t.Fatalf("look = %+v, merged %v", got, github.merged)
				}
				return
			}
			if got.Outcome != LeftOpen || got.Steward != nil || got.Message != "Left open: the pull request's diff changed after Jidoka updated the branch. https://github.com/o/r/pull/7" || len(github.merged) != 0 {
				t.Fatalf("look = %+v, merged %v", got, github.merged)
			}
		})
	}
}

func TestLookDoesNotAdoptABranchUpdateWhoseDiffCannotBeRead(t *testing.T) {
	github := updatedTo("sha2", []string{"sha1", "base1"})
	watch := updated(t, github)
	github.diffErr = forge.Classify(forge.Transient, errors.New("timeout"))
	got, err := LookOnce(t.Context(), github, watch, start.Add(time.Minute))
	if err == nil || got.Outcome != Waiting || got.Watch.OldHead != "sha1" || got.Watch.Head != "sha1" {
		t.Fatalf("look = %+v, err %v", got, err)
	}
	github.diffErr = errors.New("diff too large")
	got = look(t, github, got.Watch, start.Add(2*time.Minute))
	if got.Outcome != LeftOpen || len(github.merged) != 0 || !strings.Contains(got.Message, "diff too large") {
		t.Fatalf("look = %+v, merged %v", got, github.merged)
	}
}

func TestLookLeavesItOpenWhenTheHeadDoesNotMoveAfterAnUpdate(t *testing.T) {
	github := &fakeGitHub{views: []forge.PullRequest{open("sha1", forge.MergeReady)}, checks: [][]forge.Check{passed}}
	watch := Watch{Since: start, OldHead: "sha1", Seen: []string{"test"}, Updates: 1}
	if got := look(t, github, watch, start.Add(time.Minute)); got.Outcome != Waiting {
		t.Fatalf("early look = %+v", got)
	}
	got := look(t, github, watch, start.Add(StartGrace))
	if got.Outcome != LeftOpen || got.Message != "Left open: the pull request did not move to the updated branch. https://github.com/o/r/pull/7" || len(github.merged) != 0 {
		t.Fatalf("look = %+v", got)
	}
}

func TestLookLeavesItOpenWhenACheckDoesNotComeBackAfterAnUpdate(t *testing.T) {
	github := &fakeGitHub{views: []forge.PullRequest{open("sha2", forge.MergeReady)}, checks: [][]forge.Check{{{Name: "lint", State: forge.CheckPass}}}}
	watch := Watch{Since: start, Seen: []string{"test", "lint"}, Updates: 1}
	if got := look(t, github, watch, start.Add(time.Minute)); got.Outcome != Waiting {
		t.Fatalf("early look = %+v", got)
	}
	got := look(t, github, watch, start.Add(StartGrace))
	if got.Outcome != LeftOpen || !strings.Contains(got.Message, `the checks "test" did not start on the updated branch`) || len(github.merged) != 0 {
		t.Fatalf("look = %+v", got)
	}
}

func TestLookWaitsForARequiredCheckThatHasNotRunAndThenLeavesItOpen(t *testing.T) {
	for _, test := range []struct {
		name   string
		checks []forge.Check
	}{
		{"with other checks", []forge.Check{{Name: "lint", State: forge.CheckPass}}},
		{"with no check at all", []forge.Check{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			github := &fakeGitHub{views: []forge.PullRequest{open("sha1", forge.MergeReady)}, checks: [][]forge.Check{test.checks}, required: []forge.RequiredCheck{{Name: "build"}, {Name: "lint"}}}
			watch := Watch{Since: start, Head: "sha1"}
			if got := look(t, github, watch, start.Add(time.Minute)); got.Outcome != Waiting {
				t.Fatalf("early look = %+v", got)
			}
			got := look(t, github, watch, start.Add(StartGrace))
			if got.Outcome != LeftOpen || !strings.Contains(got.Message, `the required checks "build"`) || len(github.merged) != 0 {
				t.Fatalf("look = %+v, merged %v", got, github.merged)
			}
		})
	}
}

func TestLookMergesOnceTheRequiredChecksRan(t *testing.T) {
	ran := []forge.Check{{Name: "build", State: forge.CheckPass}}
	github := &fakeGitHub{views: []forge.PullRequest{open("sha1", forge.MergeReady)}, checks: [][]forge.Check{ran}, required: []forge.RequiredCheck{{Name: "build"}}, mergeSHA: "m1"}
	if got := look(t, github, Watch{Since: start, Head: "sha1"}, start.Add(time.Minute)); got.Outcome != Merged {
		t.Fatalf("look = %+v", got)
	}
}

func TestLookWaitsWhenTheRequiredChecksCannotBeRead(t *testing.T) {
	github := &fakeGitHub{views: []forge.PullRequest{open("sha1", forge.MergeReady)}, checks: [][]forge.Check{passed}, requireErr: forge.Classify(forge.Transient, errors.New("bad gateway"))}
	got, err := LookOnce(t.Context(), github, Watch{Since: start, Head: "sha1"}, start.Add(StartGrace))
	if err == nil || got.Outcome != Waiting || len(github.merged) != 0 {
		t.Fatalf("look = %+v, err %v, merged %v", got, err, github.merged)
	}
}

func TestLookWaitsForDependentAggregatorCheckWhileUpstreamChecksRunPastStartGrace(t *testing.T) {
	// Upstream checks run longer than StartGrace (such as 4 minutes) before the
	// dependent "check" aggregator job registers. LookOnce must keep waiting
	// while upstream checks are pending and only start the missing-check grace
	// window once pending checks finish.
	github := &fakeGitHub{
		views: []forge.PullRequest{open("sha2", forge.MergeReady)},
		checks: [][]forge.Check{
			{{Name: "Linux checks", State: forge.CheckPending}, {Name: "macOS checks", State: forge.CheckPass}},
			{{Name: "Linux checks", State: forge.CheckPending}, {Name: "macOS checks", State: forge.CheckPass}},
			{{Name: "Linux checks", State: forge.CheckPass}, {Name: "macOS checks", State: forge.CheckPass}},
			{{Name: "Linux checks", State: forge.CheckPass}, {Name: "macOS checks", State: forge.CheckPass}, {Name: "check", State: forge.CheckPass}},
		},
	}
	watch := Watch{Since: start, Seen: []string{"Linux checks", "macOS checks", "check"}, Head: "sha2", Updates: 1}

	t1 := start.Add(3 * time.Minute)
	got := look(t, github, watch, t1)
	if got.Outcome != Waiting || !got.Watch.Since.Equal(t1) || len(github.merged) != 0 {
		t.Fatalf("look at 3m = %+v, want Waiting with Since=%v", got, t1)
	}
	t2 := start.Add(4 * time.Minute)
	got = look(t, github, got.Watch, t2)
	if got.Outcome != Waiting || !got.Watch.Since.Equal(t2) || len(github.merged) != 0 {
		t.Fatalf("look at 4m = %+v, want Waiting with Since=%v", got, t2)
	}

	t3 := start.Add(5 * time.Minute)
	got = look(t, github, got.Watch, t3)
	if got.Outcome != Waiting || len(github.merged) != 0 {
		t.Fatalf("look at 5m = %+v, want Waiting", got)
	}

	t4 := start.Add(5*time.Minute + 10*time.Second)
	got = look(t, github, got.Watch, t4)
	if got.Outcome != Merged || !slices.Equal(github.merged, []string{"sha2"}) {
		t.Fatalf("look at 5m10s = %+v, merged %v", got, github.merged)
	}
}

func TestLookStillFailsIfMissingCheckNeverStartsAfterUpstreamChecksFinish(t *testing.T) {
	github := &fakeGitHub{
		views: []forge.PullRequest{open("sha2", forge.MergeReady)},
		checks: [][]forge.Check{
			{{Name: "Linux checks", State: forge.CheckPending}},
			{{Name: "Linux checks", State: forge.CheckPass}},
			{{Name: "Linux checks", State: forge.CheckPass}},
		},
	}
	watch := Watch{Since: start, Seen: []string{"Linux checks", "check"}, Head: "sha2", Updates: 1}

	t1 := start.Add(4 * time.Minute)
	got := look(t, github, watch, t1)
	if got.Outcome != Waiting || !got.Watch.Since.Equal(t1) {
		t.Fatalf("look at 4m = %+v", got)
	}
	t2 := start.Add(5 * time.Minute)
	got = look(t, github, got.Watch, t2)
	if got.Outcome != Waiting {
		t.Fatalf("look at 5m = %+v, want Waiting", got)
	}
	t3 := t1.Add(StartGrace)
	got = look(t, github, got.Watch, t3)
	if got.Outcome != LeftOpen || !strings.Contains(got.Message, `the checks "check" did not start on the updated branch`) || len(github.merged) != 0 {
		t.Fatalf("look at grace expiry = %+v", got)
	}
}

func TestLookLeavesItOpenWhenGitHubRefusesTheMerge(t *testing.T) {
	github := &fakeGitHub{views: []forge.PullRequest{open("sha1", forge.MergeReady)}, checks: [][]forge.Check{passed}, refuse: []string{"Required review is missing"}}
	got := look(t, github, Watch{Since: start, Head: "sha1"}, start)
	if got.Outcome != LeftOpen || got.Message != "Left open: GitHub refused the merge: Required review is missing. https://github.com/o/r/pull/7" {
		t.Fatalf("look = %+v", got)
	}
}

func TestLookUpdatesTheBranchWhenAnotherMergeLandsFirst(t *testing.T) {
	github := &fakeGitHub{views: []forge.PullRequest{open("sha1", forge.MergeReady), open("sha1", forge.MergeBehind)}, checks: [][]forge.Check{passed}, refuse: []string{"Base branch was modified"}}
	got := look(t, github, Watch{Since: start, Head: "sha1"}, start)
	if got.Outcome != Waiting || github.updates != 1 || got.Watch.OldHead != "sha1" {
		t.Fatalf("look = %+v, updates %d", got, github.updates)
	}
}

func TestLookGivesUpWhenTheBranchKeepsFallingBehind(t *testing.T) {
	github := &fakeGitHub{views: []forge.PullRequest{open("sha4", forge.MergeBehind)}, checks: [][]forge.Check{passed}}
	got := look(t, github, Watch{Since: start, Seen: []string{"test", "lint"}, Updates: 3}, start)
	if got.Outcome != LeftOpen || !strings.Contains(got.Message, "fell behind the base branch three times") || github.updates != 0 {
		t.Fatalf("look = %+v, updates %d", got, github.updates)
	}
	custom := look(t, github, Watch{Since: start, Seen: []string{"test", "lint"}, Updates: 3, BaseBranch: "release/1.2"}, start)
	if custom.Outcome != LeftOpen || !strings.Contains(custom.Message, `fell behind base branch "release/1.2" three times`) || github.updates != 0 {
		t.Fatalf("custom look = %+v, updates %d", custom, github.updates)
	}
}

func TestLookLeavesItOpenWhenTheBranchCannotBeUpdated(t *testing.T) {
	github := &fakeGitHub{views: []forge.PullRequest{open("sha1", forge.MergeBehind)}, checks: [][]forge.Check{passed}, updateErr: forge.Classify(forge.Conflict, errors.New("merge conflict between base and head"))}
	got := look(t, github, Watch{Since: start, Head: "sha1"}, start)
	if got.Outcome != LeftOpen || !strings.Contains(got.Message, "GitHub could not update the branch: merge conflict") {
		t.Fatalf("look = %+v", got)
	}
}

func TestLookLeavesAPullRequestAPersonSettledToTheWatcher(t *testing.T) {
	merged := open("sha1", forge.MergeReady)
	merged.State = forge.PRMerged
	github := &fakeGitHub{views: []forge.PullRequest{merged}, checks: [][]forge.Check{passed}}
	if got := look(t, github, Watch{Since: start, Head: "sha1"}, start); got.Outcome != Settled || github.checkCount != 0 {
		t.Fatalf("look = %+v", got)
	}
}

func TestLookReturnsAReadErrorSoTheWatcherBacksOff(t *testing.T) {
	github := &fakeGitHub{readErr: errors.New("rate limit")}
	if _, err := LookOnce(t.Context(), github, Watch{Since: start, Head: "sha1"}, start); err == nil {
		t.Fatal("no error")
	}
}

func TestLookLeavesItOpenWhenACommitIsPushedAfterTheReview(t *testing.T) {
	github := &fakeGitHub{views: []forge.PullRequest{open("sha1", forge.MergeReady), open("sha9", forge.MergeReady)}, checks: [][]forge.Check{running, passed}}
	first := look(t, github, Watch{Since: start, Head: "sha1"}, start)
	if first.Outcome != Waiting {
		t.Fatalf("first look = %+v", first)
	}
	got := look(t, github, first.Watch, start.Add(time.Minute))
	if got.Outcome != LeftOpen || got.Message != "Left open: the branch has commits pushed after the review. https://github.com/o/r/pull/7" || len(github.merged) != 0 {
		t.Fatalf("look = %+v, merged %v", got, github.merged)
	}
}

func TestLookDoesNotUpdateABranchWithACommitPushedAfterTheReview(t *testing.T) {
	github := &fakeGitHub{views: []forge.PullRequest{open("sha1", forge.MergeReady), open("sha9", forge.MergeBehind)}, checks: [][]forge.Check{passed}, refuse: []string{"Head branch was modified"}}
	got := look(t, github, Watch{Since: start, Head: "sha1"}, start)
	if got.Outcome != LeftOpen || !strings.Contains(got.Message, "commits pushed after the review") || github.updates != 0 || !slices.Equal(github.merged, []string{"sha1"}) {
		t.Fatalf("look = %+v, updates %d, merged %v", got, github.updates, github.merged)
	}
}

func TestLookReturnsTransientMergeErrorsForRetry(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"transient wrapper", forge.Classify(forge.Transient, errors.New("gh merge pull request failed (timeout): signal: killed"))},
		{"context deadline", context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			github := &fakeGitHub{views: []forge.PullRequest{open("sha1", forge.MergeReady)}, checks: [][]forge.Check{passed}, mergeErr: tc.err}
			got, err := LookOnce(t.Context(), github, Watch{Since: start, Head: "sha1"}, start)
			if err == nil {
				t.Fatalf("LookOnce returned outcome %+v with nil error, want transient error", got)
			}
			if !errors.Is(err, tc.err) {
				t.Fatalf("err = %v, want %v", err, tc.err)
			}
			if github.viewCount != 1 {
				t.Fatalf("viewCount = %d, want 1 (should not re-read PR as a refusal)", github.viewCount)
			}
		})
	}
}

func TestLookAfterAMergeWithNoAnswerReturnsMerged(t *testing.T) {
	lost := forge.Classify(forge.Transient, errors.New("gh merge pull request failed (timeout): signal: killed"))
	github := &fakeGitHub{views: []forge.PullRequest{open("sha1", forge.MergeReady)}, checks: [][]forge.Check{passed}, mergeErr: lost}
	first, err := LookOnce(t.Context(), github, Watch{Since: start, Head: "sha1"}, start)
	if !errors.Is(err, lost) || first.Outcome != Waiting || first.Watch.MergeSent != "sha1" {
		t.Fatalf("LookOnce = (%+v, %v), want Waiting with MergeSent sha1 and the error", first, err)
	}
	merged := func(head string) forge.PullRequest {
		pr := open(head, forge.MergeReady)
		pr.State, pr.MergeSHA = forge.PRMerged, "merge1"
		return pr
	}
	for _, tc := range []struct {
		name  string
		watch Watch
		view  forge.PullRequest
		want  Look
	}{
		{"merged at the head Jidoka sent", first.Watch, merged("sha1"), Look{Outcome: Merged, MergeSHA: "merge1", Message: "Merged: https://github.com/o/r/pull/7", Log: "merged"}},
		{"merged at another head", first.Watch, merged("sha2"), Look{Outcome: Settled}},
		{"merged with no merge sent", Watch{Since: start, Head: "sha1"}, merged("sha1"), Look{Outcome: Settled}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			github := &fakeGitHub{views: []forge.PullRequest{tc.view}}
			got := look(t, github, tc.watch, start.Add(time.Minute))
			if got.Outcome != tc.want.Outcome || got.MergeSHA != tc.want.MergeSHA || got.Message != tc.want.Message || got.Log != tc.want.Log {
				t.Fatalf("look = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestLookReturnsTransientUpdateBranchErrorsForRetry(t *testing.T) {
	want := forge.Classify(forge.Transient, errors.New("gh update branch failed (timeout): signal: killed"))
	github := &fakeGitHub{views: []forge.PullRequest{open("sha1", forge.MergeBehind)}, checks: [][]forge.Check{passed}, updateErr: want}
	got, err := LookOnce(t.Context(), github, Watch{Since: start, Head: "sha1"}, start)
	if !errors.Is(err, want) {
		t.Fatalf("LookOnce = (%+v, %v), want error %v", got, err, want)
	}
}

func TestLookPreservesNormalizedWatchAcrossTransientMergeError(t *testing.T) {
	want := forge.Classify(forge.Transient, errors.New("gh merge pull request failed (timeout): signal: killed"))
	github := updatedTo("sha2", []string{"sha1", "base1"})
	watch := updated(t, github)
	github.mergeErr = want
	got, err := LookOnce(t.Context(), github, watch, start.Add(time.Minute))
	if !errors.Is(err, want) {
		t.Fatalf("err = %v, want %v", err, want)
	}
	if got.Outcome != Waiting || got.Watch.OldHead != "" || got.Watch.Head != "sha2" {
		t.Fatalf("got = %+v, want Waiting with OldHead cleared and Head=sha2", got)
	}
}

func TestLookReportsStewardReasonForFailedCheckAndConflicts(t *testing.T) {
	t.Run("failed check sets StewardCheckFailed", func(t *testing.T) {
		github := &fakeGitHub{
			views:  []forge.PullRequest{open("sha1", forge.MergeReady)},
			checks: [][]forge.Check{{{Name: "Linux checks", State: forge.CheckFail, Link: "https://ci/9"}}},
		}
		got := look(t, github, Watch{Since: start, Head: "sha1"}, start)
		if got.Outcome != CheckFailed || got.Steward == nil {
			t.Fatalf("got = %+v", got)
		}
		if got.Steward.Reason != StewardCheckFailed || got.Steward.Check != "Linux checks" || got.Steward.Link != "https://ci/9" || got.Steward.PRURL != "https://github.com/o/r/pull/7" {
			t.Fatalf("steward = %+v", got.Steward)
		}
	})

	t.Run("DIRTY merge state sets StewardMergeConflict immediately", func(t *testing.T) {
		github := &fakeGitHub{
			views:  []forge.PullRequest{open("sha1", forge.MergeConflicting)},
			checks: [][]forge.Check{running},
		}
		got := look(t, github, Watch{Since: start, Head: "sha1"}, start)
		if got.Outcome != LeftOpen || got.Steward == nil {
			t.Fatalf("got = %+v", got)
		}
		if got.Steward.Reason != StewardMergeConflict || got.Steward.PRURL != "https://github.com/o/r/pull/7" || github.checkCount != 0 {
			t.Fatalf("steward = %+v, checkCount = %d", got.Steward, github.checkCount)
		}
	})

	t.Run("DIRTY discovered after merge refusal sets StewardMergeConflict", func(t *testing.T) {
		github := &fakeGitHub{
			views:  []forge.PullRequest{open("sha1", forge.MergeReady), open("sha1", forge.MergeConflicting)},
			checks: [][]forge.Check{passed},
			refuse: []string{"Pull request is not mergeable"},
		}
		got := look(t, github, Watch{Since: start, Head: "sha1"}, start)
		if got.Outcome != LeftOpen || got.Steward == nil || got.Steward.Reason != StewardMergeConflict {
			t.Fatalf("got = %+v", got)
		}
	})

	t.Run("UpdateBranch conflict error sets StewardMergeConflict", func(t *testing.T) {
		github := &fakeGitHub{
			views:     []forge.PullRequest{open("sha1", forge.MergeBehind)},
			checks:    [][]forge.Check{passed},
			updateErr: forge.Classify(forge.Conflict, errors.New("merge conflict between base and head")),
		}
		got := look(t, github, Watch{Since: start, Head: "sha1"}, start)
		if got.Outcome != LeftOpen || got.Steward == nil || got.Steward.Reason != StewardMergeConflict || !strings.Contains(got.Steward.Detail, "merge conflict") {
			t.Fatalf("got = %+v", got)
		}
	})

	t.Run("UpdateBranch non-conflict error does not trigger Steward", func(t *testing.T) {
		github := &fakeGitHub{
			views:     []forge.PullRequest{open("sha1", forge.MergeBehind)},
			checks:    [][]forge.Check{passed},
			updateErr: errors.New("Resource not accessible by integration"),
		}
		got := look(t, github, Watch{Since: start, Head: "sha1"}, start)
		if got.Outcome != LeftOpen || got.Steward != nil {
			t.Fatalf("got = %+v", got)
		}
	})
}

func TestLookNeverStewardsHumanCommitsOrNonConflictHolds(t *testing.T) {
	t.Run("human push on DIRTY branch leaves open without Steward", func(t *testing.T) {
		github := &fakeGitHub{
			views:  []forge.PullRequest{open("sha9", forge.MergeConflicting)},
			checks: [][]forge.Check{{{Name: "test", State: forge.CheckFail}}},
		}
		got := look(t, github, Watch{Since: start, Head: "sha1"}, start)
		if got.Outcome != LeftOpen || got.Steward != nil || !strings.Contains(got.Message, "commits pushed after the review") {
			t.Fatalf("got = %+v", got)
		}
	})

	t.Run("human push raced with UpdateBranch conflict leaves open without Steward", func(t *testing.T) {
		github := &fakeGitHub{
			views:     []forge.PullRequest{open("sha1", forge.MergeBehind), open("sha9", forge.MergeConflicting)},
			checks:    [][]forge.Check{passed},
			updateErr: forge.Classify(forge.Conflict, errors.New("merge conflict between base and head")),
		}
		got := look(t, github, Watch{Since: start, Head: "sha1"}, start)
		if got.Outcome != LeftOpen || got.Steward != nil || !strings.Contains(got.Message, "commits pushed after the review") {
			t.Fatalf("got = %+v", got)
		}
	})

	t.Run("missing required human review does not trigger Steward", func(t *testing.T) {
		github := &fakeGitHub{
			views:  []forge.PullRequest{open("sha1", forge.MergeReady)},
			checks: [][]forge.Check{passed},
			refuse: []string{"Required review is missing"},
		}
		got := look(t, github, Watch{Since: start, Head: "sha1"}, start)
		if got.Outcome != LeftOpen || got.Steward != nil {
			t.Fatalf("got = %+v", got)
		}
	})

	t.Run("auto-merge off hold does not trigger Steward", func(t *testing.T) {
		github := &fakeGitHub{
			views:  []forge.PullRequest{open("sha1", forge.MergeReady)},
			checks: [][]forge.Check{passed},
		}
		got := look(t, github, Watch{Hold: "auto-merge is off", Since: start, Head: "sha1"}, start)
		if got.Outcome != LeftOpen || got.Steward != nil {
			t.Fatalf("got = %+v", got)
		}
	})

	t.Run("UpdateBranch conflict re-read error returns Waiting without Steward", func(t *testing.T) {
		wantErr := errors.New("temporary GitHub API error")
		github := &fakeGitHub{
			views:     []forge.PullRequest{open("sha1", forge.MergeBehind)},
			readErrs:  []error{nil, wantErr},
			checks:    [][]forge.Check{passed},
			updateErr: forge.Classify(forge.Conflict, errors.New("merge conflict between base and head")),
		}
		got, err := LookOnce(t.Context(), github, Watch{Since: start, Head: "sha1"}, start)
		if !errors.Is(err, wantErr) {
			t.Fatalf("err = %v, want %v", err, wantErr)
		}
		if got.Outcome != Waiting || got.Steward != nil || got.Watch.Head != "sha1" {
			t.Fatalf("got = %+v, want Waiting without Steward", got)
		}
	})

	t.Run("closed PR returns Settled without Steward", func(t *testing.T) {
		closed := open("sha1", forge.MergeConflicting)
		closed.State = forge.PRClosed
		github := &fakeGitHub{views: []forge.PullRequest{closed}, checks: [][]forge.Check{{{Name: "test", State: forge.CheckFail}}}}
		got := look(t, github, Watch{Since: start, Head: "sha1"}, start)
		if got.Outcome != Settled || got.Steward != nil {
			t.Fatalf("got = %+v", got)
		}
	})
}

func TestLookWaitsOnUnknownMergeStateThenMerges(t *testing.T) {
	// Even when CI took longer than StartGrace, a look that meets UNKNOWN after
	// checks pass must wait for GitHub to finish computing mergeability. It must
	// not call Merge at once or time out on Watch.Since.
	github := &fakeGitHub{
		views:    []forge.PullRequest{open("sha1", forge.MergeUnknown), open("sha1", forge.MergeUnknown), open("sha1", forge.MergeReady)},
		checks:   [][]forge.Check{passed},
		mergeSHA: "mergedsha",
	}
	watch := Watch{Since: start, Head: "sha1"}

	t1 := start.Add(10 * time.Minute)
	first := look(t, github, watch, t1)
	if first.Outcome != Waiting || len(github.merged) != 0 || !first.Watch.UnknownSince.Equal(t1) {
		t.Fatalf("first look = %+v, merged %v", first, github.merged)
	}
	raw, err := json.Marshal(first.Watch)
	if err != nil {
		t.Fatal(err)
	}
	var roundTripped Watch
	if err := json.Unmarshal(raw, &roundTripped); err != nil {
		t.Fatal(err)
	}
	if !roundTripped.UnknownSince.Equal(t1) {
		t.Fatalf("round-tripped UnknownSince = %v, want %v", roundTripped.UnknownSince, t1)
	}
	zeroRaw, err := json.Marshal(watch)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(zeroRaw), "unknown_since") {
		t.Fatalf("zero UnknownSince should be omitted from JSON, got %s", zeroRaw)
	}

	t2 := t1.Add(StartGrace - time.Second)
	second := look(t, github, roundTripped, t2)
	if second.Outcome != Waiting || len(github.merged) != 0 {
		t.Fatalf("second look = %+v, merged %v", second, github.merged)
	}

	t3 := t1.Add(StartGrace)
	third := look(t, github, second.Watch, t3)
	if third.Outcome != Merged || third.MergeSHA != "mergedsha" || !slices.Equal(github.merged, []string{"sha1"}) {
		t.Fatalf("third look = %+v, merged %v", third, github.merged)
	}
}

func TestLookWaitsOnUnknownMergeStateAfterRefusedMergeThenMerges(t *testing.T) {
	github := &fakeGitHub{
		views:    []forge.PullRequest{open("sha1", forge.MergeReady), open("sha1", forge.MergeUnknown), open("sha1", forge.MergeReady)},
		checks:   [][]forge.Check{passed},
		refuse:   []string{"Pull Request is not mergeable", ""},
		mergeSHA: "mergedsha",
	}
	t1 := start.Add(10 * time.Minute)
	first := look(t, github, Watch{Since: start, Head: "sha1"}, t1)
	if first.Outcome != Waiting || len(github.merged) != 1 {
		t.Fatalf("first look = %+v, merged %v", first, github.merged)
	}

	second := look(t, github, first.Watch, t1.Add(30*time.Second))
	if second.Outcome != Merged || second.MergeSHA != "mergedsha" || len(github.merged) != 2 {
		t.Fatalf("second look = %+v, merged %v", second, github.merged)
	}
}

func TestLookLeavesItOpenWhenUnknownMergeStatePersistsPastGrace(t *testing.T) {
	github := &fakeGitHub{
		views:  []forge.PullRequest{open("sha1", forge.MergeUnknown)},
		checks: [][]forge.Check{passed},
	}
	t1 := start.Add(10 * time.Minute)
	first := look(t, github, Watch{Since: start, Head: "sha1"}, t1)
	if first.Outcome != Waiting || len(github.merged) != 0 {
		t.Fatalf("first look = %+v, merged %v", first, github.merged)
	}

	early := look(t, github, first.Watch, t1.Add(StartGrace-time.Second))
	if early.Outcome != Waiting || len(github.merged) != 0 {
		t.Fatalf("early look = %+v, merged %v", early, github.merged)
	}

	expired := look(t, github, early.Watch, t1.Add(StartGrace))
	if expired.Outcome != LeftOpen || expired.Steward != nil || len(github.merged) != 0 {
		t.Fatalf("expired look = %+v, merged %v", expired, github.merged)
	}
	if !strings.Contains(expired.Message, "GitHub did not finish computing") {
		t.Fatalf("expired message = %q, want clear mergeability reason", expired.Message)
	}
}

func TestLookLeavesItOpenWhenFlappingCleanAndUnknownPersistsPastGrace(t *testing.T) {
	github := &fakeGitHub{
		views:  []forge.PullRequest{open("sha1", forge.MergeReady), open("sha1", forge.MergeUnknown), open("sha1", forge.MergeReady), open("sha1", forge.MergeUnknown)},
		checks: [][]forge.Check{passed},
		refuse: []string{"Pull Request is not mergeable"},
	}
	t1 := start.Add(10 * time.Minute)
	first := look(t, github, Watch{Since: start, Head: "sha1"}, t1)
	if first.Outcome != Waiting {
		t.Fatalf("first look = %+v", first)
	}
	// Even if GitHub briefly reports CLEAN again before refusing and returning
	// UNKNOWN, the grace window does not reset and eventually leaves the PR open.
	expired := look(t, github, first.Watch, t1.Add(StartGrace))
	if expired.Outcome != LeftOpen || expired.Steward != nil {
		t.Fatalf("expired look = %+v", expired)
	}
	if !strings.Contains(expired.Message, "GitHub did not finish computing") {
		t.Fatalf("expired message = %q, want clear mergeability reason", expired.Message)
	}
}
