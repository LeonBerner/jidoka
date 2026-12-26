package controlplane

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"connectrpc.com/connect"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/apicall"
	"github.com/LeonBerner/tsune/internal/engine"
	"github.com/LeonBerner/tsune/internal/factory"
)

type pipelineAPI struct {
	role     Role
	current  *current
	engine   *engine.Engine
	projects connectedProjects
	reload   func(context.Context) (ReloadResult, error)
	log      io.Writer
}

func (a pipelineAPI) ListPipelines(context.Context, *connect.Request[tsunev1.ListPipelinesRequest]) (*connect.Response[tsunev1.ListPipelinesResponse], error) {
	st := a.current.state.Load()
	response := &tsunev1.ListPipelinesResponse{DefaultPipeline: st.config.Server.EffectiveDefaultPipeline()}
	if st.live.Factory != nil {
		response.Pipelines = pipelineMessages(st.live.Factory)
		response.FactoryUpdates = factoryUpdateMessages(st.live.Factory.Updates)
	}
	return connect.NewResponse(response), nil
}

func factoryUpdateMessages(updates []factory.FileUpdate) []*tsunev1.FactoryUpdate {
	var messages []*tsunev1.FactoryUpdate
	for _, update := range updates {
		messages = append(messages, &tsunev1.FactoryUpdate{
			Path:   update.Path,
			Status: factoryFileStatuses.value(string(update.Status), tsunev1.FactoryFileStatus_FACTORY_FILE_STATUS_UNSPECIFIED),
		})
	}
	return messages
}

func (a pipelineAPI) Reload(ctx context.Context, _ *connect.Request[tsunev1.ReloadRequest]) (*connect.Response[tsunev1.ReloadResponse], error) {
	if a.role != RoleAll {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errSplitRoles)
	}
	result, err := a.reload(ctx)
	if errors.Is(err, errReloadInvalid) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New(strings.TrimPrefix(err.Error(), errReloadInvalid.Error()+": ")))
	}
	if err != nil {
		return nil, apicall.Error(err)
	}
	caller, _ := principalFromContext(ctx)
	switch {
	case len(result.Changed) > 0:
		fmt.Fprintf(a.log, "tsune: %s reloaded configuration (%s)\n", caller.Name, strings.Join(result.Changed, "; "))
	case len(result.RestartNeeded) > 0:
		fmt.Fprintf(a.log, "tsune: %s reloaded configuration (restart required for %s)\n", caller.Name, strings.Join(result.RestartNeeded, ", "))
	default:
		fmt.Fprintf(a.log, "tsune: %s reloaded configuration (no changes)\n", caller.Name)
	}
	return connect.NewResponse(&tsunev1.ReloadResponse{
		Changed:        result.Changed,
		RestartNeeded:  result.RestartNeeded,
		FactoryWarning: result.FactoryWarning,
		Warnings:       a.projects.homeWarnings(ctx),
	}), nil
}

func pipelineMessages(loaded *factory.Factory) []*tsunev1.Pipeline {
	pipelines := make([]*tsunev1.Pipeline, 0, len(loaded.Pipelines))
	for name, definition := range loaded.Pipelines {
		pipeline := &tsunev1.Pipeline{
			Name:        name,
			Description: definition.Description,
			Extends:     definition.Extends,
			Options:     optionsToAPI(definition.AgentOptions),
			RunsOn:      slices.Clone(definition.RunsOn),
			Timeout:     millis(definition.Timeout.Milliseconds()),
		}
		for _, inputName := range slices.Sorted(maps.Keys(definition.Inputs)) {
			spec := definition.Inputs[inputName]
			pipeline.Inputs = append(pipeline.Inputs, &tsunev1.PipelineInput{Name: inputName, Description: spec.Description, DefaultValue: spec.Default})
		}
		for _, spec := range definition.OnMerge {
			pipeline.OnMerge = append(pipeline.OnMerge, &tsunev1.PipelineTrigger{Pipeline: spec.Pipeline, Inputs: maps.Clone(spec.Vars), Sample: spec.Sample})
		}
		pipeline.Steps = stepDefinitions(loaded, definition)
		pipelines = append(pipelines, pipeline)
	}
	slices.SortFunc(pipelines, func(a, b *tsunev1.Pipeline) int { return strings.Compare(a.Name, b.Name) })
	return pipelines
}

func stepDefinitions(loaded *factory.Factory, pipeline factory.Pipeline) []*tsunev1.StepDefinition {
	steps := make([]*tsunev1.StepDefinition, 0, len(pipeline.Steps))
	for _, step := range pipeline.Steps {
		effective := pipeline.EffectiveStep(step)
		definition := &tsunev1.StepDefinition{
			Name:        step.Name,
			Run:         strings.TrimRight(step.Run, "\n"),
			Timeout:     millis(step.TimeoutMillis),
			IdleTimeout: millis(step.IdleTimeoutMillis),
			Agents:      agentRefs(loaded.StepAgents(effective)),
		}
		if gate := effective.Gate; gate != nil {
			definition.Gate = &tsunev1.StepGate{Message: gate.Message, Timeout: millis(gate.TimeoutMillis), Details: gate.Details, SendBackTo: pipeline.SendBackTo[step.Name]}
		}
		if trigger := effective.Trigger; trigger != nil {
			definition.Trigger = &tsunev1.PipelineTrigger{Pipeline: trigger.Pipeline, Inputs: maps.Clone(trigger.Vars), From: trigger.From, Pipelines: slices.Clone(trigger.Pipelines), Max: int32(trigger.Max)}
		}
		for _, script := range loaded.StepScripts(effective) {
			definition.Scripts = append(definition.Scripts, &tsunev1.StepScript{Path: script.Path, Content: strings.ToValidUTF8(script.Content, "\uFFFD")})
		}
		steps = append(steps, definition)
	}
	return steps
}
