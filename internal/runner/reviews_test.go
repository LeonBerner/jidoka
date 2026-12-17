package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// reviewSteps run the shipped review.sh and revise.sh after a commit.
func reviewSteps(t *testing.T) runnerv1.RunRequest {
	t.Helper()
	request := stepsRequest(
		runnerv1.Step{Name: "checkout", Run: checkoutScript(initBareRemote(t)) + "\necho a > a.go && git add a.go && git commit --quiet -m change"},
		runnerv1.Step{Name: "review", Run: "review.sh"},
		runnerv1.Step{Name: "revise", Run: "revise.sh"},
		runnerv1.Step{Name: "publish", Run: `git rev-parse HEAD HEAD~1 > "$JIDOKA_DIR/heads"`},
	)
	request.Files = map[string]string{}
	for _, name := range []string{"review.sh", "revise.sh"} {
		body, err := os.ReadFile(filepath.Join("..", "..", "examples", "factory", "scripts", name))
		if err != nil {
			t.Fatal(err)
		}
		request.Files["scripts/"+name] = string(body)
	}
	return request
}

// reviewingJidoka stands in for jidoka: its reviewer says what it was told of
// the review before, and its reviser fixes one finding and declines the other.
func reviewingJidoka(t *testing.T) string {
	return fakeJidoka(t, `case "$1 $2" in
"agent review")
  if [ -f "$JIDOKA_DIR/first-review.json" ]; then
    grep -q '"reason":"Callers hold the lock."' "$JIDOKA_DIR/first-review.json" || exit 3
    printf '{"verdict":"revision_needed","summary":"Not fixed.","findings":[{"file":"a.go","line":1,"unambiguous":true,"text":"Still broken."}]}' > "$JIDOKA_DIR/review.json"
  else
    printf '{"verdict":"revision_needed","summary":"Two.","findings":[{"file":"a.go","line":1,"unambiguous":true,"text":"Broken."},{"file":"b.go","line":2,"unambiguous":true,"text":"Racy."}]}' > "$JIDOKA_DIR/review.json"
  fi ;;
"agent revise")
  echo b > a.go && git commit --quiet -am fix
  printf '{"verdict":"revision_needed","summary":"Two.","findings":[{"file":"a.go","line":1,"unambiguous":true,"text":"Broken.","addressed":true},{"file":"b.go","line":2,"unambiguous":true,"text":"Racy.","reason":"Callers hold the lock."}]}' > "$JIDOKA_DIR/review.json"
  [ ! -f "$JIDOKA_DIR/fail-revise" ] ;;
"verdict "*)
  sed 's/.*"verdict":"\([a-z_]*\)".*/\1/' "$JIDOKA_DIR/review.json" ;;
esac`)
}

func TestARunReportsEachReviewWithItsHeadAndWhatBecameOfItsFindings(t *testing.T) {
	result, workspace := runWithJidoka(t, reviewSteps(t), reviewingJidoka(t))
	if result.State != StateSucceeded || len(result.Reviews) != 2 {
		t.Fatalf("state = %s (%s), reviews = %+v", result.State, result.Error, result.Reviews)
	}
	heads, err := os.ReadFile(filepath.Join(workspace.Control, "heads"))
	if err != nil {
		t.Fatal(err)
	}
	fixed, reviewed, _ := strings.Cut(strings.TrimSpace(string(heads)), "\n")
	first, second := result.Reviews[0], result.Reviews[1]
	if first.Step != "review" || first.Head != reviewed || len(first.Findings) != 2 || !first.Findings[0].Addressed || first.Findings[1].Addressed || first.Findings[1].Reason != "Callers hold the lock." {
		t.Errorf("first review = %+v, want the head %s before the fix and the reviser's marks", first, reviewed)
	}
	// A finding marked addressed that is not fixed still blocks.
	if second.Step != "revise" || second.Head != fixed || second.Verdict != runnerv1.ReviewRevisionNeeded || second.Findings[0].Addressed {
		t.Errorf("second review = %+v, want one that still blocks at %s", second, fixed)
	}
	if err := runnerv1.ValidateReviews(result.Reviews); err != nil {
		t.Errorf("the control plane refuses them: %v", err)
	}
}

func TestAResumedRunReportsARestoredReviewOnlyOnceItsMarksChange(t *testing.T) {
	request := reviewSteps(t)
	request.Steps[2].Run = `touch "$JIDOKA_DIR/fail-revise"; exit 1`
	failed, _ := runWithJidoka(t, request, reviewingJidoka(t))
	if failed.State != StateFailed || failed.Checkpoint == nil || len(failed.Reviews) != 1 || failed.Reviews[0].Head == "" || failed.Reviews[0].Findings[0].Addressed {
		t.Fatalf("a run that failed after its review: state = %s, reviews = %+v", failed.State, failed.Reviews)
	}

	request.ResumeFromStep, request.Checkpoint = "revise", failed.Checkpoint
	request.Steps[2].Run = "true"
	if unchanged, _ := runWithJidoka(t, request, reviewingJidoka(t)); unchanged.State != StateSucceeded || len(unchanged.Reviews) != 0 {
		t.Fatalf("state = %s (%s), reviews = %+v, want none: the run before reported it", unchanged.State, unchanged.Error, unchanged.Reviews)
	}
	request.Steps[2].Run = "revise.sh"
	resumed, _ := runWithJidoka(t, request, reviewingJidoka(t))
	if resumed.State != StateSucceeded || len(resumed.Reviews) != 2 || resumed.Reviews[0].Head != "" || !resumed.Reviews[0].Findings[0].Addressed || resumed.Reviews[1].Head == "" {
		t.Fatalf("state = %s (%s), reviews = %+v", resumed.State, resumed.Error, resumed.Reviews)
	}
}

func TestReportedReviewsHideSecretsAndAreCut(t *testing.T) {
	const token = "forge-token-0123456789abcdef"
	// The secret crosses the place where the text is cut.
	request := stepsRequest(runnerv1.Step{Name: "review", Run: `pad=$(printf '%*s' 2040 '' | tr ' ' x)
printf '{"verdict":"accepted","summary":"%s%s","findings":[{"file":"%s","text":"%s","reason":"%s"}]}' "$pad" "$GH_TOKEN" "$GH_TOKEN" "$GH_TOKEN" "$GH_TOKEN" > "$JIDOKA_DIR/review.json"`})
	root := t.TempDir()
	workspace, err := PrepareWorkspace(WorkspaceOptions{Request: request, Root: root, GitHubToken: token, Environment: []string{"PATH=" + os.Getenv("PATH")}, Home: filepath.Join(root, "home")})
	if err != nil {
		t.Fatal(err)
	}
	result := RunSteps(t.Context(), request, workspace, t.TempDir())
	if len(result.Reviews) != 1 {
		t.Fatalf("result = %+v", result)
	}
	review := result.Reviews[0]
	if review.Summary != strings.Repeat("x", 2040)+"***" || review.Findings[0] != (runnerv1.ReviewFinding{File: "***", Text: "***", Reason: "***"}) {
		t.Fatalf("review = %+v", review)
	}

	long, _ := run(t, stepsRequest(runnerv1.Step{Name: "review", Run: `printf '{"verdict":"accepted","summary":"%s"}' "$(printf '%*s' 9000 '' | tr ' ' x)" > "$JIDOKA_DIR/review.json"`}))
	if len(long.Reviews) != 1 || len(long.Reviews[0].Summary) > maxReviewText+len("…") {
		t.Fatalf("a long summary is not cut: %d reviews", len(long.Reviews))
	}
}

func TestAReviewThatCannotBeReadIsNotReported(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "review.json")
	if err := os.WriteFile(outside, []byte(`{"verdict":"accepted"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, script := range map[string]string{
		"invalid": `printf '{"verdict":"maybe"}' > "$JIDOKA_DIR/review.json"`,
		"a link":  `ln -s '` + outside + `' "$JIDOKA_DIR/review.json"`,
		"none":    "true",
	} {
		if result, _ := run(t, stepsRequest(runnerv1.Step{Name: "review", Run: script})); result.State != StateSucceeded || result.Reviews != nil {
			t.Errorf("%s: state = %s, reviews = %+v", name, result.State, result.Reviews)
		}
	}
}
