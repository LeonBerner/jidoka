package cli

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
)

// Each eval is a column, each trial apart, and each verdict is the control
// plane's, with both sides' ranges and costs beside it.
func TestTheEvalComparisonPrintsEachTrialAndTheVerdicts(t *testing.T) {
	cost := func(amount float64) *float64 { return &amount }
	router, baseline := strings.Repeat("a", 64), strings.Repeat("b", 64)
	compared := &jidokav1.CompareEvalsResponse{
		JobIds: []string{"j_1", "j_2", "j_3", "j_4", "j_5"},
		Evals: []*jidokav1.EvalSummary{
			{
				Name: router, SpendPerJob: cost(2.1), CostPerAllowedJob: cost(3.15), MedianRunTime: durationpb.New(12*time.Minute + 30*time.Second),
				Trials: []*jidokav1.EvalTrial{
					{Trial: 1, Jobs: 5, Ended: 5, Succeeded: 5, MergeGateAllows: 4, HoldoutPassed: 3, HoldoutCounted: 4},
					{Trial: 2, Jobs: 5, Ended: 5, Succeeded: 4, MergeGateAllows: 3, HoldoutPassed: 4, HoldoutCounted: 4},
				},
			},
			{
				Name: baseline, SpendPerJob: cost(1.2), MedianRunTime: durationpb.New(9 * time.Minute),
				Trials: []*jidokav1.EvalTrial{{Trial: 1, Jobs: 5, Ended: 5, Succeeded: 3, MergeGateAllows: 1, HoldoutPassed: 1, HoldoutCounted: 4}, {Trial: 2, Jobs: 5, Ended: 0}},
			},
		},
		Verdicts: []*jidokav1.EvalVerdict{{A: router, B: baseline, Better: router, JudgedBy: jidokav1.EvalJudgedBy_EVAL_JUDGED_BY_HOLDOUT}},
	}
	columns, err := parseEvalColumns([]string{"router=" + router, baseline})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	printEvalComparison(&out, compared, columns)
	for _, want := range []string{
		"Over the 5 jobs every eval replayed:",
		"                                   router         bbbbbbbbbbbb",
		"Eval jobs ended                    10/10          5/10",
		"Merge gate allows, per trial       4/5 3/5        1/5 -",
		"Succeeded, per trial               5/5 4/5        3/5 -",
		"Held-out tests passed, per trial   3/4 4/4        1/4 -",
		"Spend per job                      $2.10          $1.20",
		"Cost per allowed job               $3.15          -",
		"Median run time                    12m30s         9m0s",
		"router vs bbbbbbbbbbbb: router is better on held-out tests. Held-out tests pass a trial 75%–100% against 25%; " +
			"merge gate allows a trial 60%–80% against 20%; cost per allowed job $3.15 against -.",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the comparison lacks %q:\n%s", want, out.String())
		}
	}

	compared.Verdicts[0].Better, compared.Verdicts[0].JudgedBy = "", jidokav1.EvalJudgedBy_EVAL_JUDGED_BY_MERGE_GATE
	out.Reset()
	printEvalComparison(&out, compared, columns)
	if want := "router vs bbbbbbbbbbbb: they tie on the merge gate. Merge gate allows a trial 60%–80% against 20%;"; !strings.Contains(out.String(), want) {
		t.Errorf("a tie on the merge gate reads:\n%s", out.String())
	}
}

func TestAnEvalComparisonNeedsADistinctLabelForEachEval(t *testing.T) {
	for _, args := range [][]string{{"router=", "b"}, {"=a", "b"}, {"x=a", "x=b"}} {
		if _, err := parseEvalColumns(args); err == nil {
			t.Errorf("parseEvalColumns(%q) took them", args)
		}
	}
}
