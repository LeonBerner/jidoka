package engine

import (
	"context"
	"errors"
	"strings"

	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/record"
	"github.com/LeonBerner/jidoka/internal/orchestrator"
)

func (p PersonActions) Rerun(ctx context.Context, id, by string, actsFor jobs.ActsFor, again record.Again) (record.Job, error) {
	if again.FromStep == "" && again.AllowHeldPush {
		return record.Job{}, refused(AskInvalid, "allow_held_push needs from_step, the step that held the push")
	}
	if _, err := p.Access.Writable(ctx, id, actsFor, "run a job again"); err != nil {
		return record.Job{}, err
	}
	queued, err := p.Signals.Signal(ctx, id, orchestrator.Rerun{By: by, ActsFor: actsFor, FromStep: again.FromStep, AllowHeldPush: again.AllowHeldPush, Budget: again.Budget})
	if errors.Is(err, jobs.ErrStale) {
		return record.Job{}, errMovedOn
	}
	return queued, err
}

func (p PersonActions) Reply(ctx context.Context, id, by string, actsFor jobs.ActsFor, message string) (record.Job, error) {
	message = strings.TrimSpace(message)
	switch {
	case message == "":
		return record.Job{}, refused(AskInvalid, "a reply needs a message")
	case len(message) > maxMessageBytes:
		return record.Job{}, refused(AskInvalid, "a reply is at most %d bytes, and this one is %d", maxMessageBytes, len(message))
	}
	job, err := p.Access.Writable(ctx, id, actsFor, "take a reply to a job")
	if err != nil {
		return record.Job{}, err
	}
	if job.Eval {
		return record.Job{}, refused(StateForbids, "an eval job replays another job, so it takes no reply")
	}
	return p.Signals.Signal(ctx, id, orchestrator.Reply{By: by, ActsFor: actsFor, Comments: []jobs.Comment{{Body: message}}})
}
