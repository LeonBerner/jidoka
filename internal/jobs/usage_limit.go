package jobs

import (
	"fmt"
	"time"

	"github.com/LeonBerner/jidoka/internal/runs"
)

// limitGrace is how long after a usage limit resets the job's next run
// starts, so the harness's clock and the control plane's need not agree.
const limitGrace = time.Minute

// placeHeld is the longest a job waits for a usage limit holding its
// project's place.
const placeHeld = time.Hour

// stoppedByLimit reports a run that failed, reporting no failure of its own,
// because a usage limit stopped its failed step.
func stoppedByLimit(e RunEnded) bool {
	return e.Status == runs.Failed && e.UsageLimit != nil && e.Report == nil
}

// waitOutLimit is the end of a run a usage limit stopped, when the job's
// UsageLimit policy lets it wait. The job works on and holds no runner. Its
// next run starts once the limit resets. It resumes at the step that hit the
// limit, from the checkpoint the run saved there, with the run timeout that
// was left. Without a checkpoint it runs the run that ended again, as a retry
// does. As a retry, it drops no checkpoint.
//
// It returns false when the job already waited as often as the policy allows,
// or the limit resets later than its MaxWait.
func waitOutLimit(job Job, e RunEnded, now time.Time) (Job, []Effect, bool) {
	policy, limit := e.Retry[UsageLimit], *e.UsageLimit
	if job.Retried[UsageLimit] >= policy.Retries || limit.ResetsAt.Sub(now) > policy.MaxWait {
		return job, nil, false
	}
	at := limit.ResetsAt
	if at.Before(now) {
		at = now
	}
	at = at.Add(limitGrace)
	c := change{state: Working}
	resumes := e.Checkpoint && e.FailedStep != ""
	if resumes {
		c.timeoutLeft = e.TimeoutLeft
	}
	next, effects := move(job, c, now, false)
	next.Retried[UsageLimit]++
	next.RetryAt, next.UsageLimit = &at, &limit
	again := "Running the run again"
	if resumes {
		// A push a person let through stays allowed at the step it was held.
		allowed := next.PushAllowedBy
		next = next.resume(e.FailedStep, e.Run)
		if e.FailedStep == job.ResumeFromStep {
			next.PushAllowedBy = allowed
		}
		again = "Resuming at " + e.FailedStep
	}
	body := fmt.Sprintf("%s. %s at %s (%d of %d).", hitLimit(limit, e.FailedStep), again, clock(at, now), next.Retried[UsageLimit], policy.Retries)
	return next, append(effects, Post{Body: body}), true
}

// pastLimit says why a job a usage limit stopped does not wait for it.
func pastLimit(job Job, e RunEnded, now time.Time) string {
	limit, policy := *e.UsageLimit, e.Retry[UsageLimit]
	resets := hitLimit(limit, e.FailedStep) + ", which resets at " + clock(limit.ResetsAt, now)
	if job.Retried[UsageLimit] >= policy.Retries {
		if policy.Retries == 0 {
			return resets + ". The pipeline waits for no usage limit."
		}
		return fmt.Sprintf("%s. The job has waited for a usage limit %d times, as often as the pipeline allows.", resets, job.Retried[UsageLimit])
	}
	return fmt.Sprintf("%s. That is more than the %s the pipeline waits.", resets, formatDuration(policy.MaxWait))
}

func hitLimit(limit Limit, step string) string {
	switch {
	case limit.Harness != "":
		return limit.Harness + " hit its usage limit"
	case step != "":
		return "Step " + step + " hit a usage limit"
	}
	return "A step hit a usage limit"
}

// clock is at in UTC, with its date when it is not on now's day.
func clock(at, now time.Time) string {
	at, now = at.UTC(), now.UTC()
	if y, m, d := at.Date(); y == now.Year() && m == now.Month() && d == now.Day() {
		return at.Format("15:04 UTC")
	}
	return at.Format("Jan 2 15:04 UTC")
}
