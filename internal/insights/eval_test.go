package insights

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/jobstest"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// candidate stands in for a stored factory snapshot.
type candidate string

func (c candidate) Hash() string                      { return string(c) }
func (candidate) Keep(context.Context, *sql.Tx) error { return nil }

var (
	evalBase = strings.Repeat("e", 40)
	// allowed is a merge gate's judgment that lets Jidoka merge, and held one that does not.
	allowed = jobs.MergeGate{Decision: "approve", Risk: "low", Reason: "Safe."}
	held    = jobs.MergeGate{Decision: "human_review", Risk: "medium", Reason: "Touches auth."}
)

func dollars(amount float64) *float64 { return &amount }

// evalClock runs a test's jobs and runs on a clock it moves by hand.
type evalClock struct {
	store fixture
	at    time.Time
}

func newEvalClock(t *testing.T) *evalClock {
	c := &evalClock{store: openStore(t), at: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	c.store.SetClock(func() time.Time { return c.at })
	return c
}

// replay makes the eval job of the eval hash that replays original, made by bob.
func (c *evalClock) replay(t *testing.T, hash string, original jobstore.Job) jobstore.Job {
	t.Helper()
	return c.trial(t, hash, original, 1)
}

// trial is replay for one trial of original.
func (c *evalClock) trial(t *testing.T, hash string, original jobstore.Job, trial int) jobstore.Job {
	t.Helper()
	c.at = c.at.Add(time.Minute)
	replay, _, err := c.store.CreateJob(t.Context(), jobstore.NewJob{
		Source: jobstore.OriginEval, Repo: "owner/repo", Title: "Title", Body: "Do the work", Agent: "default", CreatedBy: "bob",
		SourceKey: fmt.Sprintf("eval:%s:%s:%d", hash, original.ID, trial), ReplayOf: original.ID, Trial: trial, Snapshot: candidate(hash), BaseSHA: evalBase,
	})
	if err != nil {
		t.Fatal(err)
	}
	return replay
}

// start queues a run of the job and a runner takes it.
func (c *evalClock) start(t *testing.T, jobID string) string {
	t.Helper()
	if _, err := c.store.QueueRun(t.Context(), jobID, "claude", nil, 0); err != nil {
		t.Fatal(err)
	}
	claim, err := c.store.ClaimRun(t.Context(), "runner", []string{"claude"}, c.at.Add(time.Hour), nil, nil)
	if err != nil || claim == nil || claim.Job.ID != jobID {
		t.Fatalf("claim = %+v, err = %v, want a run of %s", claim, err, jobID)
	}
	return claim.Run.ID
}

// run runs the job once for took, with what the run used and measured, and
// ends it as ended says.
func (c *evalClock) run(t *testing.T, jobID string, took time.Duration, tokens int64, cost *float64, change *runnerv1.Change, ended jobs.RunEnded) {
	t.Helper()
	runID := c.start(t, jobID)
	c.at = c.at.Add(took)
	completion := runstore.Completion{RunID: runID, Status: ended.Status, Tokens: &tokens, Cost: cost, Change: change}
	if _, _, err := c.store.CompleteRun(t.Context(), completion, ended, nil, nil); err != nil {
		t.Fatal(err)
	}
}

// judged runs an eval job once, as its merge gate run, with what its held-out
// tests did, and ends it as ended says.
func (c *evalClock) judged(t *testing.T, jobID string, holdout *runnerv1.Holdout, ended jobs.RunEnded) {
	t.Helper()
	runID := c.start(t, jobID)
	c.at = c.at.Add(time.Minute)
	completion := runstore.Completion{RunID: runID, Status: ended.Status, Holdout: holdout}
	if _, _, err := c.store.CompleteRun(t.Context(), completion, ended, nil, nil); err != nil {
		t.Fatal(err)
	}
}

// stewardRuns has PR Steward run a job whose pull request waits to ship again,
// for took, ending it done.
func (c *evalClock) stewardRuns(t *testing.T, jobID string, took time.Duration, tokens int64, cost *float64) {
	t.Helper()
	listed, err := c.store.Job(t.Context(), jobID)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := c.store.StewardRequeue(t.Context(), listed, jobstore.StewardRequeueRequest{Retry: jobs.RetryPolicy{Retries: 2}, Prompt: "Fix the failing check."}); err != nil || !ok {
		t.Fatalf("requeued = %v, err = %v", ok, err)
	}
	c.run(t, jobID, took, tokens, cost, nil, jobstest.RunEnd{State: jobs.Done, PRNumber: 7, MergeGate: &held}.Ended())
}

// A job that PR Steward ran again after its first turn is compared by that
// turn alone, as its eval job, which PR Steward never runs, is.
func TestAnEvalComparesWhatEachJobDidInItsFirstTurn(t *testing.T) {
	c := newEvalClock(t)
	original := createJob(t, c.store, "api:original")
	c.run(t, original.ID, 10*time.Minute, 900, dollars(1.5), &runnerv1.Change{BaseSHA: evalBase, Files: 4, Additions: 120, Deletions: 30},
		jobstest.RunEnd{State: jobs.PRReady, PRNumber: 7, Shipping: `{"head":"sha"}`, MergeGate: &allowed}.Ended())
	c.stewardRuns(t, original.ID, 5*time.Minute, 400, dollars(0.4))
	unrelated := createJob(t, c.store, "api:unrelated")
	c.run(t, unrelated.ID, time.Minute, 5, nil, nil, jobstest.EndedAs(jobs.Done))

	replay := c.replay(t, "hash-1", original)
	startedAt := c.at
	c.run(t, replay.ID, 4*time.Minute, 300, dollars(0.5), &runnerv1.Change{BaseSHA: evalBase, Files: 1, Additions: 10}, jobstest.EndedAs(jobs.Failed))

	report, err := c.store.insights.Eval(t.Context(), "hash-1")
	if err != nil || report.Hash != "hash-1" || len(report.Rows) != 1 || report.Ended != 1 || report.StartedBy != "bob" || !report.StartedAt.Equal(startedAt) {
		t.Fatalf("report = %+v, err = %v", report, err)
	}
	row := report.Rows[0]
	if got := row.Original; got.JobID != original.ID || got.State != jobs.Done || got.Tokens != 900 || got.Cost == nil || *got.Cost != 1.5 ||
		got.RunTime == nil || *got.RunTime != 10*time.Minute || !got.MergeGateAllows ||
		got.Change == nil || *got.Change != (runnerv1.Change{BaseSHA: evalBase, Files: 4, Additions: 120, Deletions: 30}) {
		t.Fatalf("original = %+v, want its first turn's 900 tokens, $1.50, 10m and the gate that allowed it", got)
	}
	if got := row.Eval; got.JobID != replay.ID || got.State != jobs.Failed || got.Tokens != 300 || got.Cost == nil || *got.Cost != 0.5 ||
		got.RunTime == nil || *got.RunTime != 4*time.Minute || got.MergeGateAllows ||
		got.Change == nil || got.Change.Files != 1 || got.Change.Additions != 10 {
		t.Fatalf("eval = %+v", got)
	}

	if empty, err := c.store.insights.Eval(t.Context(), "hash-none"); err != nil || len(empty.Rows) != 0 || empty.Hash != "hash-none" {
		t.Fatalf("an eval with no jobs = %+v, %v", empty, err)
	}
}

// Both sides count the same jobs: a pair whose eval job still works is in
// neither side's totals.
func TestAnEvalAddsUpOnlyThePairsWhoseEvalJobEnded(t *testing.T) {
	c := newEvalClock(t)
	quick := createJob(t, c.store, "api:quick")
	c.run(t, quick.ID, 10*time.Minute, 100, dollars(2), nil, jobstest.EndedAs(jobs.Done))
	failed := createJob(t, c.store, "api:failed")
	c.run(t, failed.ID, 20*time.Minute, 100, nil, nil, jobstest.EndedAs(jobs.Failed))
	slow := createJob(t, c.store, "api:slow")
	c.run(t, slow.ID, 30*time.Minute, 100, dollars(4), nil, jobstest.EndedAs(jobs.Done))

	c.run(t, c.replay(t, "hash-1", quick).ID, 2*time.Minute, 50, dollars(1), nil, jobstest.EndedAs(jobs.Done))
	c.run(t, c.replay(t, "hash-1", failed).ID, 6*time.Minute, 50, dollars(3), nil,
		jobstest.RunEnd{State: jobs.PRReady, PRNumber: 8, Shipping: `{"head":"sha"}`, MergeGate: &allowed}.Ended())
	c.start(t, c.replay(t, "hash-1", slow).ID)

	report, err := c.store.insights.Eval(t.Context(), "hash-1")
	if err != nil || len(report.Rows) != 3 || report.Ended != 2 {
		t.Fatalf("report = %+v, err = %v, want 3 pairs, 2 ended", report, err)
	}
	if got := report.Live; got.Jobs != 2 || got.Succeeded != 1 || got.MergeGateAllows != 0 || got.MedianRunTime == nil || *got.MedianRunTime != 10*time.Minute ||
		got.SpendPerJob == nil || *got.SpendPerJob != 2 {
		t.Fatalf("live = %+v, want 1 done, a median of 10m and $2 a job from the one that reported a cost, without the slow job", got)
	}
	if got := report.Candidate; got.Jobs != 2 || got.Succeeded != 2 || got.MergeGateAllows != 1 || got.MedianRunTime == nil || *got.MedianRunTime != 2*time.Minute ||
		got.SpendPerJob == nil || *got.SpendPerJob != 2 {
		t.Fatalf("candidate = %+v, want 2 succeeded, 1 the gate allows, a median of 2m and $2 a job", got)
	}
}

// The live side counts each job once, and the candidate side each of its
// trials that ended, so a fraction of each reads right. A trial started later
// joins its job's rows.
func TestAnEvalCountsEachJobOnceAndEachTrialThatEnded(t *testing.T) {
	c := newEvalClock(t)
	done := createJob(t, c.store, "api:done")
	c.run(t, done.ID, 10*time.Minute, 100, dollars(2), nil, jobstest.EndedAs(jobs.Done))
	failed := createJob(t, c.store, "api:failed")
	c.run(t, failed.ID, 20*time.Minute, 100, dollars(4), nil, jobstest.EndedAs(jobs.Failed))

	firstOfDone := c.trial(t, "hash-1", done, 1)
	c.run(t, firstOfDone.ID, time.Minute, 50, dollars(1), nil, jobstest.EndedAs(jobs.Done))
	firstOfFailed := c.trial(t, "hash-1", failed, 1)
	c.run(t, firstOfFailed.ID, 2*time.Minute, 50, dollars(1), nil, jobstest.EndedAs(jobs.Failed))
	secondOfDone := c.trial(t, "hash-1", done, 2)
	c.run(t, secondOfDone.ID, 3*time.Minute, 50, dollars(1), nil,
		jobstest.RunEnd{State: jobs.PRReady, PRNumber: 9, Shipping: `{"head":"sha"}`, MergeGate: &allowed}.Ended())
	thirdOfDone := c.trial(t, "hash-1", done, 3)
	c.start(t, thirdOfDone.ID)

	report, err := c.store.insights.Eval(t.Context(), "hash-1")
	if err != nil || report.Ended != 3 {
		t.Fatalf("report = %+v, err = %v, want 3 eval jobs ended", report, err)
	}
	var rows []string
	for _, row := range report.Rows {
		rows = append(rows, fmt.Sprintf("%s %d %s", row.Original.JobID, row.Trial, row.Eval.JobID))
	}
	want := []string{
		fmt.Sprintf("%s 1 %s", done.ID, firstOfDone.ID), fmt.Sprintf("%s 2 %s", done.ID, secondOfDone.ID), fmt.Sprintf("%s 3 %s", done.ID, thirdOfDone.ID),
		fmt.Sprintf("%s 1 %s", failed.ID, firstOfFailed.ID),
	}
	if !slices.Equal(rows, want) {
		t.Fatalf("rows = %q, want each job's trials together, in order", rows)
	}
	if got := report.Live; got.Jobs != 2 || got.Succeeded != 1 || got.SpendPerJob == nil || *got.SpendPerJob != 3 {
		t.Fatalf("live = %+v, want both jobs once, 1 of them done, at $3 a job", got)
	}
	if got := report.Candidate; got.Jobs != 3 || got.Succeeded != 2 || got.MergeGateAllows != 1 {
		t.Fatalf("candidate = %+v, want the 3 trials that ended, 2 succeeded, 1 the gate allows", got)
	}
}

func TestEvalsListTheNewestFirstWithTheirTotals(t *testing.T) {
	c := newEvalClock(t)
	original := createJob(t, c.store, "api:original")
	c.run(t, original.ID, 10*time.Minute, 100, nil, nil, jobstest.EndedAs(jobs.Done))
	c.run(t, c.replay(t, "hash-old", original).ID, 3*time.Minute, 50, nil, nil, jobstest.EndedAs(jobs.Done))
	c.replay(t, "hash-new", original)

	evals, err := c.store.insights.Evals(t.Context())
	if err != nil || len(evals) != 2 {
		t.Fatalf("evals = %+v, err = %v", evals, err)
	}
	if got := evals[0]; got.Hash != "hash-new" || len(got.Rows) != 1 || got.Ended != 0 || got.Candidate != (EvalTotals{}) {
		t.Fatalf("the newest eval = %+v, want its one job, still queued", got)
	}
	if got := evals[1]; got.Hash != "hash-old" || got.Ended != 1 || got.Candidate.Succeeded != 1 || *got.Candidate.MedianRunTime != 3*time.Minute ||
		got.Live.Succeeded != 1 || *got.Live.MedianRunTime != 10*time.Minute {
		t.Fatalf("the older eval = %+v", got)
	}
}

func TestNoEvalsListNone(t *testing.T) {
	store := openStore(t)
	if evals, err := store.insights.Evals(t.Context()); err != nil || len(evals) != 0 {
		t.Fatalf("evals = %+v, err = %v", evals, err)
	}
}

// An eval counts every eval job that ended of a job some eval job ran held-out
// tests for, so one that never got to run them did not pass them. A job with
// none is not counted.
func TestHeldOutTestsCountEveryEvalJobOfAJobThatHasThem(t *testing.T) {
	c := newEvalClock(t)
	tested := createJob(t, c.store, "api:tested")
	c.run(t, tested.ID, time.Minute, 10, nil, nil, jobstest.EndedAs(jobs.Done))
	untested := createJob(t, c.store, "api:untested")
	c.run(t, untested.ID, time.Minute, 10, nil, nil, jobstest.EndedAs(jobs.Done))
	ran := func(passed bool) *runnerv1.Holdout {
		holdout := &runnerv1.Holdout{PullRequest: 7, Files: []string{"calc_test.go"}, Command: []string{"go", "test"}, Passed: passed}
		if !passed {
			holdout.ExitCode = 1
		}
		return holdout
	}
	ready := jobstest.RunEnd{State: jobs.PRReady, PRNumber: 9}.Ended()

	c.judged(t, c.trial(t, "a", tested, 1).ID, ran(true), ready)
	c.run(t, c.trial(t, "a", tested, 2).ID, time.Minute, 10, nil, nil, jobstest.EndedAs(jobs.Failed))
	c.judged(t, c.trial(t, "a", untested, 1).ID, &runnerv1.Holdout{PullRequest: 8}, ready)
	c.judged(t, c.trial(t, "a", untested, 2).ID, nil, ready)
	c.judged(t, c.trial(t, "b", tested, 1).ID, ran(false), ready)
	c.judged(t, c.trial(t, "b", tested, 2).ID, ran(true), ready)
	c.judged(t, c.trial(t, "b", untested, 1).ID, nil, ready)
	c.judged(t, c.trial(t, "b", untested, 2).ID, nil, ready)

	report, err := c.store.insights.Eval(t.Context(), "a")
	if err != nil {
		t.Fatal(err)
	}
	var got []Holdout
	for _, row := range report.Rows {
		got = append(got, row.Eval.Holdout)
	}
	if !slices.Equal(got, []Holdout{HoldoutPassed, HoldoutNone, HoldoutNone, HoldoutNone}) {
		t.Fatalf("held-out tests = %q, want the first trial of %s passed and none else ran", got, tested.ID)
	}
	if report.Candidate.HoldoutPassed != 1 || report.Candidate.HoldoutCounted != 2 || report.Live.HoldoutCounted != 0 {
		t.Fatalf("candidate = %+v, live = %+v; want 1 of the 2 eval jobs of %s passed", report.Candidate, report.Live, tested.ID)
	}

	compared, err := c.store.insights.CompareEvals(t.Context(), []string{"a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	a, b := compared.Evals[0], compared.Evals[1]
	if !slices.Equal(a.HoldoutJobs, []string{tested.ID}) || !slices.Equal(b.HoldoutJobs, []string{tested.ID}) {
		t.Fatalf("held-out jobs = %q and %q, want %s", a.HoldoutJobs, b.HoldoutJobs, tested.ID)
	}
	if a.Trials[0].HoldoutPassed != 1 || a.Trials[0].HoldoutCounted != 1 || a.Trials[1].HoldoutPassed != 0 || a.Trials[1].HoldoutCounted != 1 {
		t.Fatalf("a's trials = %+v, want 1/1 then 0/1", a.Trials)
	}
	if !slices.Equal(compared.Verdicts, []EvalVerdict{{A: "a", B: "b", By: JudgedByHoldout}}) {
		t.Fatalf("verdicts = %+v, want a tie on the held-out tests", compared.Verdicts)
	}
}
