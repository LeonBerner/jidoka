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

var ErrGateUnresumable = errors.New("gate cannot be resumed")

// The gate shows each GateTrigger's jobs, so a person approves the jobs that
// will start, not a summary an agent wrote beside them.
type GateTrigger struct {
	Step, From string
	Jobs       []runnerv1.LinkedJob
	Missing    bool
	Invalid    string
}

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

// changedSinceGate stops a step between the gate and the trigger from changing
// what a person approved.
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
