package jobs

import (
	"fmt"
	"slices"
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/runs"
)

// PatchSaved is what a failed job whose change was saved as a patch tells the
// person. With it, they can recover the work without paying for the agent again.
const PatchSaved = "The change is saved as a patch: download it from the job page and apply it with git am."

// Decide is the job state table: the job that job becomes after event at
// now, and what else must happen. An event the job cannot take in its state
// returns an *IllegalError. Every event it takes returns an Append first, which
// writes the event to the job's log.
func Decide(job Job, event Event, now time.Time) (Job, []Effect, error) {
	next, effects, err := transition(job, event, now)
	if err != nil {
		return job, nil, err
	}
	next.HoldsPlace = holdsPlace(job, next, event, now)
	// The check a PR Steward run fixes matters only while its turn lasts.
	if next.State != Working && next.State != Waiting {
		next.FixingCheck = nil
	}
	next = agreement(job, next, event, now)
	// A reply waits for a run only while the job's turn lasts. A job a person
	// cancels, or that cannot run, drops it.
	next.Replied = next.Replied && next.State.InTurn()
	// What was held matters only while the job waits for a person to look at it.
	if next.State != Failed {
		next.PushHeld, next.OverBudget = nil, nil
	}
	effects = append(effects, tells(job, next, event, effects)...)
	effects = append(effects, traces(job, next, event)...)
	if job.Eval {
		effects = slices.DeleteFunc(effects, reachesOutside)
	}
	return next, append([]Effect{logged(job, next, event, effects)}, effects...), nil
}

// holdsPlace says whether next holds one of its project's places. A job takes
// one when a runner claims its run. It keeps it while it works or waits at a
// gate, so a job's place outlasts the run that took it. A job that waits more
// than placeHeld for a usage limit to reset gives its place up. It takes one
// again when a runner claims its next run.
func holdsPlace(job, next Job, event Event, now time.Time) bool {
	if next.State != Working && next.State != Waiting {
		return false
	}
	if next.UsageLimit != nil && next.RetryAt != nil && next.RetryAt.Sub(now) > placeHeld {
		return false
	}
	_, started := event.(RunStarted)
	return started || job.HoldsPlace
}

// reachesOutside reports an effect that acts on the world outside Jidoka. Such an effect is
// a linked job (which is real work), a webhook message, a tracker update or a comment on its
// pull request. An eval job owes none of them.
//
// Its trace stays, because it is a record of the job. Its posts stay too. They go in its log,
// and on an issue only when the job has one. An eval job never has one.
func reachesOutside(effect Effect) bool {
	switch effect.(type) {
	case StartLinked, Notify, Tell, PRComment:
		return true
	}
	return false
}

// traces is the spans a traced job owes for event. They are the subtree of a run that ended,
// and the job's own span when the job moved into a state it ended in. A job run again after
// it ended sends its job span again, with a later end.
func traces(job, next Job, event Event) []Effect {
	if job.TraceID == "" {
		return nil
	}
	var traced []Effect
	if ended, ok := event.(RunEnded); ok && ended.Run != "" {
		traced = append(traced, Trace{Run: ended.Run})
	}
	if next.State != job.State && (next.State == Done || next.State == Failed || next.State == Cancelled) {
		traced = append(traced, Trace{})
	}
	return traced
}

// OutOfTurn is what the end of a run that was not its job's turn owes. Such a run is one a
// person cancelled, whose job may already run again. The job takes no event and stays as it is,
// so a traced job is owed the run's subtree and nothing else.
func OutOfTurn(job Job, run string) []Effect {
	return traces(job, job, RunEnded{Run: run})
}

// tells is what the job's issue tracker is owed for a move from job to next: one Tell for
// each milestone the move reaches. A milestone is told when the job gets to it, so a job
// that reaches it again, after a rerun, tells it again. The store sends these only for a
// job that came from a tracker.
func tells(job, next Job, event Event, effects []Effect) []Effect {
	var told []Effect
	tell := func(milestone Milestone, text string) {
		told = append(told, Tell{Milestone: milestone, PR: next.PRNumber, Text: text})
	}
	if runsAgain(job, event) {
		tell(MilestoneStarted, "")
	}
	if next.State == Waiting && job.State != Waiting && next.Gate != nil {
		tell(MilestoneGate, next.Gate.Message)
	}
	if job.PRNumber == 0 && next.PRNumber > 0 {
		tell(MilestonePR, "")
	}
	if next.PRState == PRMerged && job.PRState != PRMerged {
		tell(MilestoneMerged, "")
	}
	if next.PRState == PRClosed && job.PRState != PRClosed {
		tell(MilestoneClosed, "")
	}
	if next.State == Done && job.State != Done && next.PRNumber == 0 {
		tell(MilestoneFinished, lastPost(effects))
	}
	if next.State == Failed && job.State != Failed {
		tell(MilestoneFailed, lastPost(effects))
	}
	return told
}

func lastPost(effects []Effect) string {
	for i := len(effects) - 1; i >= 0; i-- {
		if post, ok := effects[i].(Post); ok {
			return post.Body
		}
	}
	return ""
}

func transition(job Job, event Event, now time.Time) (Job, []Effect, error) {
	illegal := func(reason error) (Job, []Effect, error) {
		return job, nil, &IllegalError{From: job.State, Event: event, Reason: reason}
	}
	switch event := event.(type) {
	case RunStarted:
		if job.State != Working {
			return illegal(ErrNotWorking)
		}
		next := job
		next.UpdatedAt = now
		// Every run but the merge gate run reads the job's whole log, replies and all.
		if job.MergeGateHead == "" {
			next.Replied = false
		}
		return next, nil, nil

	case RunEnded:
		if job.State != Working {
			return illegal(ErrNotWorking)
		}
		next, effects := runEnded(job, event, now)
		next.Spent = job.Spent.Add(event.Spent)
		if job.Replied && !readsReply(next) {
			next, effects = replyRuns(next, effects, now)
		}
		return next, withNotice(next, effects), nil

	case CannotRun:
		if job.State != Working {
			return illegal(ErrNotWorking)
		}
		next, effects := move(job, change{state: Failed, message: event.Reason}, now, false)
		return next, withNotice(next, effects), nil

	case QueueTimedOut:
		if job.State != Working {
			return illegal(ErrNotWorking)
		}
		next, effects := move(job, change{state: Failed, message: unclaimed(event)}, now, false)
		return next, withNotice(next, effects), nil

	case Reply:
		again := RunAgain{By: event.By, ActsFor: event.ActsFor, Touch: TouchReply, Comments: event.Comments}
		if job.State.InTurn() {
			// The run goes on, and the job's next run reads the reply.
			next := job.newTurn()
			next.Replied = true
			next.Spent = runnerv1.Spend{}
			next.UpdatedAt = now
			return next, append(notes(again), RecordTouch{Touch: TouchReply, By: event.By}), nil
		}
		if event.Busy {
			return illegal(ErrStillWorking)
		}
		return runAgain(job, again, now), runAgainEffects(job, again), nil

	case GateApproved:
		if job.State != Waiting {
			return illegal(ErrNotWaiting)
		}
		if event.CheckpointRun == "" {
			return illegal(ErrNoCheckpoint)
		}
		next := job.newTurn().decideGate(event.By, now, Approved, event.Reason).resume(event.NextStep, event.CheckpointRun)
		next.Gate.Head = event.Head
		next.State = Working
		next.UpdatedAt = now
		effects := []Effect{Note{By: event.By, Comment: Comment{Body: approval(job.Gate, event.Reason)}}}
		return next, effects, nil

	case GateDenied:
		if job.State != Waiting {
			return illegal(ErrNotWaiting)
		}
		next, effects := move(job, change{state: Cancelled, message: denial(event.By, event.Reason)}, now, true)
		next = next.decideGate(event.By, now, Denied, event.Reason)
		return next, append([]Effect{StopRuns{}}, effects...), nil

	case GateTimedOut:
		if job.State != Waiting {
			return illegal(ErrNotWaiting)
		}
		if job.Gate == nil || job.Gate.TimeoutAt == nil || job.Gate.TimeoutAt.After(now) {
			return illegal(ErrNoChange)
		}
		message := "Gate timed out."
		if job.Gate.WaitingSince != nil {
			if d := job.Gate.TimeoutAt.Sub(*job.Gate.WaitingSince); d > 0 {
				message = fmt.Sprintf("Gate timed out after %s.", formatDuration(d))
			}
		}
		next, effects := move(job, change{state: Cancelled, message: message}, now, true)
		next = next.decideGate("", now, TimedOut, "")
		return next, append([]Effect{StopRuns{}}, effects...), nil

	case Cancel:
		if !job.State.Active() {
			return illegal(ErrEnded)
		}
		next, effects := move(job, change{state: Cancelled, message: "Cancelled by " + event.By}, now, true)
		return next, append([]Effect{StopRuns{}}, effects...), nil

	case RunAgain:
		if job.State.InTurn() || event.Busy {
			return illegal(ErrStillWorking)
		}
		if event.FromStep != "" && event.CheckpointRun == "" {
			return illegal(ErrNoCheckpoint)
		}
		if event.AllowHeldPush && (job.PushHeld == nil || event.FromStep == "" || event.FromStep != job.PushHeld.Step) {
			return illegal(ErrNoHeldPush)
		}
		return runAgain(job, event, now), runAgainEffects(job, event), nil

	case PRSeen:
		if !watchesPR(job) || !job.in(event.Listed) {
			return illegal(ErrStale)
		}
		next, effects := prSeen(job, event, now)
		return next, effects, nil

	case ChecksSeen:
		if job.State != PRReady || job.Shipping == "" || !job.in(event.Listed) {
			return illegal(ErrStale)
		}
		next, effects, err := checksSeen(job, event, now)
		return next, withNotice(next, effects), err

	case Merged:
		if job.PRNumber == 0 || job.PRNumber != event.Number {
			return illegal(ErrNotItsPR)
		}
		next := job
		next.UpdatedAt = now
		next.MergedBy, next.MergedByUser = MergedByPerson, event.User
		merged := "Merged from Jidoka."
		if event.Login != "" {
			merged = fmt.Sprintf("Merged from Jidoka by @%s.", event.Login)
		}
		return next, []Effect{
			Note{By: event.By, Comment: Comment{Body: fmt.Sprintf("Merged pull request #%d.", event.Number)}},
			PRComment{Body: merged},
		}, nil

	case StewardRequeue:
		if job.State != PRReady || job.Shipping == "" || !job.in(event.Listed) {
			return illegal(ErrStale)
		}
		next, retried := job.newTurn().retry(ChecksFailed, event.Retry, now)
		if !retried || event.Busy {
			return illegal(ErrNoChange)
		}
		next = next.fixes(now)
		next.FixingCheck = event.Check
		return next, []Effect{Prompt{Body: event.Prompt}}, nil

	case PRComments:
		if !watchesPR(job) || !job.in(event.Listed) || event.Bot && (job.State != PRReady || event.Act != PRFix) {
			return illegal(ErrStale)
		}
		if job.PRReadThrough != nil && !event.Through.After(*job.PRReadThrough) {
			return illegal(ErrNoChange)
		}
		if event.Busy && event.Act != PRStop {
			return illegal(ErrStillWorking)
		}
		next, effects := prComments(job, event, now)
		next.PRReadThrough = &event.Through
		return next, effects, nil
	}
	return illegal(ErrNoChange)
}

// withNotice adds the webhook message a job that needs a person is owed. A job needs a
// person when it waits at a gate, failed, or has a pull request that no check watch will
// merge. Only the events that end a run or a watch call it. So a cancelled job, a merged
// one and a job a new comment sent back to work say nothing.
func withNotice(next Job, effects []Effect) []Effect {
	switch {
	case next.State == Waiting:
		return append(effects, Notify{NotifyGate})
	case next.State == Failed:
		return append(effects, Notify{NotifyFailed})
	case next.State == PRReady && next.Shipping == "":
		return append(effects, Notify{NotifyPR})
	}
	return effects
}

type change struct {
	state    State
	message  string
	report   string
	prNumber int
	// prLink is posted ahead of the message, so the message stays newest.
	prLink      string
	prOpenedAt  *time.Time
	mergedAt    *time.Time
	reviews     *Reviews
	shipping    string
	mergeGate   *MergeGate
	gate        *Gate
	timeoutLeft *int64
	triggers    []StartLinked
}

// A move to working keeps where the next run resumes, unless clearResume is
// set.
func move(job Job, c change, now time.Time, clearResume bool) (Job, []Effect) {
	next := job
	next.State = c.state
	next.UpdatedAt = now
	next.RetryAt, next.UsageLimit = nil, nil
	if c.prNumber != 0 {
		next.PRNumber = c.prNumber
	}
	next.Shipping = ""
	if c.state == PRReady {
		next.Shipping = c.shipping
	}
	clears := clearResume || c.state != Working
	if clears {
		next = next.resume("", "")
	}
	if c.state == Waiting {
		var gate Gate
		if c.gate != nil {
			gate = *c.gate
		}
		if gate.WaitingSince == nil {
			gate.WaitingSince = &now
		}
		next.Gate = &gate
	} else {
		if job.State == Waiting {
			next = next.leaveGate()
		}
		if clears {
			next.RemainingTimeoutMillis = nil
		}
	}
	if c.timeoutLeft != nil {
		next.RemainingTimeoutMillis = c.timeoutLeft
	}
	if c.state == PRReady {
		next.PRState, next.PRStateAt = PROpen, &now
	}
	if c.prNumber != 0 && next.PROpenedAt == nil {
		opened := now
		if c.prOpenedAt != nil {
			opened = *c.prOpenedAt
		}
		next.PROpenedAt = &opened
	}
	if c.mergedAt != nil {
		next.PRState, next.PRStateAt = PRMerged, &now
		if next.MergedAt == nil {
			next.MergedAt = c.mergedAt
		}
	}
	if c.reviews != nil {
		next.Reviews = c.reviews
	}
	if c.mergeGate != nil {
		next = next.mergeGate(c.mergeGate)
	}

	var effects []Effect
	if c.report != "" {
		effects = append(effects, Report{Body: c.report})
	}
	if c.prLink != "" {
		effects = append(effects, Post{Body: c.prLink})
	}
	if c.message != "" {
		effects = append(effects, Post{Body: c.message})
	}
	if c.state == Done || c.state == Cancelled {
		effects = append(effects, DropCheckpoints{})
	}
	for _, trigger := range c.triggers {
		effects = append(effects, trigger)
	}
	return next, effects
}

// runEnded is the end of a run as it would be with no reply waiting.
func runEnded(job Job, e RunEnded, now time.Time) (Job, []Effect) {
	status := e.Status
	held := false
	var c change
	var effects []Effect
	switch {
	case e.Refused != "":
		c = change{state: Failed, message: e.Refused}
		if e.OverBudget != nil {
			c.message = overBudget(*e.OverBudget)
		}
	case status == runs.Waiting && job.Automation && (e.Gate == nil || e.Gate.Timeout <= 0):
		// Nobody would come to decide, so the run fails at the gate instead.
		step := ""
		if e.Gate != nil {
			step = e.Gate.Step
		}
		status = runs.Failed
		c = change{state: Failed, message: fmt.Sprintf("Gate %q has no timeout and cannot pause an automated job.", step)}
		effects = append(effects, FailRun{Step: step})
	case diagnosed(job, e):
		c = change{state: PRReady, shipping: e.Diagnosis.Watch, message: e.Diagnosis.Message, prNumber: e.PR.Number}
		if e.Report != nil {
			c.report = e.Report.Outcome + ": " + e.Report.Summary
		}
	default:
		c = outcome(job, e, now)
		// The same change would be held again, so a person decides at once.
		held = c.state == Failed && e.PushHeld != nil
		// A run over budget fails at once, whatever stopped it.
		limited := c.state == Failed && !held && e.OverBudget == nil && stoppedByLimit(e)
		if limited {
			if next, effects, waits := waitOutLimit(job, e, now); waits {
				return next, effects
			}
			// Running again before the limit resets would only hit it again.
			c.message = sentence(c.message) + " " + pastLimit(job, e, now)
		}
		if failure, ok := failed(status, c.state, e.OverBudget != nil); ok && !held && !limited {
			if next, effects, retried := retryRun(job, c, failure, e.Retry[failure], now); retried {
				return next, effects
			}
			if failure == RunnerLost {
				c.state, c.message = Failed, runnerLost(job.Retried[RunnerLost]+1)
			}
		}
	}
	// A pull request that the pipeline's merge gate run judges waits for it.
	// One a diagnosis sent back to its watch has had its verdict.
	judged := c.state == PRReady && e.MergeGateHead != "" && !diagnosed(job, e)
	if judged {
		c.state = Working
	}
	// A run that settled its turn starts the next one afresh. A lost runner's
	// next run resumes where it would have.
	settled := status == runs.Succeeded || status == runs.Failed || status == runs.TimedOut || status == runs.Waiting
	next, moved := move(job, c, now, settled)
	if judged {
		next = next.judge(e.MergeGateHead)
	}
	if held {
		next.PushHeld = e.PushHeld
	}
	if next.State == Failed {
		next.OverBudget = e.OverBudget
	}
	effects = append(effects, moved...)
	if c.state != Done && c.state != Cancelled {
		switch {
		case status == runs.Waiting && c.state == Waiting,
			(status == runs.Failed || status == runs.TimedOut) && c.state == Failed:
			effects = append(effects, DropCheckpoints{KeepRun: true})
		case settled || c.state != Working:
			effects = append(effects, DropCheckpoints{})
		}
	}
	return next, effects
}

// diagnosed reports a run PR Steward sent to fix a failed check, that ended
// on its agent's cause with the pull request still open. Then the job goes back
// to its pull request as the diagnosis says, with nothing pushed.
func diagnosed(job Job, e RunEnded) bool {
	return e.Diagnosis != nil && job.FixingCheck != nil && e.Status == runs.Succeeded && e.Refused == "" &&
		e.OverBudget == nil && e.PR != nil && !e.PR.Closed && !e.PR.Merged
}

// failed is the kind of failure a run that ended with status, taking its job to
// state, retries after. The kinds are a lost runner, a run that went over its
// budget, and a run that failed or timed out.
func failed(status runs.State, state State, overBudget bool) (Failure, bool) {
	switch {
	case status == runs.Interrupted:
		return RunnerLost, true
	case overBudget && state == Failed:
		return OverBudget, true
	case (status == runs.Failed || status == runs.TimedOut) && state == Failed:
		return RunFailed, true
	}
	return 0, false
}

// retryRun is the end of a run that failed with failure, as c would end it,
// when policy lets the job retry. The job works on. Its next run starts as the
// one that ended did, once the policy's backoff passed. It keeps the checkpoint
// that run resumed from. It returns false when the job already retried as often
// as policy allows.
func retryRun(job Job, c change, failure Failure, policy RetryPolicy, now time.Time) (Job, []Effect, bool) {
	again, ok := job.retry(failure, policy, now)
	if !ok {
		return job, nil, false
	}
	if failure == RunFailed {
		c.message = sentence(c.message) + " " + retrying(again, failure, policy, now)
	}
	c.state = Working
	next, effects := move(job, c, now, false)
	next.Retried, next.RetryAt = again.Retried, again.RetryAt
	return next, effects, true
}

// outcome is what a run's status, report and pull request make of its job.
func outcome(job Job, e RunEnded, now time.Time) change {
	var c change
	switch status, report := e.Status, e.Report; {
	case status == runs.Interrupted:
		c.state = Working
	case status == runs.Waiting:
		c.state = Waiting
		if report != nil {
			c.report, c.message = report.Outcome+": "+report.Summary, report.Summary
		}
		c.timeoutLeft = e.TimeoutLeft
		gate := Gate{WaitingSince: &now}
		if e.Gate != nil {
			gate.Step, gate.Message, gate.Details = e.Gate.Step, e.Gate.Message, e.Gate.Details
			if e.Gate.Timeout > 0 {
				timeoutAt := now.Add(e.Gate.Timeout)
				gate.TimeoutAt = &timeoutAt
			}
		}
		c.gate = &gate
	case status != runs.Succeeded || report == nil:
		c.state = Failed
		if report != nil {
			c.report, c.message = report.Outcome+": "+report.Summary, report.Summary
			break
		}
		reason := e.Reason
		if reason == "" {
			reason = string(status)
		}
		c.message = "The run ended without a report: " + reason
	default:
		c.report = report.Outcome + ": " + report.Summary
		switch report.Outcome {
		case runnerv1.OutcomePRReady:
			c.state = PRReady
			if e.PR == nil || e.PR.Closed {
				c.state, c.message = Failed, "Reported a PR but none is open for this branch."
			}
		case runnerv1.OutcomeNoChange:
			// A step that opened a pull request and left it for a person reports
			// no change. The open pull request makes the job pr_ready.
			c.state, c.message = Done, report.Summary
			if pr := e.PR; pr != nil && !pr.Closed && !pr.Merged {
				c.state, c.report = PRReady, runnerv1.OutcomePRReady+": "+report.Summary
			}
			if pr := e.PR; pr != nil && pr.Merged {
				c.report = runnerv1.OutcomeMerged + ": " + report.Summary
				at := pr.ChangedAt
				if at.IsZero() {
					at = now
				}
				c.mergedAt = &at
			}
		default:
			c.state, c.message = Failed, report.Summary
		}
	}

	if pr := e.PR; pr != nil {
		c.prNumber = pr.Number
		if !pr.OpenedAt.IsZero() {
			opened := pr.OpenedAt
			c.prOpenedAt = &opened
		}
		if job.PRNumber == 0 && e.PRLink != "" {
			c.prLink = "Opened a PR: " + e.PRLink
		}
	}
	if c.state == Failed && e.PushHeld != nil {
		c.message = e.PushHeld.message()
	}
	if c.state == Failed && e.OverBudget != nil {
		c.message = overBudget(*e.OverBudget)
	}
	if c.state == Failed && e.PatchSaved {
		c.message = sentence(c.message) + " " + PatchSaved
	}
	if e.Handover != nil {
		// An eval job is never merged, so nothing waits on its checks to merge it. PR
		// Steward acts on that wait, so it never runs it again.
		if c.state == PRReady && !job.Eval {
			c.shipping = e.Handover.Watch
		}
		if c.state == PRReady || c.state == Done {
			c.mergeGate = e.Handover.MergeGate
		}
	}
	if c.mergedAt != nil {
		c.reviews = e.Reviews
	}
	if c.state != Failed && c.state != Cancelled {
		if (e.Status == runs.Succeeded || e.Status == runs.Waiting) && e.StepTriggers {
			c.triggers = append(c.triggers, StartLinked{})
		}
		if c.mergedAt != nil && e.MergeTriggers {
			c.triggers = append(c.triggers, StartLinked{OnMerge: true})
		}
	}
	return c
}

func runAgain(job Job, e RunAgain, now time.Time) Job {
	next := job.newTurn().mergeGate(nil).resume(e.FromStep, e.CheckpointRun)
	next.FixingCheck = nil
	if e.AllowHeldPush {
		next.PushAllowedBy = e.By
	}
	if e.ActsFor != "" {
		next.ActsFor = e.ActsFor
	}
	// A person's turn starts the job's spend from nothing.
	next.Spent = runnerv1.Spend{}
	if e.Budget != nil {
		next.Budget = e.Budget
	}
	next.State = Working
	next.PRState, next.PRStateAt, next.Shipping = "", nil, ""
	next.Retried[ChecksFailed], next.Retried[ReviewRequested] = 0, 0
	next.Gate, next.RemainingTimeoutMillis = nil, nil
	next.UpdatedAt = now
	// A pull request that merged or closed is finished with, so the new run
	// opens and counts its own. An open one stays, and the new run works on it.
	if finishedPR(job) {
		next.PreviousPRNumber = max(job.PreviousPRNumber, job.PRNumber)
		next.PRNumber, next.MergedAt, next.MergedBy, next.MergedByUser, next.PROpenedAt, next.Reviews = 0, nil, "", "", nil, nil
	}
	return next
}

func runAgainEffects(job Job, e RunAgain) []Effect {
	effects := notes(e)
	if finishedPR(job) {
		effects = append(effects, ForgetTouches{})
	}
	return append(effects, RecordTouch{Touch: e.Touch, By: e.By})
}

func notes(e RunAgain) []Effect {
	var effects []Effect
	for _, comment := range e.Comments {
		effects = append(effects, Note{By: e.By, Comment: comment})
	}
	return effects
}

// runsAgain reports an event that runs a job with no run going again: a person
// running it again, or replying to it.
func runsAgain(job Job, event Event) bool {
	switch e := event.(type) {
	case RunAgain:
		return true
	case Reply:
		return !job.State.InTurn()
	case PRComments:
		return !e.Bot && e.Act != PRStop
	}
	return false
}

// readsReply reports whether the run a job goes on to reads a reply. Such a job
// works on to any run but the merge gate run, or waits at a gate whose
// approval starts one.
func readsReply(job Job) bool {
	return job.State == Working && job.MergeGateHead == "" || job.State == Waiting
}

// replyRuns is the end of a run that a reply came during, when the job would
// go on to no run that reads it. Such a job ended, waits in review or waits for
// its merge gate run. It runs again from its first step instead, as a reply to
// the job just after the run would make it. That run reads the reply.
func replyRuns(ended Job, effects []Effect, now time.Time) (Job, []Effect) {
	next := runAgain(ended, RunAgain{}, now)
	next.Replied = false
	// The reply started the spend afresh when it came, and the run that ended
	// since added to it.
	next.Spent = ended.Spent
	if finishedPR(ended) {
		effects = append(effects, ForgetTouches{})
	}
	return next, effects
}

func finishedPR(job Job) bool {
	return job.MergedAt != nil || job.PRState == PRMerged || job.PRState == PRClosed
}

// watchesPR reports whether Jidoka still follows the job's pull request:
// it was open when last read, and the job did not run again since.
func watchesPR(job Job) bool {
	following := job.State == PRReady || job.State == Failed || job.State == Cancelled
	return following && (job.PRState == "" || job.PRState == PROpen)
}

// prSeen records the forge's word on a followed pull request. A pr_ready job
// ends done once it merges or closes, and a failed one once it merges. A
// cancelled job stays cancelled.
func prSeen(job Job, e PRSeen, now time.Time) (Job, []Effect) {
	next := job
	if !e.OpenedAt.IsZero() {
		// The forge's time is the true one, so it replaces the time Jidoka
		// first saw the pull request.
		opened := e.OpenedAt
		next.PROpenedAt = &opened
	}
	at := e.At
	if e.State == PROpen {
		if e.Number != job.PRNumber || job.PRState != PROpen {
			next.PRNumber, next.PRState, next.PRStateAt, next.UpdatedAt = e.Number, PROpen, &at, now
		}
		return next, nil
	}
	if job.State == PRReady || job.State == Failed && e.State == PRMerged {
		next.State = Done
	}
	next.PRNumber, next.PRState, next.PRStateAt, next.Shipping, next.UpdatedAt = e.Number, e.State, &at, "", now
	if e.State == PRMerged && next.MergedAt == nil {
		next.MergedAt = &at
	}
	if e.Reviews != nil {
		next.Reviews = e.Reviews
	}
	var effects []Effect
	if next.State == Done {
		effects = append(effects, DropCheckpoints{})
	}
	if e.State == PRMerged && job.State != Cancelled && e.MergeTriggers {
		effects = append(effects, StartLinked{OnMerge: true})
	}
	return next, effects
}

func (j Job) fixes(now time.Time) Job {
	j = j.mergeGate(nil).resume("", "")
	j.State = Working
	j.FixingCheck = nil
	j.PRState, j.PRStateAt, j.Shipping = "", nil, ""
	j.UpdatedAt = now
	return j
}

// prComments does what comments on a job's pull request ask. A person's fix or
// retry is their turn, as a reply or a rerun is. A bot's fix is a retry, and
// once those are used up its findings leave the pull request for a person.
func prComments(job Job, e PRComments, now time.Time) (Job, []Effect) {
	var read []Effect
	for _, note := range e.Notes {
		read = append(read, note)
	}
	if e.Findings != "" {
		read = append(read, Prompt{Body: e.Findings})
	}
	answer := PRComment{Body: e.Answer}
	switch {
	case e.Act == PRStop && job.State.Active():
		next, effects := move(job, change{state: Cancelled, message: "Cancelled by " + e.By}, now, true)
		return next, slices.Concat([]Effect{StopRuns{}}, read, effects, []Effect{answer})
	case e.Act == PRStop:
		job.UpdatedAt = now
		return job, read
	case !e.Bot:
		again := RunAgain{By: e.By, ActsFor: e.ActsFor, Touch: TouchReply}
		if e.Act == PRRetry {
			again.Touch = TouchRerun
		}
		return runAgain(job, again, now), slices.Concat(read, runAgainEffects(job, again), []Effect{answer})
	}
	if next, ok := job.newTurn().retry(ReviewRequested, e.Retry, now); ok {
		return next.fixes(now), append(read, answer)
	}
	next := job
	next.UpdatedAt, next.Shipping = now, ""
	if used := job.Retried[ReviewRequested]; used == e.Retry.Retries {
		next.Retried[ReviewRequested]++
		read = withNotice(next, append(read, Post{Body: fmt.Sprintf("Review rounds used up (%d of %d). Left for a person.", used, e.Retry.Retries)}))
	}
	return next, read
}

func checksSeen(job Job, e ChecksSeen, now time.Time) (Job, []Effect, error) {
	next := job
	next.UpdatedAt = now
	next.Shipping = ""
	var effects []Effect
	switch {
	case e.Merged:
		at := e.At
		next.State, next.PRState, next.PRStateAt = Done, PRMerged, &at
		if next.MergedBy == "" {
			next.MergedBy = MergedByJidoka
		}
		if next.MergedAt == nil {
			next.MergedAt = &at
		}
		if e.Reviews != nil {
			next.Reviews = e.Reviews
		}
		effects = append(effects, DropCheckpoints{})
		if e.MergeTriggers {
			effects = append(effects, StartLinked{OnMerge: true})
		}
	case e.Failed:
		next.State = Failed
	case e.Watch == job.Shipping:
		return job, nil, &IllegalError{From: job.State, Event: e, Reason: ErrNoChange}
	default:
		next.Shipping = e.Watch
	}
	if e.Message != "" {
		effects = append(effects, Post{Body: e.Message})
	}
	return next, effects, nil
}

// maxMessageFindings is how many findings a job's message names. The job page
// and the step log have the rest.
const maxMessageFindings = 5

func (h PushHeld) message() string {
	named := h.Findings[:min(len(h.Findings), maxMessageFindings)]
	message := "Push held: " + strings.Join(named, "; ")
	if more := len(h.Findings) - len(named); more > 0 {
		message += fmt.Sprintf("; and %d more", more)
	}
	return sentence(message)
}

func approval(gate *Gate, reason string) string {
	step := ""
	if gate != nil {
		step = gate.Step
	}
	switch {
	case step != "" && reason != "":
		return fmt.Sprintf("Approved gate %q: %s", step, reason)
	case step != "":
		return fmt.Sprintf("Approved gate %q.", step)
	case reason != "":
		return "Approved gate: " + reason
	}
	return "Approved gate."
}

func denial(by, reason string) string {
	switch {
	case by != "" && reason != "":
		return fmt.Sprintf("Denied by %s: %s", by, reason)
	case by != "":
		return fmt.Sprintf("Denied by %s.", by)
	case reason != "":
		return "Denied: " + reason
	}
	return "Denied."
}

func sentence(text string) string {
	text = strings.TrimSpace(text)
	if strings.HasSuffix(text, ".") || strings.HasSuffix(text, "…") {
		return text
	}
	return text + "."
}

func unclaimed(e QueueTimedOut) string {
	message := fmt.Sprintf("No runner took the run within its %s queue timeout", formatDuration(e.Timeout))
	if e.Reason == "" {
		return message + "."
	}
	return message + ", because " + sentence(e.Reason)
}

func formatDuration(d time.Duration) string {
	if d < time.Second {
		return d.String()
	}
	d = d.Round(time.Second)
	h := d / time.Hour
	m := (d % time.Hour) / time.Minute
	s := (d % time.Minute) / time.Second
	var b strings.Builder
	if h > 0 {
		fmt.Fprintf(&b, "%dh", h)
	}
	if m > 0 {
		fmt.Fprintf(&b, "%dm", m)
	}
	if s > 0 || b.Len() == 0 {
		fmt.Fprintf(&b, "%ds", s)
	}
	return b.String()
}
