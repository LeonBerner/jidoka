package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// GateTrigger is a trigger step that reads its jobs from a file and runs after
// a gate. It holds the jobs that it would start, as the file stood when the run
// paused there. The gate shows them, so a person approves the jobs that will
// start, not a summary an agent wrote beside them.
type GateTrigger struct {
	// Step is the trigger step, and From the file it reads.
	Step, From string
	// Jobs are the file's entries, each with the ones under it.
	Jobs []runnerv1.LinkedJob
	// Missing says no step wrote the file before the run paused, so the
	// gate cannot show what the step will start.
	Missing bool
	// Invalid says why the file would start nothing: the step fails on it.
	Invalid string
}

// GateTriggers are the trigger steps with from that come after the gate the
// checkpoint paused at, up to the next gate. Each holds the jobs that it would
// start. A checkpoint taken anywhere but at a gate has none.
func GateTriggers(pipeline factory.Pipeline, checkpoint *runnerv1.Checkpoint) []GateTrigger {
	if checkpoint == nil {
		return nil
	}
	gate := pipelineStepIndex(pipeline.Steps, checkpoint.FailedStep)
	if gate < 0 || pipeline.Steps[gate].Gate == nil {
		return nil
	}
	var found []GateTrigger
	for _, step := range pipeline.Steps[gate+1:] {
		if step.Gate != nil {
			break
		}
		if step.Trigger == nil || step.Trigger.From == "" {
			continue
		}
		trigger := GateTrigger{Step: step.Name, From: step.Trigger.From}
		body, ok := checkpoint.ControlFiles[step.Trigger.From]
		if !ok {
			trigger.Missing = true
		} else if jobs, err := runnerv1.ParseLinkedJobs([]byte(body), step.Trigger.Max); err != nil {
			trigger.Invalid = fmt.Sprintf("%s: %v", step.Trigger.From, err)
		} else {
			trigger.Jobs = jobs
		}
		found = append(found, trigger)
	}
	return found
}

// changedSinceGate is why a trigger step's jobs may not start, or nil. The
// reason is that the run resumed after a gate that showed the step's file, and
// the step reported other jobs than the gate showed. A step between the gate
// and the trigger must not change what a person approved.
func (e *Engine) changedSinceGate(ctx context.Context, fac *factory.Factory, parent jobstore.Job, run runstore.Run, reported runnerv1.TriggerRequest) (*refusedTrigger, error) {
	if run.ResumeFromStep == "" || run.CheckpointRunID == "" {
		return nil, nil
	}
	pipeline, ok := fac.Pipeline(parent.Agent)
	if !ok {
		return nil, nil
	}
	checkpoint, err := e.Runs.Checkpoint(ctx, run.CheckpointRunID)
	if errors.Is(err, runstore.ErrNotFound) {
		return &refusedTrigger{step: reported.Step, reason: "Jidoka no longer has the checkpoint this run resumed from, so it cannot tell whether a gate approved these jobs"}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the checkpoint of run %s: %w", run.CheckpointRunID, err)
	}
	for _, shown := range GateTriggers(pipeline.WithOverride(parent.Override), checkpoint) {
		if shown.Step != reported.Step || shown.Missing || shown.Invalid != "" {
			continue
		}
		approved, err := json.Marshal(shown.Jobs)
		if err != nil {
			return nil, err
		}
		asked, err := json.Marshal(reported.Jobs)
		if err != nil {
			return nil, err
		}
		if bytes.Equal(approved, asked) || (len(shown.Jobs) == 0 && len(reported.Jobs) == 0) {
			return nil, nil
		}
		return &refusedTrigger{step: reported.Step, reason: fmt.Sprintf("%s changed after gate %s showed it, so the jobs it lists now were not approved", shown.From, checkpoint.FailedStep)}, nil
	}
	return nil, nil
}
