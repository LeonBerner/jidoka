package jobs

import (
	eventsv1 "github.com/LeonBerner/jidoka/api/events/v1"
	"github.com/LeonBerner/jidoka/internal/runs"
)

const Actor = "jidoka"

// The body records what the job's columns overwrite, so the history of a gate, a merge
// gate or a pull request survives the next change.
func logged(job, next Job, event Event, effects []Effect) Append {
	move := eventsv1.Move{From: string(job.State), To: string(next.State)}
	actor := ""
	var body eventsv1.Body
	switch e := event.(type) {
	case RunStarted:
		body = eventsv1.Started{Move: move, Run: e.Run}
	case RunEnded:
		status := e.Status
		for _, effect := range effects {
			if _, ok := effect.(FailRun); ok {
				// The store records the run as failed, not as the status it reported.
				status = runs.Failed
			}
		}
		ended := eventsv1.Ended{Move: move, Run: e.Run, Status: string(status), Refused: e.Refused, PRNumber: next.PRNumber, MergeGateHead: next.MergeGateHead}
		if e.Report != nil {
			ended.Outcome = e.Report.Outcome
		}
		if g := next.Gate; next.State == Waiting && g != nil {
			ended.Gate = &eventsv1.Gate{Step: g.Step, Message: g.Message, TimeoutAt: g.TimeoutAt}
		}
		if next.MergeGateDecision != "" || next.MergeGateRisk != "" || next.MergeGateReason != "" {
			ended.MergeGate = &eventsv1.MergeGate{Decision: next.MergeGateDecision, Risk: next.MergeGateRisk, Reason: next.MergeGateReason}
		}
		if held := e.PushHeld; held != nil {
			ended.PushHeld = &eventsv1.PushHeld{Step: held.Step, Findings: held.Findings}
		}
		if diagnosed(job, e) {
			ended.Cause = e.Diagnosis.Cause
		}
		ended.SpentTokens, ended.SpentUSD = e.Spent.Tokens, e.Spent.USD
		if over := e.OverBudget; over != nil {
			ended.OverBudget = &eventsv1.OverBudget{Scope: over.Scope, Unit: over.Unit, Limit: over.Limit, Spent: over.Spent, Step: over.Step}
		}
		for failure := range failures {
			if next.Retried[failure] > job.Retried[failure] {
				ended.Retry, ended.RetryAt = next.Retried[failure], next.RetryAt
			}
		}
		if limit := next.UsageLimit; limit != nil && next.Retried[UsageLimit] > job.Retried[UsageLimit] {
			ended.UsageLimit = &eventsv1.UsageLimit{Harness: limit.Harness, ResetsAt: limit.ResetsAt}
			ended.ResumeFromStep = next.ResumeFromStep
		}
		body = ended
	case CannotRun:
		body = eventsv1.CannotRun{Move: move, Reason: e.Reason}
	case QueueTimedOut:
		body = eventsv1.Unclaimed{Move: move, Run: e.Run, Reason: e.Reason}
	case Reply:
		actor, body = e.By, eventsv1.Input{Move: move, Kind: string(TouchReply)}
		if runsAgain(job, e) {
			body = ranAgain(job, move, TouchReply, "")
		}
	case GateApproved:
		actor, body = e.By, eventsv1.Approved{Move: move, Step: gateOf(job).Step, Reason: e.Reason, NextStep: e.NextStep, Head: e.Head}
	case GateDenied:
		actor, body = e.By, eventsv1.Denied{Move: move, Step: gateOf(job).Step, Reason: e.Reason}
	case GateSentBack:
		actor, body = e.By, eventsv1.SentBack{Move: move, Step: gateOf(job).Step, Message: e.Message, ToStep: e.ToStep, Comments: len(e.Comments)}
	case GateTimedOut:
		gate := gateOf(job)
		body = eventsv1.TimedOut{Move: move, Step: gate.Step, TimeoutAt: gate.TimeoutAt}
	case Cancel:
		actor, body = e.By, eventsv1.Cancelled{Move: move}
	case RunAgain:
		again := ranAgain(job, move, e.Touch, e.FromStep)
		again.AllowedPush = e.AllowHeldPush
		if e.Budget != nil {
			again.Budget = &eventsv1.Budget{Tokens: e.Budget.Tokens, USD: e.Budget.USD}
		}
		actor, body = e.By, again
	case PRSeen:
		body = eventsv1.PullRequest{Move: move, Number: e.Number, State: string(e.State)}
	case Merged:
		actor, body = e.By, eventsv1.Merged{Move: move, Number: e.Number, Head: e.Head}
	case MergeSent:
		actor, body = e.By, eventsv1.MergeSent{Move: move, Number: e.Number, Head: e.Head}
	case ChecksSeen:
		result := "pending"
		switch {
		case e.Merged:
			result = "merged"
		case e.Failed:
			result = "failed"
		}
		body = eventsv1.Checks{Move: move, Result: result, Awaits: next.AwaitsMerge}
	case PRComments:
		if !e.Bot {
			actor = e.By
		}
		commented := eventsv1.Commented{Move: move, Act: string(e.Act), Through: e.Through, Comments: len(e.Notes)}
		if e.Bot {
			commented.Bot = e.By
			if next.State == Working {
				commented.Retry, commented.RetryAt = next.Retried[ReviewRequested], next.RetryAt
			}
		}
		body = commented
	case StewardRequeue:
		body = eventsv1.Requeued{Move: move, Retry: next.Retried[ChecksFailed], RetryAt: next.RetryAt}
	}
	if actor == "" {
		actor = Actor
	}
	return Append{Actor: actor, Body: body}
}

func ranAgain(job Job, move eventsv1.Move, touch Touch, fromStep string) eventsv1.RunAgain {
	again := eventsv1.RunAgain{Move: move, Touch: string(touch), FromStep: fromStep}
	if finishedPR(job) {
		again.ReleasedPR = job.PRNumber
	}
	return again
}

func gateOf(job Job) Gate {
	if job.Gate == nil {
		return Gate{}
	}
	return *job.Gate
}
