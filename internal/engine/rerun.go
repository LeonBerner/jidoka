package engine

import (
	"context"
	"strings"

	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/orchestrator"
)

func (p PersonActions) Rerun(ctx context.Context, id, by string, actsFor jobs.ActsFor, again jobstore.Again) (jobstore.Job, error) {
	if again.FromStep == "" && again.AllowHeldPush {
		return jobstore.Job{}, refused(AskInvalid, "allow_held_push needs from_step, the step that held the push")
	}
	job, err := p.Access.Writable(ctx, id, actsFor, "run a job again")
	if err != nil {
		return jobstore.Job{}, err
	}
	if again.FromStep != "" {
		if err := p.mayResume(ctx, job, again.FromStep); err != nil {
			return jobstore.Job{}, err
		}
	}
	return p.Signals.Signal(ctx, id, orchestrator.Rerun{By: by, ActsFor: actsFor, FromStep: again.FromStep, AllowHeldPush: again.AllowHeldPush, Budget: again.Budget})
}

func (p PersonActions) mayResume(ctx context.Context, job jobstore.Job, from string) error {
	if job.State == jobs.Working || job.State == jobs.Waiting {
		return jobs.ErrStillWorking
	}
	pipeline, ok := p.Factory().Pipeline(job.Agent)
	if !ok {
		return nil
	}
	resume := pipelineStepIndex(pipeline.Steps, from)
	if resume < 0 {
		return refused(AskInvalid, "step %q is not in pipeline %q", from, job.Agent)
	}
	if resume <= max(0, pipelineStepIndex(pipeline.Steps, "checkout")) {
		return refused(AskInvalid, "cannot resume from step %q; use a full rerun instead", from)
	}
	_, checkpoint, err := p.Jobs.LatestCheckpoint(ctx, job.ID)
	if err != nil {
		return err
	}
	if failed := pipelineStepIndex(pipeline.Steps, checkpoint.FailedStep); failed >= 0 && resume > failed {
		return refused(AskInvalid, "cannot resume from step %q after failed step %q", from, checkpoint.FailedStep)
	}
	return nil
}

func (p PersonActions) Reply(ctx context.Context, id, by string, actsFor jobs.ActsFor, message string) (jobstore.Job, error) {
	message = strings.TrimSpace(message)
	switch {
	case message == "":
		return jobstore.Job{}, refused(AskInvalid, "a reply needs a message")
	case len(message) > maxMessageBytes:
		return jobstore.Job{}, refused(AskInvalid, "a reply is at most %d bytes, and this one is %d", maxMessageBytes, len(message))
	}
	job, err := p.Access.Writable(ctx, id, actsFor, "take a reply to a job")
	if err != nil {
		return jobstore.Job{}, err
	}
	if job.Eval {
		return jobstore.Job{}, refused(StateForbids, "an eval job replays another job, so it takes no reply")
	}
	return p.Signals.Signal(ctx, id, orchestrator.Reply{By: by, ActsFor: actsFor, Comments: []jobs.Comment{{Body: message}}})
}
