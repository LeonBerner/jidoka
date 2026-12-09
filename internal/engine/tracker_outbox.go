package engine

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/tracker"
)

// maxReason bounds the failure reason or result Jidoka writes on an issue.
const maxReason = 500

// sendTracker tells a job's issue tracker one milestone. The row's key goes to the tracker
// with the write, so a tracker that lets a client name a comment sees a repeat of the
// same comment. Moving an issue to a state is idempotent, and a tracker that takes no key
// can comment twice at most, after a crash between the call and the mark.
func (e *Engine) sendTracker(ctx context.Context, row jobstore.Delivery) error {
	var message jobstore.TrackerMessage
	if err := row.Decode(&message); err != nil {
		return forge.Classify(forge.Permanent, err)
	}
	issue, key := message.Issue, row.Key
	target, err := e.trackerFor(message)
	if err != nil {
		return err
	}
	switch message.Milestone {
	case jobs.MilestoneStarted:
		err = target.Start(ctx, issue, key)
	case jobs.MilestoneGate:
		err = target.Comment(ctx, issue, gateComment(row.JobID, message.Text, e.PublicURL), key)
	case jobs.MilestonePR:
		err = target.Comment(ctx, issue, "Jidoka opened a pull request: "+e.forges().PRURL(message.Repo, message.PR), key)
	case jobs.MilestoneMerged:
		err = target.Finish(ctx, issue, key)
	case jobs.MilestoneClosed:
		err = target.Comment(ctx, issue, "Jidoka's pull request was closed without merging: "+e.forges().PRURL(message.Repo, message.PR), key)
	case jobs.MilestoneFinished:
		err = target.Return(ctx, issue, "Jidoka finished without a pull request: "+clip(message.Text, "Every step passed.")+"\n\nReply here to give it more to go on, and it will run again.", key)
	case jobs.MilestoneFailed:
		err = target.Fail(ctx, issue, clip(message.Text, "The job failed."), key)
	default:
		return forge.Classify(forge.Permanent, fmt.Errorf("unknown tracker milestone %q", message.Milestone))
	}
	if err != nil {
		return fmt.Errorf("tell %s the job %s: %w", message.Source, message.Milestone, err)
	}
	return nil
}

// trackerFor finds the tracker a message is for, by its name and scope. One that is not
// configured now fails the attempt, so the row waits with the reason on it: the config may
// be reloaded, and the row is then sent.
func (e *Engine) trackerFor(message jobstore.TrackerMessage) (tracker.Tracker, error) {
	for _, candidate := range e.Trackers() {
		scope := candidate.Scope()
		if candidate.Name() == message.Source && (scope == "" || strings.HasPrefix(message.Issue, scope+"/")) {
			return candidate, nil
		}
	}
	return nil, fmt.Errorf("no %s tracker is configured for issue %s", message.Source, message.Issue)
}

// clip bounds text Jidoka writes on an issue, with its secrets masked, or
// gives fallback if empty.
func clip(text, fallback string) string {
	// The runner masks what it knows. A token of a known shape that reached
	// the text some other way is masked here, since the issue may be public.
	text = strings.TrimSpace(runnerv1.MaskSecrets(text))
	if text == "" {
		return fallback
	}
	if runes := []rune(text); len(runes) > maxReason {
		return string(runes[:maxReason-1]) + "…"
	}
	return text
}

// gateComment builds the comment posted to a tracker when a job pauses at an
// approval gate. Only the static gate message and job link are included; gate
// details are never posted to external trackers.
func gateComment(jobID, message, publicURL string) string {
	msg := clip(message, "Approval required.")
	if base := strings.TrimRight(strings.TrimSpace(publicURL), "/"); base != "" {
		link := base + "/#/jobs/" + url.PathEscape(jobID)
		return "Jidoka is waiting for approval: " + msg + "\n\nApprove or deny this job in Jidoka: " + link
	}
	return "Jidoka is waiting for approval: " + msg + "\n\nApprove or deny job " + jobID + " in Jidoka."
}
