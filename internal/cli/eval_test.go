package cli

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
)

// The totals are the control plane's, over the pairs whose eval job ended,
// not a sum of the rows printed.
func TestTheEvalReportComparesEachJobAndPrintsTheTotals(t *testing.T) {
	cost := func(amount float64) *float64 { return &amount }
	report := &jidokav1.GetEvalResponse{
		Eval: &jidokav1.Eval{
			Name: "9c1e", Jobs: 2, Ended: 1,
			Live:      &jidokav1.EvalTotals{Succeeded: 1, MedianRunTime: durationpb.New(12*time.Minute + 30*time.Second), SpendPerJob: cost(1.92)},
			Candidate: &jidokav1.EvalTotals{Succeeded: 1, MergeGateAllows: 1, MedianRunTime: durationpb.New(9 * time.Minute)},
		},
		Rows: []*jidokav1.EvalComparison{
			{
				Original: &jidokav1.EvalOutcome{JobId: "j_1", State: jidokav1.JobState_JOB_STATE_DONE, Tokens: 48210, Cost: cost(1.92), Change: &jidokav1.EvalChange{Files: 3, Additions: 88, Deletions: 12}},
				Eval:     &jidokav1.EvalOutcome{JobId: "j_2", State: jidokav1.JobState_JOB_STATE_PR_READY, Tokens: 31877, Cost: cost(1.10), Change: &jidokav1.EvalChange{Files: 1, Additions: 61, Deletions: 4}},
			},
			{
				Original: &jidokav1.EvalOutcome{JobId: "j_3"},
				Eval:     &jidokav1.EvalOutcome{JobId: "j_4", State: jidokav1.JobState_JOB_STATE_RUNNING, Tokens: 900},
			},
		},
	}
	var out bytes.Buffer
	printEvalReport(&out, report)
	for _, want := range []string{
		"Eval 9c1e: 2 jobs, 1 ended",
		"done → pr_ready", "48210 → 31877", "$1.92 → $1.10", "+88 -12 in 3 files → +61 -4 in 1 file",
		"deleted → running", "0 → 900", "- → -",
		"Live factory → candidate, over the 1 pair whose eval job ended:",
		"Succeeded           1 → 1",
		"Merge gate allows   0 → 1",
		"Median run time     12m30s → 9m0s",
		"Spend per job       $1.92 → -",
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
