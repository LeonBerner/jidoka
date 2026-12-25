package engine_test

import (
	"context"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

type noCheckpoint struct{}

func (noCheckpoint) LatestCheckpoint(context.Context, string) (string, *runnerv1.Checkpoint, error) {
	return "", nil, jobs.ErrNoCheckpoint
}

func TestAGateWithNoCheckpointShowsNoJobsToStart(t *testing.T) {
	loaded := &factory.Factory{Pipelines: map[string]factory.Pipeline{"approved": {Name: "approved", Steps: []runnerv1.Step{
		{Name: "approve", Gate: &runnerv1.Gate{}},
		{Name: "start-work", Trigger: &runnerv1.Trigger{From: "jobs.json", Pipelines: []string{"approved"}, Max: 1}},
	}}}}
	actions := engine.PersonActions{Jobs: noCheckpoint{}, Factory: func() *factory.Factory { return loaded }}
	waiting := jobstore.Job{Agent: "approved", Job: jobs.Job{State: jobs.Waiting, Gate: &jobs.Gate{Step: "approve"}}}
	if triggers, err := actions.GateTriggers(t.Context(), waiting); err != nil || len(triggers) != 0 {
		t.Fatalf("GateTriggers = %v, %v; want none and no error", triggers, err)
	}
}
