package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
)

// The totals are the control plane's, each a fraction of its own side's jobs,
// not a sum of the rows printed.
func TestTheEvalReportComparesEachJobAndPrintsTheTotals(t *testing.T) {
	cost := func(amount float64) *float64 { return &amount }
	report := &jidokav1.GetEvalResponse{
		Eval: &jidokav1.Eval{
			Name: "9c1e", Jobs: 3, Ended: 2,
			Live:      &jidokav1.EvalTotals{Jobs: 1, Succeeded: 1, MedianRunTime: durationpb.New(12*time.Minute + 30*time.Second), SpendPerJob: cost(1.92)},
			Candidate: &jidokav1.EvalTotals{Jobs: 2, Succeeded: 1, MergeGateAllows: 1, MedianRunTime: durationpb.New(9 * time.Minute), HoldoutPassed: 1, HoldoutCounted: 2},
		},
		Rows: []*jidokav1.EvalComparison{
			{
				Original: &jidokav1.EvalOutcome{JobId: "j_1", State: jidokav1.JobState_JOB_STATE_DONE, Tokens: 48210, Cost: cost(1.92), Change: &jidokav1.EvalChange{Files: 3, Additions: 88, Deletions: 12}},
				Eval:     &jidokav1.EvalOutcome{JobId: "j_2", State: jidokav1.JobState_JOB_STATE_PR_READY, Tokens: 31877, Cost: cost(1.10), Change: &jidokav1.EvalChange{Files: 1, Additions: 61, Deletions: 4}, Holdout: jidokav1.EvalHoldout_EVAL_HOLDOUT_PASSED},
				Trial:    1,
			},
			{
				Original: &jidokav1.EvalOutcome{JobId: "j_1", State: jidokav1.JobState_JOB_STATE_DONE, Tokens: 48210},
				Eval:     &jidokav1.EvalOutcome{JobId: "j_5", State: jidokav1.JobState_JOB_STATE_FAILED, Tokens: 1200, Holdout: jidokav1.EvalHoldout_EVAL_HOLDOUT_FAILED},
				Trial:    2,
			},
			{
				Original: &jidokav1.EvalOutcome{JobId: "j_3"},
				Eval:     &jidokav1.EvalOutcome{JobId: "j_4", State: jidokav1.JobState_JOB_STATE_RUNNING, Tokens: 900},
				Trial:    1,
			},
		},
	}
	var out bytes.Buffer
	printEvalReport(&out, report)
	for _, want := range []string{
		"Eval 9c1e: 3 eval jobs, 2 ended",
		"JOB   TRIAL   EVAL JOB",
		"j_1   1       j_2", "j_1   2       j_5", "j_3   1       j_4",
		"done → pr_ready", "48210 → 31877", "$1.92 → $1.10", "+88 -12 in 3 files → +61 -4 in 1 file",
		"done → failed", "deleted → running", "0 → 900", "- → -",
		"Live factory (1 job) → candidate (2 eval jobs that ended):",
		"Succeeded               1/1 → 1/2",
		"Merge gate allows       0/1 → 1/2",
		"Median run time         12m30s → 9m0s",
		"Spend per job           $1.92 → -",
		"Held-out tests passed   - → 1/2",
		"+61 -4 in 1 file   passed", "- → -                                   failed",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the report lacks %q:\n%s", want, out.String())
		}
	}
}

// A dry run checks the candidate as jidoka eval start does and reaches no
// control plane, so a script can prove the factories it builds load.
func TestADryRunChecksTheCandidateAndStartsNothing(t *testing.T) {
	candidate := filepath.Join(t.TempDir(), "factory")
	if err := os.CopyFS(candidate, os.DirFS("../../examples/factory")); err != nil {
		t.Fatal(err)
	}
	dryRun := func() (int, string) {
		var stdout, stderr bytes.Buffer
		code := Execute(t.Context(), []string{"eval", "start", "--dry-run", "--factory", candidate, "--url", "http://127.0.0.1:1", "j_1"}, strings.NewReader(""), &stdout, &stderr, "test")
		return code, stdout.String() + stderr.String()
	}
	if code, out := dryRun(); code != 0 || !strings.Contains(out, "The candidate factory in "+candidate+" loads: 3 pipelines, 7 agents and 0 files in skills/. Started nothing.") {
		t.Fatalf("code = %d, output = %q", code, out)
	}
	skill := filepath.Join(candidate, "skills", "core")
	if err := os.MkdirAll(skill, 0o700); err != nil {
		t.Fatal(err)
	}
	body := "---\nname: core\ndescription: The router.\n---\nSee [Gone](references/gone.md).\n"
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out := dryRun(); code == 0 || !strings.Contains(out, "references/gone.md") {
		t.Fatalf("a skill that links to nothing: code = %d, output = %q, want it refused", code, out)
	}
}

func TestAnEvalIsGoingWhileAnEvalJobIsQueuedOrRunning(t *testing.T) {
	with := func(state jidokav1.JobState) *jidokav1.GetEvalResponse {
		return &jidokav1.GetEvalResponse{Rows: []*jidokav1.EvalComparison{{Original: &jidokav1.EvalOutcome{}, Eval: &jidokav1.EvalOutcome{State: state}}}}
	}
	for state, going := range map[jidokav1.JobState]bool{
		jidokav1.JobState_JOB_STATE_QUEUED:   true,
		jidokav1.JobState_JOB_STATE_RUNNING:  true,
		jidokav1.JobState_JOB_STATE_WAITING:  false,
		jidokav1.JobState_JOB_STATE_PR_READY: false,
		jidokav1.JobState_JOB_STATE_FAILED:   false,
	} {
		if got := evalGoing(with(state)); got != going {
			t.Errorf("evalGoing with an eval job %s = %v, want %v", state, got, going)
		}
	}
}
