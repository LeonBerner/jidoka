package e2e

import (
	"strings"
	"testing"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/runs"
)

// leavingClaude is the fake claude for the merge gate run's test. The implement
// step commits, records the commit and its control directory, and leaves a file
// in the control directory and one in the workspace. The merge gate records
// what its own run sees before it approves.
func leavingClaude(output string) string {
	return `#!/bin/sh
case "$*" in
*"Your step is to judge whether this change is safe to auto-merge"*)
  cat > /dev/null
  { echo "dir=$JIDOKA_DIR"; echo "head=$(git rev-parse HEAD)"; echo "head_sha=$JIDOKA_HEAD_SHA"; } > ` + output + `/judged
  ls -A "$JIDOKA_DIR" > ` + output + `/judged-control
  git status --porcelain --untracked-files=all > ` + output + `/judged-status
  echo '{"decision":"approve","risk":"low","reason":"Low-risk change covered by tests."}' > "$JIDOKA_DIR/merge-gate.json"
  exit 0;;
esac
` + fakeLaterSteps(output) + `cat > /dev/null
echo '- Used Postgres, because the request named no database.' > "$JIDOKA_DIR/assumptions.md"
echo 'Left by the implement step.' > "$JIDOKA_DIR/left-behind.md"
echo scratch > scratch.txt
git commit --quiet --allow-empty -m 'use postgres'
{ echo "dir=$JIDOKA_DIR"; echo "head=$(git rev-parse HEAD)"; } > ` + output + `/implemented
`
}

// A job's merge gate run is a run of its own. It starts after the run that
// opened the pull request ended, on a fresh workspace and control directory,
// checks out the head that run pushed, and is the run that hands the pull
// request over. Nothing the implement step left behind reaches it.
func TestTheMergeGateRunsInAFreshRunAtThePullRequestsHead(t *testing.T) {
	s := startWith(t, options{claude: leavingClaude})
	created := s.createPromptJob(t, "api:merge-gate-run", "default", "Add a thing")
	s.waitForState(t, created.Id, jobs.Done)
	if view := s.job(t, created.Id); view.MergeGate.GetDecision() != jidokav1.MergeDecision_MERGE_DECISION_APPROVE || view.PullRequest.GetNumber() == 0 {
		t.Fatalf("job = %v, want its pull request merged on the merge gate's approval", view)
	}

	history, err := s.runs.ForJob(t.Context(), created.Id)
	if err != nil || len(history) != 2 {
		t.Fatalf("runs = %+v, err = %v; want the run that opened the pull request and its merge gate run", history, err)
	}
	opened, judged := history[0], history[1]
	if got := stepStates(opened); opened.Status != runs.Succeeded || opened.Head != "" || got != "checkout=succeeded implement=succeeded publish=succeeded" {
		t.Fatalf("first run = %s, %s, head %q", opened.Status, got, opened.Head)
	}
	if got := stepStates(judged); judged.Status != runs.Succeeded || got != "checkout=succeeded merge-gate=succeeded merge=succeeded" {
		t.Fatalf("merge gate run = %s, %s", judged.Status, got)
	}

	implemented := fields(s.read(t, "implemented"))
	saw := fields(s.read(t, "judged"))
	if judged.Head == "" || judged.Head != implemented["head"] {
		t.Fatalf("the merge gate run judged %q, want the head the implement step pushed, %q", judged.Head, implemented["head"])
	}
	if saw["head"] != judged.Head || saw["head_sha"] != judged.Head {
		t.Fatalf("the merge gate saw HEAD %q and JIDOKA_HEAD_SHA %q, want %q", saw["head"], saw["head_sha"], judged.Head)
	}
	if saw["dir"] == implemented["dir"] {
		t.Fatalf("the merge gate ran in the implement step's control directory %s", saw["dir"])
	}
	if control := s.read(t, "judged-control"); strings.Contains(control, "left-behind.md") || strings.Contains(control, "assumptions.md") {
		t.Fatalf("the merge gate run's control directory holds what the implement step left:\n%s", control)
	}
	if status := strings.TrimSpace(s.read(t, "judged-status")); status != "" {
		t.Fatalf("the merge gate run's workspace is not a clean checkout of the head:\n%s", status)
	}
}

// fields reads the key=value lines a fake step recorded.
func fields(text string) map[string]string {
	found := map[string]string{}
	for line := range strings.SplitSeq(strings.TrimSpace(text), "\n") {
		if key, value, ok := strings.Cut(line, "="); ok {
			found[key] = value
		}
	}
	return found
}
