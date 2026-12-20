package jobs_test

// The jobs-decide check, .jidoka/verify/jobs-decide/SKILL.md. It searches every sequence of
// events a job can take, breadth first to a fixed point. It calls the real Decide at each step and
// checks the properties below on every step. A property must also reach the states it constrains,
// so a search that never gets there fails instead of passing for free.

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/runs"
)

const (
	working   = jobs.Working
	waiting   = jobs.Waiting
	prReady   = jobs.PRReady
	done      = jobs.Done
	failed    = jobs.Failed
	cancelled = jobs.Cancelled
)

// legal is the job state table as a person reads it, written apart from Decide. For each event, it
// gives the states a job may take it in and the states it may move to from each.
var legal = map[string]map[jobs.State][]jobs.State{
	"run started":       {working: {working}},
	"run ended":         {working: {working, waiting, prReady, done, failed}},
	"cannot run":        {working: {failed}},
	"queue timed out":   {working: {failed}},
	"reply":             {working: {working}, waiting: {waiting}, prReady: {working}, done: {working}, failed: {working}, cancelled: {working}},
	"gate approved":     {waiting: {working}},
	"gate denied":       {waiting: {cancelled}},
	"gate timed out":    {waiting: {cancelled}},
	"cancel":            {working: {cancelled}, waiting: {cancelled}, prReady: {cancelled}},
	"run again":         {prReady: {working}, done: {working}, failed: {working}, cancelled: {working}},
	"pull request seen": {prReady: {prReady, done}, failed: {failed, done}, cancelled: {cancelled}},
	"checks seen":       {prReady: {prReady, done, failed}},
	"steward requeue":   {prReady: {working}},
	// A bot's comment past its rounds and a stop of a job that ended leave the job where it is.
	"pull request comments": {prReady: {prReady, working, cancelled}, failed: {failed, working}, cancelled: {cancelled, working}},
	// The forge merged the pull request already, so a job that has it takes the merge in any
	// state. Only Jidoka seeing it moves the job.
	"merged by a person": {working: {working}, waiting: {waiting}, prReady: {prReady}, done: {done}, failed: {failed}, cancelled: {cancelled}},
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
	// gateRun is the run that stops at a gate, whose checkpoint an approved job resumes from.
	gateRun   = "run_gate"
	afterGate = "implement"
	heldStep  = "publish"
)

// starts are the jobs the search begins from: new jobs as CreateJob makes them.
var starts = []struct {
	name string
	job  jobs.Job
}{
	{"a new job", jobs.Job{State: working, UpdatedAt: start}},
	{"a new automation's job", jobs.Job{State: working, Automation: true, UpdatedAt: start}},
	{"a new eval job", jobs.Job{State: working, Eval: true, UpdatedAt: start}},
}

// A move is one event the search tries on every job: the event for the job at a time, and the
// time it happens. A nil event does not apply to the job.
type move struct {
	name  string
	event func(job jobs.Job, now time.Time) (jobs.Event, time.Time)
}

func always(event func(jobs.Job) jobs.Event) func(jobs.Job, time.Time) (jobs.Event, time.Time) {
	return func(job jobs.Job, now time.Time) (jobs.Event, time.Time) { return event(job), now }
}

func ended(status runs.State, change func(*jobs.RunEnded)) func(jobs.Job, time.Time) (jobs.Event, time.Time) {
	return always(func(jobs.Job) jobs.Event {
		e := jobs.RunEnded{Run: "run", Status: status, Retry: retries}
		if change != nil {
			change(&e)
		}
		return e
	})
}

func reported(outcome string) *runnerv1.Report {
	return &runnerv1.Report{Outcome: outcome, Summary: "Did the work."}
}

// stale is a generation the job is not in, as a look listed before the job last changed sees it.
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
	{"a person merges the pull request from Jidoka", always(func(jobs.Job) jobs.Event {
		return jobs.Merged{By: "ana", User: "u-ana", Number: 7, Head: "head"}
	})},
}

func commented(act jobs.PRAct, bot bool, change func(jobs.Job, *jobs.PRComments)) func(jobs.Job, time.Time) (jobs.Event, time.Time) {
	return func(job jobs.Job, now time.Time) (jobs.Event, time.Time) {
		e := jobs.PRComments{Listed: job.Generation(), Through: now, Act: act, By: "ana", Retry: rounds}
		if bot {
			e.By, e.Bot = "lint[bot]", true
		}
		if change != nil {
			change(job, &e)
		}
		return e, now
	}
}

// A node is a job the search reached, with the gate approval whose resumed run is still to
// come, and the moves that led there.
type node struct {
	job      jobs.Job
	now      time.Time
	resuming *resumption
	path     []string
}

// resumption is where an approved gate's job resumes: the step after the gate, from the
// checkpoint the run that stopped there saved.
type resumption struct{ step, checkpoint string }

type step struct {
	from    node
	event   jobs.Event
	now     time.Time
	next    jobs.Job
	effects []jobs.Effect
	err     error
}

// A property says what is wrong with a step, or "", and whether the step reaches the states
// the property constrains.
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
}

// followsAFixRun checks that only PR Steward's run for a failed check keeps that check, and only
// while its turn lasts. It also checks that a run's diagnosis moves the job only when it ends that
// run. The diagnosis moves the job back to its pull request with no merge gate run. The job
// watches the pull request again only when the diagnosis says to.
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

// diagnoses reports a fix run that ends on its agent's word that the check is flaky.
func diagnoses(s step) bool {
	e, ok := s.event.(jobs.RunEnded)
	return ok && s.err == nil && e.Diagnosis != nil && e.Diagnosis.Watch != "" && s.from.job.FixingCheck != nil && s.next.Shipping == e.Diagnosis.Watch
}

// maxStates bounds the search. It reaches a fixed point far below it.
const maxStates = 200_000

// raceDetector is set in race_test.go when the tests run with -race.
var raceDetector bool

func TestDecideHoldsOnEveryBoundedSequence(t *testing.T) {
	// The search calls Decide, a pure function, from one goroutine, so the race detector finds
	// nothing in it and only makes it ten times slower. `just test-unit` and the formal checks
	// (`just verify-jobs-decide`) run it without -race.
	if raceDetector {
		t.Skip("the race detector adds nothing to a search on one goroutine; run it without -race")
	}
	result := explore()
	if result.states >= maxStates {
		t.Fatalf("the search stopped at %d states before it reached a fixed point", result.states)
	}
	for _, p := range properties {
		if violation, ok := result.violations[p.name]; ok {
			t.Errorf("%s: %s", p.name, violation)
		}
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
	violations    map[string]string
	witnesses     map[string]int
	taken         map[string]map[jobs.State]bool
}

// explore runs the search: every move on every job reached, breadth first. So the first
// violation found for a property comes with one of the shortest paths to it.
func explore() searched {
	result := searched{violations: map[string]string{}, witnesses: map[string]int{}, taken: map[string]map[jobs.State]bool{}}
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
		for _, m := range moves {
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
				if _, found := result.violations[p.name]; found {
					continue
				}
				if violation := p.check(s); violation != "" {
					result.violations[p.name] = fmt.Sprintf("%s\n  after: %s, then %s", violation, strings.Join(n.path, ", then "), m.name)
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

// legalStep checks the job state table. A refused event is an *IllegalError that leaves the job
// as it was and returns no effects. A taken event is one the table allows from the job's state.
// It moves to a state the table allows, is not one the job must refuse, and reaches a well-formed
// job.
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

// mustRefuse says why a job must refuse an event even in a state that may take it, or "".
func mustRefuse(job jobs.Job, event jobs.Event, now time.Time) string {
	following := job.PRState == "" || job.PRState == jobs.PROpen
	switch e := event.(type) {
	case jobs.GateApproved:
		if e.CheckpointRun == "" {
			return "with no checkpoint to resume from"
		}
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
		case !e.Merged && !e.Failed && e.Watch == job.Shipping:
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

// wellFormed says what is wrong with a job no move may reach, or "".
func wellFormed(job jobs.Job) string {
	liveGate := job.Gate != nil && job.Gate.WaitingSince != nil
	resumes := job.ResumeFromStep != "" || job.ResumeCheckpointRun != ""
	switch {
	case (job.State == waiting) != liveGate:
		return fmt.Sprintf("a %s job has a live gate: %v", job.State, liveGate)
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
	case job.PushHeld != nil && job.State != failed:
		return fmt.Sprintf("a %s job has a held push", job.State)
	case job.PushAllowedBy != "" && (job.State != working || job.ResumeFromStep == ""):
		return fmt.Sprintf("a %s job that resumes from %q has its push allowed", job.State, job.ResumeFromStep)
	case job.Replied && !inTurn(job):
		return fmt.Sprintf("a reply waits on a %s job", job.State)
	}
	return ""
}

// keepsCheckpoint checks that a run stopped at a gate keeps its checkpoint. It checks that a
// person's approval resumes the job from the step after the gate with that checkpoint. It also
// checks that every step that keeps the resumed run to come keeps both and drops no checkpoint.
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
	if e, ok := s.event.(jobs.GateApproved); ok {
		want = &resumption{e.NextStep, e.CheckpointRun}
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

// continuesResumption reports a step after which the run a job resumes is still to come, or to
// come again. Such a step is a runner taking it, a reply that arrives, or a retry after a lost
// runner or a failed run.
// A run that fails for good settles the turn, even when a reply then runs the job again.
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

func resumingAfter(s step) *resumption {
	if e, ok := s.event.(jobs.GateApproved); ok {
		return &resumption{e.NextStep, e.CheckpointRun}
	}
	if !continuesResumption(s) || s.from.resuming == nil {
		return nil
	}
	if moved := waitsOutLimit(s); moved != nil {
		return moved
	}
	return s.from.resuming
}

// waitsOutLimit is where a job resumes once a usage limit that stopped its run
// resets. It resumes at the step that hit it, from the checkpoint that run saved
// there, which holds the work of the run it resumed. It is nil for any other step.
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

// endsActiveWork checks that a rerun leaves nothing of the turn before it live.
func endsActiveWork(s step) string {
	if s.err != nil || !isRerun(s) {
		return ""
	}
	job := s.next
	var left []string
	if job.Shipping != "" {
		left = append(left, "a merge waiting on checks")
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

// isRerun reports a step that sends a job back to work from review or from an end. Such a step
// is a person who runs it again or replies to it, or PR Steward. It is also a run that would end
// the job and ends while a reply waits. A gate approval is no rerun: it resumes the turn the gate
// paused.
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

// readsReply reports a job that goes on to a run that reads its log. Such a run is any working
// job's next run but the merge gate run, or the run a waiting job's approval starts.
func readsReply(job jobs.Job) bool {
	return job.State == working && job.MergeGateHead == "" || job.State == waiting
}

// reachesRun checks that a reply reaches a run that reads it. A reply to a job with an active
// run never stops the run or moves the job, and waits for the job's next run. While one waits, a
// run that ends leaves the job on its way to a run that reads it. That is a retry or a gate with
// the reply still waiting, or a run from the first step. Only a runner taking a run that reads
// the log reads it, and only the job's turn ending drops it.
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

// waitsForAPerson checks that a run whose push was held fails its job at once, with what was
// held. The exception is when a waiting reply runs the job again. It also checks that only a
// person who allows a held push lets one through. No other event does. The run they allowed it
// for is the only one that has it, with its retries.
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

// actsOnce checks that comments move the job's place among them forward to the last one read. It
// checks that no other event moves it. It also checks that a bot runs the job again only while its
// rounds last. After them, the pull request waits for a person.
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

// countsOnce checks that a verdict of the merge gate counts at most once, and only while it waits.
// What Jidoka or a bot did never counts it. It also checks that a verdict waits only while the job
// still has it.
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

// neverRetriesOverBudget checks that a run over its budget fails its job at once and says what it
// went over. It counts no retry. The exception is when a waiting reply runs the job again. Only the
// job's next turn clears what it went over.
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

// goesOverBudget reports a run over its budget ending a job whose failed runs could still retry.
func goesOverBudget(s step) bool {
	e, ok := s.event.(jobs.RunEnded)
	return ok && s.err == nil && e.OverBudget != nil && e.Refused == "" && s.from.job.Retried[jobs.RunFailed] < retries[jobs.RunFailed].Retries
}

func allowsPush(s step) bool {
	e, ok := s.event.(jobs.RunAgain)
	return ok && s.err == nil && e.AllowHeldPush
}

// wouldEndUnread reports a run that ends while a reply waits. With no reply, that run would
// leave the job with no run to read it: ended, in review or waiting for its merge gate run.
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

// shape is a node as the search tells nodes apart. It is every field of its job, with each time
// reduced to whether it is set, and the resumption to come. Decide reads the clock only to time a
// gate out. The gate's move picks its own time, so two nodes of one shape take the same moves. The
// agreement counts are left out: they only grow, and Decide never reads them.
func shape(n node) string {
	var b strings.Builder
	job := n.job
	job.Agreement = jobs.Agreement{}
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
