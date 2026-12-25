package controlplane

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/apicall"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/fleet"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

type runnerAPI struct {
	current *current
	callers apicall.Callers
	fleet   *fleet.Store
	store   *jobstore.Store
	runs    *runstore.Store
	engine  *engine.Engine
	now     func() time.Time
	log     io.Writer
}

func (a runnerAPI) ListRunners(ctx context.Context, _ *connect.Request[jidokav1.ListRunnersRequest]) (*connect.Response[jidokav1.ListRunnersResponse], error) {
	view, err := a.fleetView(ctx)
	if err != nil {
		return nil, apicall.Error(err)
	}
	response := &jidokav1.ListRunnersResponse{Queue: queueMessage(view.Queue)}
	for _, runner := range view.Runners {
		response.Runners = append(response.Runners, a.runnerMessage(runner, view.Jobs[runner.Name], view.Hidden[runner.Name]))
	}
	for _, known := range contract.KnownHarnesses() {
		response.Harnesses = append(response.Harnesses, &jidokav1.Harness{
			Name:          known.Name,
			Title:         known.Title,
			Efforts:       known.Efforts,
			Advisor:       known.Advisor,
			ModelExamples: known.ModelExamples,
		})
	}
	return connect.NewResponse(response), nil
}

func (a runnerAPI) RemoveRunner(ctx context.Context, request *connect.Request[jidokav1.RemoveRunnerRequest]) (*connect.Response[jidokav1.RemoveRunnerResponse], error) {
	name := request.Msg.GetName()
	err := a.fleet.RemoveRunner(ctx, name, a.now().Add(-fleet.OnlineWindow))
	switch {
	case errors.Is(err, fleet.ErrNotFound):
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("no runner is named %q", name))
	case errors.Is(err, fleet.ErrRunnerBusy):
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("runner %q has running jobs, so it cannot be removed until they end", name))
	case errors.Is(err, fleet.ErrRunnerOnline):
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("runner %q is online, so it cannot be removed; stop it first", name))
	case err != nil:
		return nil, apicall.Error(err)
	}
	caller, _ := principalFromContext(ctx)
	fmt.Fprintf(a.log, "jidoka: %s removed runner %q\n", caller.Name, name)
	return connect.NewResponse(&jidokav1.RemoveRunnerResponse{}), nil
}

func (a runnerAPI) runnerMessage(runner fleet.Runner, jobs []jobstore.RunnerJob, hidden int) *jidokav1.Runner {
	message := &jidokav1.Runner{
		Name:        runner.Name,
		Kind:        runner.Kind,
		Harnesses:   runner.Harnesses,
		Labels:      runner.Labels,
		Isolation:   isolations.value(runner.Isolation.String(), jidokav1.Isolation_ISOLATION_UNSPECIFIED),
		Probed:      runner.Probed,
		Slots:       int32(runner.Slots),
		LastContact: timestamp(runner.LastContact),
		HiddenJobs:  int32(hidden),
		Online:      runner.Online(a.now()),
	}
	for _, job := range jobs {
		message.Jobs = append(message.Jobs, &jidokav1.RunnerJob{
			RunId:         job.RunID,
			JobId:         job.JobID,
			Title:         job.Title,
			StartedAt:     timestamp(job.StartedAt),
			Step:          job.Step,
			StepStartedAt: timestampPointer(job.StepStartedAt),
			Action:        job.Action,
			Pipeline:      job.Pipeline,
			Harness:       job.Harness,
			Model:         job.Model,
			Effort:        job.Effort,
			Advisor:       job.Advisor,
			Agents:        agentRefs(job.Agents),
		})
	}
	return message
}

func agentRefs(agents []runnerv1.Agent) []*jidokav1.AgentRef {
	refs := make([]*jidokav1.AgentRef, 0, len(agents))
	for _, agent := range agents {
		refs = append(refs, &jidokav1.AgentRef{Name: agent.Name, Harness: agent.Harness, Model: agent.Model, Effort: agent.Effort, Advisor: agent.Advisor})
	}
	return refs
}

func queueMessage(queue runstore.Queue) *jidokav1.RunQueue {
	message := &jidokav1.RunQueue{Waiting: int32(queue.Waiting), OldestQueuedAt: timestampPointer(queue.Oldest)}
	for _, wait := range queue.Blocked {
		message.Blocked = append(message.Blocked, &jidokav1.BlockedRuns{
			Harnesses: wait.Harnesses,
			Labels:    wait.Labels,
			Isolation: neededIsolation(wait.Isolation),
			Waiting:   int32(wait.Waiting),
		})
	}
	return message
}

func timestamp(at time.Time) *timestamppb.Timestamp {
	if at.IsZero() {
		return nil
	}
	return timestamppb.New(at)
}

func timestampPointer(at *time.Time) *timestamppb.Timestamp {
	if at == nil {
		return nil
	}
	return timestamp(*at)
}
