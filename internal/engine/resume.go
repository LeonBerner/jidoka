package engine

import (
	"context"
	"errors"
	"fmt"

	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

var ErrGateUnresumable = errors.New("gate cannot be resumed")

func unresumable(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrGateUnresumable, fmt.Sprintf(format, args...))
}

type judgedJob struct {
	job        jobstore.Job
	run        string
	failedStep string
	factory    *factory.Factory
}

func (e *Engine) judge(ctx context.Context, jobID string) (judgedJob, error) {
	judged := judgedJob{factory: e.Live.Settings().Factory}
	// Read this before the job: if the job moves on between the two, the store
	// finds another run and refuses.
	run, checkpoint, err := e.Store.LatestCheckpoint(ctx, jobID)
	switch {
	case err == nil:
		judged.run, judged.failedStep = run, checkpoint.FailedStep
	case !errors.Is(err, jobs.ErrNoCheckpoint):
		return judgedJob{}, err
	}
	judged.job, err = e.Store.Job(ctx, jobID)
	return judged, err
}

func (j judgedJob) stepAfterGate() (string, error) {
	job := j.job
	if job.State != jobs.Waiting {
		return "", jobs.ErrNotWaiting
	}
	if job.Gate == nil || job.Gate.Step == "" {
		return "", unresumable("job %q has no active gate step", job.ID)
	}
	step := job.Gate.Step
	pipeline, ok := j.factory.Pipeline(job.Agent)
	if !ok {
		return "", unresumable("pipeline %q is no longer in the factory; cancel this job instead", job.Agent)
	}
	gate := pipelineStepIndex(pipeline.Steps, step)
	switch {
	case gate < 0:
		return "", unresumable("gate step %q is no longer in pipeline %q; cancel this job instead", step, job.Agent)
	case pipeline.Steps[gate].Gate == nil:
		return "", unresumable("step %q in pipeline %q is no longer a gate; cancel this job instead", step, job.Agent)
	case gate+1 >= len(pipeline.Steps):
		return "", unresumable("gate step %q has no following step in pipeline %q; cancel this job instead", step, job.Agent)
	case j.run == "":
		return "", jobs.ErrNoCheckpoint
	}
	return pipeline.Steps[gate+1].Name, nil
}

func (j judgedJob) stepToSendBack() (string, error) {
	if j.job.State != jobs.Waiting {
		return "", jobs.ErrNotWaiting
	}
	step := sendBackStep(j.factory, j.job)
	if step == "" {
		return "", errNoSendBack(j.job)
	}
	if j.run == "" {
		return "", jobs.ErrNoCheckpoint
	}
	return step, nil
}

func sendBackStep(loaded *factory.Factory, job jobstore.Job) string {
	if job.State != jobs.Waiting || job.Gate == nil {
		return ""
	}
	pipeline, _ := loaded.Pipeline(job.Agent)
	return pipeline.SendBackTo[job.Gate.Step]
}

func errNoSendBack(job jobstore.Job) error {
	return unresumable("pipeline %q has no step to send the job back to; set send_back_to on its gate, or deny the gate", job.Agent)
}

func (j judgedJob) mayResume(from string) error {
	if j.job.State == jobs.Working || j.job.State == jobs.Waiting {
		return jobs.ErrStillWorking
	}
	pipeline, ok := j.factory.Pipeline(j.job.Agent)
	if !ok {
		return refused(AskInvalid, "pipeline %q is no longer in the factory; put it back and use a full rerun instead", j.job.Agent)
	}
	resume := pipelineStepIndex(pipeline.Steps, from)
	if resume < 0 {
		return refused(AskInvalid, "step %q is not in pipeline %q", from, j.job.Agent)
	}
	if resume <= max(0, pipelineStepIndex(pipeline.Steps, "checkout")) {
		return refused(AskInvalid, "cannot resume from step %q; use a full rerun instead", from)
	}
	if j.run == "" {
		return jobs.ErrNoCheckpoint
	}
	failed := pipelineStepIndex(pipeline.Steps, j.failedStep)
	if failed < 0 {
		return refused(AskInvalid, "the last run failed at step %q, which is no longer in pipeline %q; use a full rerun instead", j.failedStep, j.job.Agent)
	}
	if resume > failed {
		return refused(AskInvalid, "cannot resume from step %q after failed step %q", from, j.failedStep)
	}
	return nil
}
