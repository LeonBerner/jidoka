package jobs

import (
	"strings"
	"time"
)

// Agreement counts how often the merge gate's verdict on a job's pull request
// matched what a person then did with it. It leaves out a verdict no person
// answered, such as one on a pull request Jidoka merged.
type Agreement struct {
	// Agreed counts the verdicts a person bore out: they merged what it would
	// have merged, or changed or closed what it held.
	Agreed int
	// TooLoose counts the pull requests it would have merged that a person
	// changed or closed.
	TooLoose int
	// TooStrict counts the ones it held that a person merged as they were.
	TooStrict int
}

// answer is what a person did with a pull request the merge gate judged.
type answer int

const (
	// noAnswer leaves the verdict waiting for one.
	noAnswer answer = iota
	// neverAnswered ends the wait with nothing learned: Jidoka merged or
	// changed the pull request, or nobody can tell who changed it.
	neverAnswered
	mergedAsJudged
	changedOrClosed
)

// agreement settles the verdict that job waits on when event answers it, and
// starts the wait for the verdict a merge gate run ends with. One verdict waits
// at a time, and the first answer settles it.
func agreement(job, next Job, event Event, now time.Time) Job {
	if job.MergeGateAt != nil {
		given := answerTo(job, next, event)
		if given != noAnswer {
			next.MergeGateAt = nil
		}
		switch allowed := job.allowedByMergeGate(); {
		case given == mergedAsJudged && allowed, given == changedOrClosed && !allowed:
			next.Agreement.Agreed++
		case given == changedOrClosed:
			next.Agreement.TooLoose++
		case given == mergedAsJudged:
			next.Agreement.TooStrict++
		}
	}
	ended, ok := event.(RunEnded)
	if ok && !job.Eval && next.State == PRReady && ended.Handover != nil && ended.Handover.MergeGate != nil && ended.Handover.MergeGate.Decision != "" {
		next.MergeGateAt = &now
	}
	return next
}

// answerTo says what event tells of the verdict job waits on. A cancel answers
// nothing: the pull request stays open, and what happens to it later does.
func answerTo(job, next Job, event Event) answer {
	if runsAgain(job, event) {
		return changedOrClosed
	}
	switch e := event.(type) {
	case Merged:
		return mergedAsJudged
	case PRSeen:
		switch {
		case e.State == PRClosed:
			return changedOrClosed
		case e.State != PRMerged:
			return noAnswer
		case e.PeopleCommits == nil:
			return neverAnswered
		case *e.PeopleCommits > 0:
			return changedOrClosed
		}
		return mergedAsJudged
	case ChecksSeen:
		if e.Merged {
			return neverAnswered
		}
	}
	// PR Steward, or a review bot, runs the job again to change what was judged.
	if next.State == Working {
		return neverAnswered
	}
	return noAnswer
}

// allowedByMergeGate reports a verdict that merges the pull request when the
// project's auto-merge is on, as ship.Gate.Allows does.
func (j Job) allowedByMergeGate() bool {
	is := func(value, want string) bool { return strings.EqualFold(strings.TrimSpace(value), want) }
	return is(j.MergeGateDecision, "approve") && is(j.MergeGateRisk, "low")
}
