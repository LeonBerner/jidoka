package insights

import (
	"cmp"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/jobstest"
)

// trials is an eval whose trials ended with these merge gate allows, each out
// of ended eval jobs.
func trials(hash string, ended int, allows ...int) EvalSummary {
	summary := EvalSummary{Hash: hash}
	for i, allowed := range allows {
		summary.Trials = append(summary.Trials, EvalTrial{Trial: i + 1, Jobs: ended, Ended: ended, MergeGateAllows: allowed})
	}
	return summary
}

// heldOut gives summary held-out tests for jobs: in each trial, the passes
// of passed, each out of counted eval jobs.
func heldOut(summary EvalSummary, jobs []string, counted int, passed ...int) EvalSummary {
	summary.HoldoutJobs = jobs
	for i := range summary.Trials {
		summary.Trials[i].HoldoutCounted, summary.Trials[i].HoldoutPassed = counted, passed[i]
	}
	return summary
}

// One eval beats another only when its worst trial is better than the other's
// best, so a gap the trials' own spread could make is a tie. The trials are
// rated by the held-out tests when both evals ran them for the same jobs, and
// by the merge gate otherwise.
func TestAnEvalBeatsAnotherOnlyWhenItsWorstTrialBeatsTheOthersBest(t *testing.T) {
	jobs, others := []string{"j_1", "j_2"}, []string{"j_1"}
	for _, test := range []struct {
		name   string
		a, b   EvalSummary
		by     Judged
		better string
	}{
		{name: "a's worst above b's best", a: trials("a", 5, 4, 5, 4), b: trials("b", 5, 1, 3, 2), better: "a"},
		{name: "b's worst above a's best", a: trials("a", 5, 0, 1), b: trials("b", 5, 2, 2), better: "b"},
		{name: "ranges that overlap", a: trials("a", 5, 2, 5, 4), b: trials("b", 5, 1, 3, 2)},
		{name: "a's worst equal to b's best", a: trials("a", 5, 3, 4), b: trials("b", 5, 1, 3)},
		{name: "one trial each, a higher", a: trials("a", 5, 3), b: trials("b", 5, 2), better: "a"},
		{name: "one trial each, the same", a: trials("a", 5, 2), b: trials("b", 5, 2)},
		{name: "the same rate out of other counts", a: trials("a", 3, 2), b: trials("b", 6, 4)},
		{name: "an eval with no trial that ended", a: trials("a", 0, 0, 0), b: trials("b", 5, 1)},
		{name: "a trial with none ended is no trial", a: EvalSummary{Hash: "a", Trials: []EvalTrial{{Trial: 1, Ended: 5, MergeGateAllows: 5}, {Trial: 2, Jobs: 5}}}, b: trials("b", 5, 1), better: "a"},
		{name: "held-out tests where the merge gate ties", a: heldOut(trials("a", 5, 3, 3), jobs, 4, 4, 3), b: heldOut(trials("b", 5, 3, 3), jobs, 4, 1, 2), by: JudgedByHoldout, better: "a"},
		{name: "held-out tests over the merge gate", a: heldOut(trials("a", 5, 5, 5), jobs, 4, 1, 0), b: heldOut(trials("b", 5, 1, 1), jobs, 4, 4, 3), by: JudgedByHoldout, better: "b"},
		{name: "held-out tests that overlap", a: heldOut(trials("a", 5, 5, 5), jobs, 4, 4, 2), b: heldOut(trials("b", 5, 1, 1), jobs, 4, 3, 1), by: JudgedByHoldout},
		{name: "held-out tests for other jobs", a: heldOut(trials("a", 5, 5, 5), jobs, 4, 0, 0), b: heldOut(trials("b", 5, 1, 1), others, 2, 2, 2), better: "a"},
		{name: "held-out tests in one eval only", a: heldOut(trials("a", 5, 1, 1), jobs, 4, 4, 4), b: trials("b", 5, 5, 5), better: "b"},
		{name: "held-out tests with none counted", a: heldOut(trials("a", 5, 3), jobs, 0, 0), b: heldOut(trials("b", 5, 1), jobs, 4, 4), by: JudgedByHoldout},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := judge(test.a, test.b)
			want := EvalVerdict{A: "a", B: "b", By: cmp.Or(test.by, JudgedByMergeGate), Better: test.better}
			if got != want {
				t.Fatalf("judge = %+v, want %+v", got, want)
			}
		})
	}
}

// A comparison counts only the jobs every eval replayed, each eval's trials
// apart, and what its eval jobs that ended spent for each the gate allows.
func TestEvalsCompareOverTheJobsEveryOneReplayed(t *testing.T) {
	c := newEvalClock(t)
	shared := createJob(t, c.store, "api:shared")
	c.run(t, shared.ID, time.Minute, 10, nil, nil, jobstest.EndedAs(jobs.Done))
	onlyRouter := createJob(t, c.store, "api:only-router")
	c.run(t, onlyRouter.ID, time.Minute, 10, nil, nil, jobstest.EndedAs(jobs.Done))
	allowedEnd := jobstest.RunEnd{State: jobs.PRReady, PRNumber: 9, Shipping: `{"head":"sha"}`, MergeGate: &allowed}.Ended()

	c.run(t, c.trial(t, "router", shared, 1).ID, 2*time.Minute, 10, dollars(1), nil, allowedEnd)
	c.run(t, c.trial(t, "router", shared, 2).ID, 4*time.Minute, 10, dollars(3), nil, jobstest.EndedAs(jobs.Failed))
	c.run(t, c.trial(t, "router", onlyRouter, 1).ID, time.Minute, 10, dollars(9), nil, allowedEnd)
	c.run(t, c.trial(t, "baseline", shared, 1).ID, 6*time.Minute, 10, dollars(2), nil, jobstest.EndedAs(jobs.Done))
	c.start(t, c.trial(t, "baseline", shared, 2).ID)

	compared, err := c.store.insights.CompareEvals(t.Context(), []string{"router", "baseline"})
	if err != nil || !slices.Equal(compared.JobIDs, []string{shared.ID}) || len(compared.Evals) != 2 {
		t.Fatalf("compared = %+v, err = %v, want the one job both replayed", compared, err)
	}
	router, baseline := compared.Evals[0], compared.Evals[1]
	if !slices.Equal(router.Trials, []EvalTrial{{Trial: 1, Jobs: 1, Ended: 1, Succeeded: 1, MergeGateAllows: 1}, {Trial: 2, Jobs: 1, Ended: 1}}) {
		t.Fatalf("router's trials = %+v", router.Trials)
	}
	if router.SpendPerJob == nil || *router.SpendPerJob != 2 || router.CostPerAllowedJob == nil || *router.CostPerAllowedJob != 4 ||
		router.MedianRunTime == nil || *router.MedianRunTime != 2*time.Minute {
		t.Fatalf("router = %+v, want $2 a job, $4 for the one allowed and a median of 2m, without the job baseline did not replay", router)
	}
	if !slices.Equal(baseline.Trials, []EvalTrial{{Trial: 1, Jobs: 1, Ended: 1, Succeeded: 1}, {Trial: 2, Jobs: 1}}) || baseline.CostPerAllowedJob != nil {
		t.Fatalf("baseline = %+v, want one trial ended, none allowed", baseline)
	}
	if !slices.Equal(compared.Verdicts, []EvalVerdict{{A: "router", B: "baseline", By: JudgedByMergeGate}}) {
		t.Fatalf("verdicts = %+v, want a tie: router's trials spread over 0%% to 100%%", compared.Verdicts)
	}

	if _, err := c.store.insights.CompareEvals(t.Context(), []string{"router", "missing"}); !errors.Is(err, ErrNoEval) {
		t.Fatalf("an eval with no jobs: err = %v, want ErrNoEval", err)
	}
}
