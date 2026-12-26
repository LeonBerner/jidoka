package jobs

import (
	"fmt"
	"time"

	"github.com/LeonBerner/tsune/internal/runs"
)

// limitGrace is how long after a usage limit resets the job's next run
// starts, so the harness's clock and the control plane's need not agree.
const limitGrace = time.Minute

const placeHeld = time.Hour

func stoppedByLimit(e RunEnded) bool {
	return e.Status == runs.Failed && e.UsageLimit != nil && e.Report == nil
}

// Without a checkpoint, waitOutLimit runs the run that ended again, as a retry
// does, and drops no checkpoint.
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
		allowedBy, allowed := next.PushAllowedBy, next.PushAllowed
		next = next.resume(e.FailedStep, e.Run)
		if e.FailedStep == job.ResumeFromStep {
			next.PushAllowedBy, next.PushAllowed = allowedBy, allowed
		}
		again = "Resuming at " + e.FailedStep
	}
	body := fmt.Sprintf("%s. %s at %s (%d of %d).", hitLimit(limit, e.FailedStep), again, clock(at, now), next.Retried[UsageLimit], policy.Retries)
	return next, append(effects, Post{Body: body}), true
}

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

func clock(at, now time.Time) string {
	at, now = at.UTC(), now.UTC()
	if y, m, d := at.Date(); y == now.Year() && m == now.Month() && d == now.Day() {
		return at.Format("15:04 UTC")
	}
	return at.Format("Jan 2 15:04 UTC")
}
