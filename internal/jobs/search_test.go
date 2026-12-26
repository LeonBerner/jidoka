package jobs_test

// The jobs-decide check, .tsune/verify/jobs-decide/SKILL.md. A property must also reach the
// states it constrains, so a search that never gets there fails instead of passing for free.

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/runs"
)

const (
	working   = jobs.Working
	waiting   = jobs.Waiting
	prReady   = jobs.PRReady
	done      = jobs.Done
	failed    = jobs.Failed
	cancelled = jobs.Cancelled
)

// legal is written apart from Decide, so that it can catch a mistake in Decide.
var legal = map[string]map[jobs.State][]jobs.State{
	"run started":           {working: {working}},
	"run ended":             {working: {working, waiting, prReady, done, failed}},
	"cannot run":            {working: {failed}},
	"queue timed out":       {working: {failed}},
	"reply":                 {working: {working}, waiting: {waiting}, prReady: {working}, done: {working}, failed: {working}, cancelled: {working}},
	"gate approved":         {waiting: {working}},
	"gate denied":           {waiting: {cancelled}},
	"gate sent back":        {waiting: {working}},
	"gate timed out":        {waiting: {cancelled}},
	"cancel":                {working: {cancelled}, waiting: {cancelled}, prReady: {cancelled}},
	"run again":             {prReady: {working}, done: {working}, failed: {working}, cancelled: {working}},
	"pull request seen":     {prReady: {prReady, done}, failed: {failed, done}, cancelled: {cancelled}},
	"checks seen":           {prReady: {prReady, done, failed}},
	"steward requeue":       {prReady: {working}},
	"pull request comments": {prReady: {prReady, working, cancelled}, failed: {failed, working}, cancelled: {cancelled, working}},
	// The forge merged the pull request already, so a job takes the merge in any state.
	"merged by a person": {working: {working}, waiting: {waiting}, prReady: {prReady}, done: {done}, failed: {failed}, cancelled: {cancelled}},
	"merge sent":         {prReady: {prReady}},
}

var (
	start = time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	// retries are small, so the search reaches every retry path in few steps.
	retries = jobs.RetryPolicies{
		jobs.RunnerLost: {Retries: 2, Backoff: 10 * time.Second},
		jobs.RunFailed:  {Retries: 1, Backoff: time.Minute},
		jobs.UsageLimit: {Retries: 1, MaxWait: 24 * time.Hour},
	}
	steward = jobs.RetryPolicy{Retries: 1, Backoff: 5 * time.Minute}
	rounds  = jobs.RetryPolicy{Retries: 1}
	budget  = int64(300_000)
	openPR  = &jobs.PR{Number: 7, OpenedAt: start}
)

const (
	gateRun   = "run_gate"
	afterGate = "implement"
	sentTo    = "plan"
	heldStep  = "publish"
	awaited   = "j_parent"
)

var starts = []struct {
	name string
	job  jobs.Job
}{
	{"a new job", jobs.Job{State: working, UpdatedAt: start}},
	{"a new automation's job", jobs.Job{State: working, Automation: true, UpdatedAt: start}},
	{"a new eval job", jobs.Job{State: working, Eval: true, UpdatedAt: start}},
}

type move struct {
	name  string
	event func(job jobs.Job, now time.Time) (jobs.Event, time.Time)
}

func always(event func(jobs.Job) jobs.Event) func(jobs.Job, time.Time) (jobs.Event, time.Time) {
	return func(job jobs.Job, now time.Time) (jobs.Event, time.Time) { return event(job), now }
}

func ended(status runs.State, change func(*jobs.RunEnded)) func(jobs.Job, time.Time) (jobs.Event, time.Time) {
	return always(func(jobs.Job) jobs.Event {
		e := jobs.RunEnded{Run: "run", Status: status, Ending: jobs.Ending{Retry: retries}}
		if change != nil {
			change(&e)
		}
		return e
	})
}

func reported(outcome string) *runnerv1.Report {
	return &runnerv1.Report{Outcome: outcome, Summary: "Did the work."}
}

func stale(job jobs.Job) jobs.Generation {
	if job.PRStateAt == nil {
		return jobs.Generation{State: job.State, PRStateAt: &start}
	}
	return jobs.Generation{State: job.State}
}

var moves = []move{
	{"a runner takes the run", always(func(jobs.Job) jobs.Event { return jobs.RunStarted{Run: "run"} })},
	{"the runner is lost", ended(runs.Interrupted, nil)},
	{"a step fails", ended(runs.Failed, func(e *jobs.RunEnded) { e.Report = reported(runnerv1.OutcomeFailed) })},
	{"the push guard holds the run's push", ended(runs.Failed, func(e *jobs.RunEnded) {
		e.PushHeld = &jobs.PushHeld{Step: heldStep, Findings: []string{"changes protected path go.mod"}}
	})},
	{"a usage limit stops a step", ended(runs.Failed, func(e *jobs.RunEnded) {
		e.UsageLimit, e.FailedStep, e.Checkpoint, e.TimeoutLeft = &jobs.Limit{Harness: "Claude Code", ResetsAt: start.Add(2 * time.Hour)}, afterGate, true, &budget
	})},
	{"the run times out", ended(runs.TimedOut, nil)},
	// The search keeps what runs spend at zero, so the jobs it reaches stay few.
	{"a step goes over its budget", ended(runs.Failed, func(e *jobs.RunEnded) {
		e.OverBudget = &runnerv1.OverBudget{Scope: runnerv1.ScopeJob, Unit: runnerv1.UnitTokens, Limit: 100, Spent: 120, Step: afterGate}
	})},
	{"a spent budget keeps the run from starting", ended(runs.Failed, func(e *jobs.RunEnded) {
		e.Refused, e.OverBudget = "Over budget.", &runnerv1.OverBudget{Scope: runnerv1.ScopeJob, Unit: runnerv1.UnitTokens, Limit: 100, Spent: 100}
	})},
	{"the run reports nothing", ended(runs.Succeeded, func(e *jobs.RunEnded) { e.Reason = "result.json is missing" })},
	{"the control plane refuses the run", ended(runs.Failed, func(e *jobs.RunEnded) { e.Refused = "The checkpoint cannot be loaded." })},
	{"the run stops at a gate with a timeout", ended(runs.Waiting, func(e *jobs.RunEnded) {
		e.Run, e.Gate, e.TimeoutLeft = gateRun, &jobs.Pause{Step: "approve", Timeout: time.Hour}, &budget
	})},
	{"the run stops at a gate without a timeout", ended(runs.Waiting, func(e *jobs.RunEnded) {
		e.Run, e.Gate = gateRun, &jobs.Pause{Step: "approve"}
	})},
	{"the run hands its pull request over", ended(runs.Succeeded, func(e *jobs.RunEnded) {
		e.Report, e.PR = reported(runnerv1.OutcomePRReady), openPR
		e.Handover = &jobs.Handover{Watch: "watch", MergeGate: &jobs.MergeGate{Decision: "approve", Risk: "low"}}
	})},
	{"the run opens a pull request for the merge gate run", ended(runs.Succeeded, func(e *jobs.RunEnded) {
		e.Report, e.PR, e.MergeGateHead = reported(runnerv1.OutcomePRReady), openPR, "head"
	})},
	{"the run reports a pull request that is not open", ended(runs.Succeeded, func(e *jobs.RunEnded) {
		e.Report = reported(runnerv1.OutcomePRReady)
	})},
	{"the run changes nothing", ended(runs.Succeeded, func(e *jobs.RunEnded) { e.Report = reported(runnerv1.OutcomeNoChange) })},
	{"the run leaves its pull request open", ended(runs.Succeeded, func(e *jobs.RunEnded) {
		e.Report, e.PR = reported(runnerv1.OutcomeNoChange), openPR
	})},
	{"the run merges its pull request", ended(runs.Succeeded, func(e *jobs.RunEnded) {
		e.Report, e.PR = reported(runnerv1.OutcomeNoChange), &jobs.PR{Number: 7, Merged: true, OpenedAt: start, ChangedAt: start}
		e.Handover = &jobs.Handover{MergeGate: &jobs.MergeGate{Decision: "approve", Risk: "low"}}
	})},
	{"the job cannot run", always(func(jobs.Job) jobs.Event { return jobs.CannotRun{Reason: "The pipeline is gone."} })},
	{"no runner takes the run in time", always(func(jobs.Job) jobs.Event {
		return jobs.QueueTimedOut{Run: "run", Timeout: 30 * time.Minute}
	})},
	{"a person replies", always(func(jobs.Job) jobs.Event {
		return jobs.Reply{By: "ana", Comments: []jobs.Comment{{Body: "Also fix the docs."}}}
	})},
	{"a person replies while a run is going", always(func(jobs.Job) jobs.Event {
		return jobs.Reply{By: "ana", Comments: []jobs.Comment{{Body: "Also fix the docs."}}, Busy: true}
	})},
	{"a person approves the gate", always(func(jobs.Job) jobs.Event {
		return jobs.GateApproved{By: "ana", NextStep: afterGate, CheckpointRun: gateRun}
	})},
	{"a person approves the gate with no checkpoint", always(func(jobs.Job) jobs.Event {
		return jobs.GateApproved{By: "ana", NextStep: afterGate}
	})},
	{"a person denies the gate", always(func(jobs.Job) jobs.Event { return jobs.GateDenied{By: "ana"} })},
	{"a person sends the job back from the gate", always(func(jobs.Job) jobs.Event {
		return jobs.GateSentBack{By: "ana", Message: "Use the helper.", ToStep: sentTo, CheckpointRun: gateRun}
	})},
	{"a person sends the job back from the gate with no checkpoint", always(func(jobs.Job) jobs.Event {
		return jobs.GateSentBack{By: "ana", Message: "Use the helper.", ToStep: sentTo}
	})},
	{"the gate times out", func(job jobs.Job, now time.Time) (jobs.Event, time.Time) {
		if job.Gate != nil && job.Gate.TimeoutAt != nil && job.Gate.TimeoutAt.After(now) {
			now = *job.Gate.TimeoutAt
		}
		return jobs.GateTimedOut{}, now
	}},
	{"the gate times out too early", func(job jobs.Job, now time.Time) (jobs.Event, time.Time) {
		if job.Gate == nil || job.Gate.TimeoutAt == nil || !job.Gate.TimeoutAt.After(now) {
			return nil, now
		}
		return jobs.GateTimedOut{}, now
	}},
	{"a person cancels the job", always(func(jobs.Job) jobs.Event { return jobs.Cancel{By: "ana"} })},
	{"a person runs the job again", always(func(jobs.Job) jobs.Event { return jobs.RunAgain{By: "ana", Touch: jobs.TouchRerun} })},
	{"a person runs the job again from a step", always(func(jobs.Job) jobs.Event {
		return jobs.RunAgain{By: "ana", Touch: jobs.TouchRerun, FromStep: "test", CheckpointRun: "run_failed"}
	})},
	{"a person runs the job again from a step with no checkpoint", always(func(jobs.Job) jobs.Event {
		return jobs.RunAgain{By: "ana", Touch: jobs.TouchRerun, FromStep: "test"}
	})},
	{"a person allows the held push", always(func(jobs.Job) jobs.Event {
		return jobs.RunAgain{By: "ana", Touch: jobs.TouchRerun, FromStep: heldStep, CheckpointRun: "run_held", AllowHeldPush: true}
	})},
	{"a person allows the held push from another step", always(func(jobs.Job) jobs.Event {
		return jobs.RunAgain{By: "ana", Touch: jobs.TouchRerun, FromStep: "test", CheckpointRun: "run_held", AllowHeldPush: true}
	})},
	{"a person runs the job again while a run is going", always(func(jobs.Job) jobs.Event {
		return jobs.RunAgain{By: "ana", Touch: jobs.TouchRerun, Busy: true}
	})},
	{"the pull request is seen open", func(job jobs.Job, now time.Time) (jobs.Event, time.Time) {
		return jobs.PRSeen{Listed: job.Generation(), Number: 7, State: jobs.PROpen, At: now}, now
	}},
	{"the pull request is seen merged", func(job jobs.Job, now time.Time) (jobs.Event, time.Time) {
		people := 0
		return jobs.PRSeen{Listed: job.Generation(), Number: 7, State: jobs.PRMerged, At: now, PeopleCommits: &people, MergeTriggers: true}, now
	}},
	{"the pull request is seen merged with a person's commit", func(job jobs.Job, now time.Time) (jobs.Event, time.Time) {
		people := 1
		return jobs.PRSeen{Listed: job.Generation(), Number: 7, State: jobs.PRMerged, At: now, PeopleCommits: &people}, now
	}},
	{"the pull request is seen merged and its commits cannot be read", func(job jobs.Job, now time.Time) (jobs.Event, time.Time) {
		return jobs.PRSeen{Listed: job.Generation(), Number: 7, State: jobs.PRMerged, At: now}, now
	}},
	{"the pull request is seen closed", func(job jobs.Job, now time.Time) (jobs.Event, time.Time) {
		return jobs.PRSeen{Listed: job.Generation(), Number: 7, State: jobs.PRClosed, At: now}, now
	}},
	{"a stale look sees the pull request merged", func(job jobs.Job, now time.Time) (jobs.Event, time.Time) {
		return jobs.PRSeen{Listed: stale(job), Number: 7, State: jobs.PRMerged, At: now}, now
	}},
	{"the checks are seen merged", func(job jobs.Job, now time.Time) (jobs.Event, time.Time) {
		return jobs.ChecksSeen{Listed: job.Generation(), Merged: true, At: now, Message: "Merged."}, now
	}},
	{"the checks are seen failed", func(job jobs.Job, now time.Time) (jobs.Event, time.Time) {
		return jobs.ChecksSeen{Listed: job.Generation(), Failed: true, At: now, Message: "Check test failed."}, now
	}},
	{"the checks are seen still running", always(func(job jobs.Job) jobs.Event {
		return jobs.ChecksSeen{Listed: job.Generation(), Watch: "watch-2"}
	})},
	{"the checks are seen unchanged", always(func(job jobs.Job) jobs.Event {
		return jobs.ChecksSeen{Listed: job.Generation(), Watch: job.Shipping, Awaits: job.AwaitsMerge}
	})},
	{"the checks pass and the merge waits for the job that started this one", always(func(job jobs.Job) jobs.Event {
		return jobs.ChecksSeen{Listed: job.Generation(), Watch: job.Shipping, Awaits: awaited}
	})},
	{"the job that started this one merges, so the merge goes on", always(func(job jobs.Job) jobs.Event {
		return jobs.ChecksSeen{Listed: job.Generation(), Watch: job.Shipping}
	})},
	{"PR Steward runs the job again", always(func(job jobs.Job) jobs.Event {
		return jobs.StewardRequeue{Listed: job.Generation(), Retry: steward, Prompt: "Fix the failing check."}
	})},
	{"PR Steward runs the job again to fix a failed check", always(func(job jobs.Job) jobs.Event {
		return jobs.StewardRequeue{Listed: job.Generation(), Retry: steward, Prompt: "Fix the failing check.", Check: &jobs.FixingCheck{Check: "test", Watch: "watch"}}
	})},
	{"the run says the failed check is flaky", ended(runs.Succeeded, func(e *jobs.RunEnded) {
		e.Report, e.PR, e.MergeGateHead = reported(runnerv1.OutcomeNoChange), openPR, "head"
		e.Diagnosis = &jobs.Diagnosis{Cause: runnerv1.CauseFlaky, Watch: "watch-rerun", Message: "Running check test again."}
	})},
	{"the run says the failed check fails on the base branch", ended(runs.Succeeded, func(e *jobs.RunEnded) {
		e.Report, e.PR = reported(runnerv1.OutcomeNoChange), openPR
		e.Diagnosis = &jobs.Diagnosis{Cause: runnerv1.CauseFailsOnBase, Message: "Left open: check test fails on the base branch too."}
	})},
	{"PR Steward runs the job again while a run is going", always(func(job jobs.Job) jobs.Event {
		return jobs.StewardRequeue{Listed: job.Generation(), Retry: steward, Prompt: "Fix the failing check.", Busy: true}
	})},
	{"a stale look has PR Steward run the job again", always(func(job jobs.Job) jobs.Event {
		return jobs.StewardRequeue{Listed: stale(job), Retry: steward, Prompt: "Fix the failing check."}
	})},
	{"a person asks for changes on the pull request", commented(jobs.PRFix, false, nil)},
	{"a person stops the job on the pull request", commented(jobs.PRStop, false, nil)},
	{"a person retries the job on the pull request", commented(jobs.PRRetry, false, nil)},
	{"a person asks for changes while a run is going", commented(jobs.PRFix, false, func(_ jobs.Job, e *jobs.PRComments) { e.Busy = true })},
	{"a review bot asks for changes", commented(jobs.PRFix, true, nil)},
	{"a review bot stops the job", commented(jobs.PRStop, true, nil)},
	{"a stale look reads a person's comment", commented(jobs.PRFix, false, func(job jobs.Job, e *jobs.PRComments) { e.Listed = stale(job) })},
	{"a comment is read again", commented(jobs.PRFix, false, func(job jobs.Job, e *jobs.PRComments) {
		if job.PRReadThrough != nil {
			e.Through = *job.PRReadThrough
		}
	})},
	{"a person merges the pull request from Tsune", always(func(jobs.Job) jobs.Event {
		return jobs.Merged{By: "ana", User: "u-ana", Number: 7, Head: "head"}
	})},
	{"a person sends a merge from Tsune", always(func(jobs.Job) jobs.Event {
		return jobs.MergeSent{By: "ana", User: "u-ana", Number: 7, Head: "head"}
	})},
}

func commented(act jobs.PRAct, bot bool, change func(jobs.Job, *jobs.PRComments)) func(jobs.Job, time.Time) (jobs.Event, time.Time) {
	return func(job jobs.Job, now time.Time) (jobs.Event, time.Time) {
		e := jobs.PRComments{Listed: job.Generation(), CommentBatch: jobs.CommentBatch{Through: now, Act: act, By: "ana", Retry: rounds}}
		if bot {
			e.By, e.Bot = "lint[bot]", true
		}
		if change != nil {
			change(job, &e)
		}
		return e, now
	}
}

type node struct {
	job      jobs.Job
	now      time.Time
	resuming *resumption
	path     []string
}

type resumption struct{ step, checkpoint string }

type step struct {
	from    node
	event   jobs.Event
	now     time.Time
	next    jobs.Job
	effects []jobs.Effect
	err     error
}

type property struct {
	name    string
	check   func(step) string
	witness func(step) bool
	reaches string
}

var properties = []property{
	{"no illegal transition is accepted", legalStep, refused, "an event a job must refuse"},
	{"a resumed gate keeps its checkpoint", keepsCheckpoint, retriesResumption, "a retry of a run that resumes from an approved gate"},
	{"a rerun ends active work", endsActiveWork, rerunsShipping, "a rerun of a job whose pull request waits to merge on the merge gate's verdict"},
	{"a reply reaches a run", reachesRun, wouldEndUnread, "a run that ends while a reply waits and would end the job"},
	{"a held push waits for a person", waitsForAPerson, allowsPush, "a person allowing a held push"},
	{"a run over budget never retries", neverRetriesOverBudget, goesOverBudget, "a run that goes over its budget with a retry left"},
	{"a comment acts once, and a bot within its rounds", actsOnce, pastItsRounds, "a review bot asking for changes past its rounds"},
	{"a verdict counts once, and only when a person answers it", countsOnce, answersVerdict, "a person answering the merge gate's verdict"},
	{"a diagnosis follows only a fix run", followsAFixRun, diagnoses, "a fix run whose agent said its check is flaky"},
	{"a held merge waits until a look ends the wait", waitsForALook, endsAWait, "a look that ends a wait for another job's merge"},
	{"a sent merge lasts until it counts", lastsUntilItCounts, countsASentMerge, "a person's merge that Tsune sent before it counted"},
}

// The forge can merge a pull request and lose its answer. So a merge that a person sent stays on a
// job in review or done. Only the merge that counts as theirs drops it there.
func lastsUntilItCounts(s step) string {
	if s.err != nil {
		return ""
	}
	before, after := s.from.job.SentMerge, s.next.SentMerge
	_, sent := s.event.(jobs.MergeSent)
	_, merged := s.event.(jobs.Merged)
	kept := (s.next.State == prReady || s.next.State == done) && s.next.PRNumber == s.from.job.PRNumber
	switch {
	case !sent && after != nil && !reflect.DeepEqual(before, after):
		return fmt.Sprintf("%q changed the merge that a person sent", s.event)
	case before != nil && after == nil && kept && !merged:
		return fmt.Sprintf("%q dropped the merge that a person sent from a %s job", s.event, s.next.State)
	}
	return ""
}

func countsASentMerge(s step) bool {
	_, merged := s.event.(jobs.Merged)
	return merged && s.err == nil && s.from.job.SentMerge != nil
}

// Only the engine knows whether the job that started this one merged. So while the job still waits
// to merge, only the engine's look at the checks starts or ends the wait.
func waitsForALook(s step) string {
	if s.err != nil {
		return ""
	}
	before, after := s.from.job.AwaitsMerge, s.next.AwaitsMerge
	_, look := s.event.(jobs.ChecksSeen)
	switch {
	case after != "" && (s.next.HoldsPlace || inTurn(s.next)):
		return fmt.Sprintf("a %s job holds a place while its merge waits for another job", s.next.State)
	case after != before && !look && s.next.State == prReady && s.next.Shipping != "":
		return fmt.Sprintf("%q changed the job a merge waits for from %q to %q", s.event, before, after)
	}
	return ""
}

func endsAWait(s step) bool {
	_, look := s.event.(jobs.ChecksSeen)
	return look && s.err == nil && s.from.job.AwaitsMerge != "" && s.next.AwaitsMerge == "" && s.next.State == prReady
}

func followsAFixRun(s step) string {
	if s.err != nil {
		return ""
	}
	if s.next.FixingCheck != nil && !inTurn(s.next) {
		return fmt.Sprintf("a %s job keeps the check it was sent to fix", s.next.State)
	}
	if s.next.FixingCheck != nil && s.from.job.FixingCheck == nil {
		if e, ok := s.event.(jobs.StewardRequeue); !ok || e.Check == nil {
			return fmt.Sprintf("%s gave the job a check to fix", s.event)
		}
	}
	if _, ok := s.event.(jobs.GateSentBack); ok && s.next.FixingCheck != nil {
		return "a job that a person sent back keeps the check it was sent to fix"
	}
	e, ok := s.event.(jobs.RunEnded)
	if !ok || e.Diagnosis == nil {
		return ""
	}
	took := s.from.job.FixingCheck != nil && e.Status == runs.Succeeded && !s.from.job.Replied
	switch {
	case !took && e.Diagnosis.Watch != "" && s.next.Shipping == e.Diagnosis.Watch:
		return "a run no PR Steward turn sent to fix a check went back to watching its pull request"
	case took && (s.next.State != prReady || s.next.MergeGateHead != "" || s.next.Shipping != e.Diagnosis.Watch):
		return fmt.Sprintf("a diagnosed fix run left a %s job watching %q with merge gate head %q", s.next.State, s.next.Shipping, s.next.MergeGateHead)
	}
	return ""
}

func diagnoses(s step) bool {
	e, ok := s.event.(jobs.RunEnded)
	return ok && s.err == nil && e.Diagnosis != nil && e.Diagnosis.Watch != "" && s.from.job.FixingCheck != nil && s.next.Shipping == e.Diagnosis.Watch
}

const maxStates = 200_000

// raceDetector is set in race_test.go when the tests run with -race.
var raceDetector bool

func TestDecideHoldsOnEveryBoundedSequence(t *testing.T) {
	// The search calls Decide, a pure function, from one goroutine, so the race detector finds
	// nothing in it and only makes it ten times slower. The formal checks
	// (`just verify-jobs-decide`) run it without -race.
	if raceDetector {
		t.Skip("the race detector adds nothing to a search on one goroutine; run it without -race")
	}
	if testing.Short() {
		t.Skip("the search is too slow for the unit tier; run it with just verify-jobs-decide")
	}
	result := explore()
	if result.violation != "" {
		t.Fatal(result.violation)
	}
	if result.states >= maxStates {
		t.Fatalf("the search stopped at %d states before it reached a fixed point", result.states)
	}
	for _, p := range properties {
		if result.witnesses[p.name] == 0 {
			t.Errorf("%s holds vacuously: the search never reached %s", p.name, p.reaches)
		}
	}
	for event, from := range legal {
		for state := range from {
			if !result.taken[event][state] {
				t.Errorf("no illegal transition is accepted holds vacuously for %q in a %s job: the search never took it", event, state)
			}
		}
	}
	t.Logf("%d states, %d steps; witnesses %v", result.states, result.steps, result.witnesses)
}

type searched struct {
	states, steps int
	violation     string
	witnesses     map[string]int
	taken         map[string]map[jobs.State]bool
}

// The search is breadth first, so the violation that it stops at comes with one of the shortest
// paths to it.
func explore() searched {
	result := searched{witnesses: map[string]int{}, taken: map[string]map[jobs.State]bool{}}
	seen := map[string]bool{}
	var queue []node
	visit := func(n node) {
		key := shape(n)
		if !seen[key] && len(seen) < maxStates {
			seen[key] = true
			queue = append(queue, n)
		}
	}
	for _, s := range starts {
		visit(node{job: s.job, now: start, path: []string{s.name}})
	}
	for len(queue) > 0 {
		n := queue[0]
		queue = queue[1:]
		for _, m := range slices.Concat(moves, gateRunMoves) {
			event, now := m.event(n.job, n.now.Add(time.Minute))
			if event == nil {
				continue
			}
			next, effects, err := jobs.Decide(n.job, event, now)
			s := step{from: n, event: event, now: now, next: next, effects: effects, err: err}
			result.steps++
			for _, p := range properties {
				if p.witness(s) {
					result.witnesses[p.name]++
				}
				if violation := p.check(s); violation != "" {
					result.violation = fmt.Sprintf("%s: %s\n  after: %s, then %s", p.name, violation, strings.Join(n.path, ", then "), m.name)
					return result
				}
			}
			if err != nil {
				continue
			}
			if result.taken[event.String()] == nil {
				result.taken[event.String()] = map[jobs.State]bool{}
			}
			result.taken[event.String()][n.job.State] = true
			visit(node{job: next, now: now, resuming: resumingAfter(s), path: append(slices.Clip(n.path), m.name)})
		}
	}
	result.states = len(seen)
	return result
}

func legalStep(s step) string {
	job, name := s.from.job, s.event.String()
	if s.err != nil {
		var illegal *jobs.IllegalError
		switch {
		case !errors.As(s.err, &illegal):
			return fmt.Sprintf("a %s job refused %q with %v, which is not an *IllegalError", job.State, name, s.err)
		case illegal.From != job.State:
			return fmt.Sprintf("a %s job refused %q as a %s job", job.State, name, illegal.From)
		case !reflect.DeepEqual(s.next, job) || s.effects != nil:
			return fmt.Sprintf("a %s job refused %q but changed or returned effects %v", job.State, name, s.effects)
		}
		return ""
	}
	to, allowed := legal[name][job.State]
	switch {
	case !allowed:
		return fmt.Sprintf("a %s job took %q", job.State, name)
	case !slices.Contains(to, s.next.State):
		return fmt.Sprintf("%q moved a %s job to %s", name, job.State, s.next.State)
	}
	if why := mustRefuse(job, s.event, s.now); why != "" {
		return fmt.Sprintf("a %s job took %q %s", job.State, name, why)
	}
	return wellFormed(s.next)
}

func refused(s step) bool { return s.err != nil && mustRefuse(s.from.job, s.event, s.now) != "" }

func mustRefuse(job jobs.Job, event jobs.Event, now time.Time) string {
	following := job.PRState == "" || job.PRState == jobs.PROpen
	switch e := event.(type) {
	case jobs.GateApproved, jobs.GateDenied, jobs.GateSentBack:
		return mustRefuseAtGate(job, event)
	case jobs.GateTimedOut:
		if job.Gate == nil || job.Gate.TimeoutAt == nil || job.Gate.TimeoutAt.After(now) {
			return "before its gate's timeout"
		}
	case jobs.Reply:
		if e.Busy && !inTurn(job) {
			return "while a run is going"
		}
	case jobs.RunAgain:
		switch {
		case e.Busy:
			return "while a run is going"
		case e.FromStep != "" && e.CheckpointRun == "":
			return "from a step with no checkpoint"
		case e.AllowHeldPush && (job.PushHeld == nil || job.PushHeld.Step != e.FromStep):
			return "allowing a push that was not held at its step"
		}
	case jobs.PRSeen:
		switch {
		case !sameGeneration(e.Listed, job.Generation()):
			return "from a look listed before the job changed"
		case !following:
			return "for a pull request it no longer follows"
		}
	case jobs.ChecksSeen:
		switch {
		case !sameGeneration(e.Listed, job.Generation()):
			return "from a look listed before the job changed"
		case job.Shipping == "":
			return "while nothing waits to merge"
		case !e.Merged && !e.Failed && e.Watch == job.Shipping && e.Awaits == job.AwaitsMerge:
			return "that changes nothing"
		}
	case jobs.Merged:
		if job.PRNumber != e.Number {
			return "for a pull request that is not its own"
		}
	case jobs.PRComments:
		switch {
		case !sameGeneration(e.Listed, job.Generation()):
			return "from a look listed before the job changed"
		case !following:
			return "on a pull request it no longer follows"
		case e.Busy && e.Act != jobs.PRStop:
			return "while a run is going"
		case e.Bot && (e.Act != jobs.PRFix || job.State != prReady):
			return "from a bot that may only ask for changes to a job in review"
		case job.PRReadThrough != nil && !e.Through.After(*job.PRReadThrough):
			return "that it read before"
		}
	case jobs.StewardRequeue:
		switch {
		case !sameGeneration(e.Listed, job.Generation()):
			return "from a look listed before the job changed"
		case job.Shipping == "":
			return "while nothing waits to merge"
		case e.Busy:
			return "while a run is going"
		case job.Retried[jobs.ChecksFailed] >= e.Retry.Retries:
			return "past PR Steward's retries"
		}
	}
	return ""
}

func sameGeneration(a, b jobs.Generation) bool {
	sameTime := a.PRStateAt == nil && b.PRStateAt == nil || a.PRStateAt != nil && b.PRStateAt != nil && a.PRStateAt.Equal(*b.PRStateAt)
	return a.State == b.State && sameTime
}

func wellFormed(job jobs.Job) string {
	liveGate := job.Gate != nil && job.Gate.WaitingSince != nil
	resumes := job.ResumeFromStep != "" || job.ResumeCheckpointRun != ""
	switch {
	case (job.State == waiting) != liveGate:
		return fmt.Sprintf("a %s job has a live gate: %v", job.State, liveGate)
	case liveGate != (job.Gate != nil && job.Gate.Run != ""):
		return fmt.Sprintf("a %s job has a live gate: %v, and its gate is %+v, so the gate names no run or an old one", job.State, liveGate, job.Gate)
	case resumes && job.State != working:
		return fmt.Sprintf("a %s job resumes from %q", job.State, job.ResumeFromStep)
	case job.MergeGateHead != "" && job.State != working:
		return fmt.Sprintf("a %s job waits for a merge gate run", job.State)
	case job.MergeGateHead != "" && resumes:
		return "a job both resumes and waits for a merge gate run"
	case job.RetryAt != nil && job.State != working:
		return fmt.Sprintf("a %s job waits to retry", job.State)
	case job.UsageLimit != nil && job.RetryAt == nil:
		return "a job waits for a usage limit with no time to retry"
	case job.Shipping != "" && job.State != prReady:
		return fmt.Sprintf("a %s job waits to merge", job.State)
	case job.AwaitsMerge != "" && job.Shipping == "":
		return fmt.Sprintf("a %s job waits for another job's merge with no merge of its own to wait", job.State)
	case job.SentMerge != nil && job.State != prReady && job.State != done:
		return fmt.Sprintf("a %s job keeps a merge that a person sent", job.State)
	case job.PushHeld != nil && job.State != failed:
		return fmt.Sprintf("a %s job has a held push", job.State)
	case job.PushAllowedBy != "" && (job.State != working || job.ResumeFromStep == ""):
		return fmt.Sprintf("a %s job that resumes from %q has its push allowed", job.State, job.ResumeFromStep)
	case (job.PushAllowedBy == "") != (len(job.PushAllowed) == 0):
		return fmt.Sprintf("%q allowed a push with the findings %q", job.PushAllowedBy, job.PushAllowed)
	case job.Replied && !inTurn(job):
		return fmt.Sprintf("a reply waits on a %s job", job.State)
	}
	return ""
}

func keepsCheckpoint(s step) string {
	if s.err != nil {
		return ""
	}
	drops := slices.ContainsFunc(s.effects, func(effect jobs.Effect) bool {
		_, ok := effect.(jobs.DropCheckpoints)
		return ok
	})
	if e, ok := s.event.(jobs.RunEnded); ok && e.Status == runs.Waiting && s.next.State == waiting &&
		slices.Contains(s.effects, jobs.Effect(jobs.DropCheckpoints{})) {
		return "the run that stopped at the gate dropped its own checkpoint"
	}
	if s.from.job.State == waiting && s.next.State == waiting && drops {
		return fmt.Sprintf("%q dropped a checkpoint while the job waits at its gate", s.event)
	}
	want := s.from.resuming
	if decided := resumesFromGate(s.event); decided != nil {
		want = decided
	} else if !continuesResumption(s) {
		return ""
	} else if moved := waitsOutLimit(s); moved != nil && want != nil {
		want = moved
	}
	if want == nil {
		return ""
	}
	if drops {
		return fmt.Sprintf("%q dropped a checkpoint before the resumed run settled", s.event)
	}
	if s.next.ResumeFromStep != want.step || s.next.ResumeCheckpointRun != want.checkpoint {
		return fmt.Sprintf("after %q the job resumes from %q with checkpoint %q, not from %q with %q",
			s.event, s.next.ResumeFromStep, s.next.ResumeCheckpointRun, want.step, want.checkpoint)
	}
	return ""
}

func continuesResumption(s step) bool {
	if s.err != nil || s.next.State != working {
		return false
	}
	switch e := s.event.(type) {
	case jobs.RunStarted:
		return true
	case jobs.Reply:
		return inTurn(s.from.job)
	case jobs.RunEnded:
		return (e.Status == runs.Interrupted || e.Status == runs.Failed || e.Status == runs.TimedOut) && !wouldEndUnread(s)
	}
	return false
}

func resumesFromGate(event jobs.Event) *resumption {
	switch e := event.(type) {
	case jobs.GateApproved:
		return &resumption{e.NextStep, e.CheckpointRun}
	case jobs.GateSentBack:
		return &resumption{e.ToStep, e.CheckpointRun}
	}
	return nil
}

func resumingAfter(s step) *resumption {
	if decided := resumesFromGate(s.event); decided != nil {
		return decided
	}
	if !continuesResumption(s) || s.from.resuming == nil {
		return nil
	}
	if moved := waitsOutLimit(s); moved != nil {
		return moved
	}
	return s.from.resuming
}

func waitsOutLimit(s step) *resumption {
	e, ok := s.event.(jobs.RunEnded)
	if !ok || e.UsageLimit == nil || !e.Checkpoint || s.next.UsageLimit == nil {
		return nil
	}
	return &resumption{e.FailedStep, e.Run}
}

func retriesResumption(s step) bool {
	_, ended := s.event.(jobs.RunEnded)
	return ended && s.from.resuming != nil && continuesResumption(s)
}

func endsActiveWork(s step) string {
	if s.err != nil || !isRerun(s) {
		return ""
	}
	job := s.next
	var left []string
	if job.Shipping != "" {
		left = append(left, "a merge waiting on checks")
	}
	if job.AwaitsMerge != "" {
		left = append(left, "a merge waiting for another job")
	}
	if job.MergeGateDecision != "" || job.MergeGateRisk != "" || job.MergeGateReason != "" {
		left = append(left, "the merge gate's verdict")
	}
	if job.MergeGateHead != "" {
		left = append(left, "a merge gate run")
	}
	if job.Gate != nil && (job.Gate.WaitingSince != nil || job.Gate.TimeoutAt != nil) {
		left = append(left, "an open gate")
	}
	if job.Retried[jobs.RunnerLost] != 0 || job.Retried[jobs.RunFailed] != 0 || job.Retried[jobs.UsageLimit] != 0 {
		left = append(left, "the retries the turn before counted")
	}
	// PR Steward's run waits on PR Steward's own backoff, which is no work of the turn before.
	_, steward := s.event.(jobs.StewardRequeue)
	if e, ok := s.event.(jobs.PRComments); ok && e.Bot {
		steward = true
	}
	if job.RetryAt != nil && !steward {
		left = append(left, "a retry waiting on its backoff")
	}
	var step, checkpoint string
	if e, ok := s.event.(jobs.RunAgain); ok {
		step, checkpoint = e.FromStep, e.CheckpointRun
	}
	if job.ResumeFromStep != step || job.ResumeCheckpointRun != checkpoint {
		left = append(left, fmt.Sprintf("a resume from %q with checkpoint %q", job.ResumeFromStep, job.ResumeCheckpointRun))
	}
	if len(left) > 0 {
		return fmt.Sprintf("%q on a %s job left %s", s.event, s.from.job.State, strings.Join(left, ", "))
	}
	return ""
}

// A gate approval is no rerun: it resumes the turn the gate paused.
func isRerun(s step) bool {
	switch e := s.event.(type) {
	case jobs.RunAgain, jobs.StewardRequeue:
		return true
	case jobs.PRComments:
		return e.Act != jobs.PRStop && s.next.State == working
	case jobs.Reply:
		return !inTurn(s.from.job)
	case jobs.RunEnded:
		return wouldEndUnread(s)
	}
	return false
}

func inTurn(job jobs.Job) bool { return job.State == working || job.State == waiting }

func readsReply(job jobs.Job) bool {
	return job.State == working && job.MergeGateHead == "" || job.State == waiting
}

func reachesRun(s step) string {
	if s.err != nil {
		return ""
	}
	from, next := s.from.job, s.next
	if _, ok := s.event.(jobs.Reply); ok {
		switch {
		case slices.ContainsFunc(s.effects, func(effect jobs.Effect) bool { _, ok := effect.(jobs.StopRuns); return ok }):
			return fmt.Sprintf("a reply to a %s job stopped its run", from.State)
		case inTurn(from) && next.State != from.State:
			return fmt.Sprintf("a reply moved a %s job to %s", from.State, next.State)
		case inTurn(from) && !next.Replied:
			return fmt.Sprintf("a reply to a %s job does not wait for its next run", from.State)
		}
		return ""
	}
	if !from.Replied {
		return ""
	}
	switch s.event.(type) {
	case jobs.RunEnded:
		fresh := next.State == working && next.MergeGateHead == "" && next.ResumeFromStep == "" && next.ResumeCheckpointRun == ""
		if next.Replied && !readsReply(next) || !next.Replied && !fresh {
			return fmt.Sprintf("a run that ended while a reply waited left a %s job with no run to read it (merge gate run %q, resume from %q, reply waiting %v)", next.State, next.MergeGateHead, next.ResumeFromStep, next.Replied)
		}
	case jobs.RunStarted:
		if reads := from.MergeGateHead == ""; next.Replied == reads {
			return fmt.Sprintf("a runner took a run that reads the log: %v, and the reply still waits: %v", reads, next.Replied)
		}
	default:
		if inTurn(next) && !next.Replied {
			return fmt.Sprintf("%q dropped a reply while the job's turn goes on", s.event)
		}
	}
	return ""
}

func waitsForAPerson(s step) string {
	if s.err != nil {
		return ""
	}
	if e, ok := s.event.(jobs.RunEnded); ok && e.PushHeld != nil && !s.from.job.Replied {
		if s.next.State != failed || s.next.PushHeld == nil {
			return fmt.Sprintf("a held push left a %s job with held push %v", s.next.State, s.next.PushHeld)
		}
	}
	if s.next.PushAllowedBy == "" || allowsPush(s) {
		return ""
	}
	if s.from.job.PushAllowedBy == "" || s.next.ResumeFromStep != s.from.job.ResumeFromStep || s.next.ResumeCheckpointRun != s.from.job.ResumeCheckpointRun {
		return fmt.Sprintf("%q let a push through that nobody allowed", s.event)
	}
	return ""
}

func actsOnce(s step) string {
	if s.err != nil {
		return ""
	}
	before, after := s.from.job.PRReadThrough, s.next.PRReadThrough
	e, ok := s.event.(jobs.PRComments)
	if !ok {
		if before != after {
			return fmt.Sprintf("%q moved what was read of the comments", s.event)
		}
		return ""
	}
	switch used := s.from.job.Retried[jobs.ReviewRequested]; {
	case after == nil || !after.Equal(e.Through):
		return fmt.Sprintf("comments read through %s left the job at %v, so they act again", e.Through, after)
	case e.Bot && s.next.State == working && used >= e.Retry.Retries:
		return fmt.Sprintf("a bot ran the job again after %d of %d rounds", used, e.Retry.Retries)
	case e.Bot && s.next.State != working && s.next.Shipping != "":
		return "a pull request left for a person still waits to merge by itself"
	}
	return ""
}

func answered(s step) int {
	before, after := s.from.job.Agreement, s.next.Agreement
	return after.Agreed + after.TooLoose + after.TooStrict - before.Agreed - before.TooLoose - before.TooStrict
}

func countsOnce(s step) string {
	if s.err != nil {
		return ""
	}
	counted := answered(s)
	ended, _ := s.event.(jobs.RunEnded)
	comments, _ := s.event.(jobs.PRComments)
	checks, _ := s.event.(jobs.ChecksSeen)
	_, steward := s.event.(jobs.StewardRequeue)
	switch {
	case counted != 0 && counted != 1:
		return fmt.Sprintf("%q counted %d verdicts", s.event, counted)
	case counted == 1 && s.from.job.MergeGateAt == nil:
		return fmt.Sprintf("%q counted a verdict that was not waiting", s.event)
	case counted == 1 && s.next.MergeGateAt != nil:
		return fmt.Sprintf("%q counted a verdict that still waits", s.event)
	case counted == 1 && (ended.Run != "" || comments.Bot || checks.Merged || steward):
		return fmt.Sprintf("%q counted a verdict no person answered", s.event)
	case s.next.MergeGateAt != nil && (s.next.MergeGateDecision == "" || inTurn(s.next) || s.next.Eval):
		return fmt.Sprintf("after %q a %s job waits for an answer to a verdict it does not have", s.event, s.next.State)
	}
	return ""
}

func answersVerdict(s step) bool { return s.err == nil && answered(s) == 1 }

func pastItsRounds(s step) bool {
	e, ok := s.event.(jobs.PRComments)
	return ok && s.err == nil && e.Bot && s.next.State == prReady
}

func neverRetriesOverBudget(s step) string {
	if s.err != nil {
		return ""
	}
	if e, ok := s.event.(jobs.RunEnded); ok && e.OverBudget != nil && !s.from.job.Replied {
		if s.next.State != failed || s.next.OverBudget == nil || s.next.Retried != s.from.job.Retried {
			return fmt.Sprintf("a run over budget left a %s job, over budget %v, retried %v from %v", s.next.State, s.next.OverBudget, s.next.Retried, s.from.job.Retried)
		}
	}
	if s.next.OverBudget != nil && s.next.State != failed {
		return fmt.Sprintf("a %s job is still over budget", s.next.State)
	}
	return ""
}

func goesOverBudget(s step) bool {
	e, ok := s.event.(jobs.RunEnded)
	return ok && s.err == nil && e.OverBudget != nil && e.Refused == "" && s.from.job.Retried[jobs.RunFailed] < retries[jobs.RunFailed].Retries
}

func allowsPush(s step) bool {
	e, ok := s.event.(jobs.RunAgain)
	return ok && s.err == nil && e.AllowHeldPush
}

func wouldEndUnread(s step) bool {
	if _, ended := s.event.(jobs.RunEnded); !ended || s.err != nil || !s.from.job.Replied {
		return false
	}
	unreplied := s.from.job
	unreplied.Replied = false
	next, _, err := jobs.Decide(unreplied, s.event, s.now)
	return err == nil && !readsReply(next)
}

func rerunsShipping(s step) bool {
	return s.err == nil && isRerun(s) && s.from.job.Shipping != "" && s.from.job.MergeGateDecision != ""
}

// shape reduces each time to whether it is set. Decide reads the clock only to time a gate out,
// and the gate's move picks its own time. The agreement counts are left out: they only grow, and
// Decide never reads them.
func shape(n node) string {
	var b strings.Builder
	job := n.job
	job.Agreement = jobs.Agreement{}
	if gate := job.Gate; gate != nil {
		job.Gate = &jobs.Gate{Run: gate.Run, Step: gate.Step, Message: gate.Message, Details: gate.Details, WaitingSince: gate.WaitingSince, TimeoutAt: gate.TimeoutAt}
	}
	write(&b, reflect.ValueOf(job))
	write(&b, reflect.ValueOf(n.resuming))
	return b.String()
}

func write(b *strings.Builder, v reflect.Value) {
	switch {
	case v.Type() == reflect.TypeFor[time.Time]() && v.Interface().(time.Time).IsZero():
		b.WriteString("0")
	case v.Type() == reflect.TypeFor[time.Time]():
		b.WriteString("t")
	case v.Kind() == reflect.Pointer && v.IsNil():
		b.WriteString("nil")
	case v.Kind() == reflect.Pointer:
		write(b, v.Elem())
	case v.Kind() == reflect.Struct:
		b.WriteString("{")
		for i := range v.NumField() {
			write(b, v.Field(i))
			b.WriteString(" ")
		}
		b.WriteString("}")
	case v.Kind() == reflect.Array:
		for i := range v.Len() {
			write(b, v.Index(i))
			b.WriteString(" ")
		}
	default:
		fmt.Fprintf(b, "%q", fmt.Sprint(v))
	}
}
