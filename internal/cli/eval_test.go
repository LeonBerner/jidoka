package cli

import (
	"bytes"
	"strings"
	"testing"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
)

func TestTheEvalReportComparesEachJobAndAddsThemUp(t *testing.T) {
	cost := func(amount float64) *float64 { return &amount }
	report := &jidokav1.GetEvalResponse{Eval: "9c1e", Rows: []*jidokav1.EvalComparison{
		{
			Original: &jidokav1.EvalOutcome{JobId: "j_1", State: jidokav1.JobState_JOB_STATE_DONE, Tokens: 48210, Cost: cost(1.92), Change: &jidokav1.EvalChange{Files: 3, Additions: 88, Deletions: 12}},
			Eval:     &jidokav1.EvalOutcome{JobId: "j_2", State: jidokav1.JobState_JOB_STATE_PR_READY, Tokens: 31877, Cost: cost(1.10), Change: &jidokav1.EvalChange{Files: 1, Additions: 61, Deletions: 4}},
		},
		{
			Original: &jidokav1.EvalOutcome{JobId: "j_3"},
			Eval:     &jidokav1.EvalOutcome{JobId: "j_4", State: jidokav1.JobState_JOB_STATE_FAILED, Tokens: 900},
		},
	}}
	var out bytes.Buffer
	printEvalReport(&out, report)
	for _, want := range []string{
		"Eval 9c1e: 2 jobs",
		"done → pr_ready", "48210 → 31877", "$1.92 → $1.10", "+88 -12 in 3 files → +61 -4 in 1 file",
		"deleted → failed", "0 → 900", "- → -",
		"1 succeeded → 1 succeeded", "48210 → 32777", "$1.92 → $1.10", "+88 -12 → +61 -4",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the report lacks %q:\n%s", want, out.String())
		}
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
