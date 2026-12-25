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

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/apicall"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/factory"
)

type pipelineAPI struct {
	role     Role
	current  *current
	engine   *engine.Engine
	projects connectedProjects
	reload   func(context.Context) (ReloadResult, error)
	log      io.Writer
}

func (a pipelineAPI) ListPipelines(context.Context, *connect.Request[jidokav1.ListPipelinesRequest]) (*connect.Response[jidokav1.ListPipelinesResponse], error) {
	st := a.current.state.Load()
	response := &jidokav1.ListPipelinesResponse{DefaultPipeline: st.config.Server.EffectiveDefaultPipeline()}
	if st.live.Factory != nil {
		response.Pipelines = pipelineMessages(st.live.Factory)
		response.FactoryUpdates = factoryUpdateMessages(st.live.Factory.Updates)
	}
	return connect.NewResponse(response), nil
}

func factoryUpdateMessages(updates []factory.FileUpdate) []*jidokav1.FactoryUpdate {
	var messages []*jidokav1.FactoryUpdate
	for _, update := range updates {
		messages = append(messages, &jidokav1.FactoryUpdate{
			Path:   update.Path,
			Status: factoryFileStatuses.value(string(update.Status), jidokav1.FactoryFileStatus_FACTORY_FILE_STATUS_UNSPECIFIED),
		})
	}
	return messages
}

func (a pipelineAPI) Reload(ctx context.Context, _ *connect.Request[jidokav1.ReloadRequest]) (*connect.Response[jidokav1.ReloadResponse], error) {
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
		fmt.Fprintf(a.log, "jidoka: %s reloaded configuration (%s)\n", caller.Name, strings.Join(result.Changed, "; "))
	case len(result.RestartNeeded) > 0:
		fmt.Fprintf(a.log, "jidoka: %s reloaded configuration (restart required for %s)\n", caller.Name, strings.Join(result.RestartNeeded, ", "))
	default:
		fmt.Fprintf(a.log, "jidoka: %s reloaded configuration (no changes)\n", caller.Name)
	}
	return connect.NewResponse(&jidokav1.ReloadResponse{
		Changed:        result.Changed,
		RestartNeeded:  result.RestartNeeded,
		FactoryWarning: result.FactoryWarning,
		Warnings:       a.projects.homeWarnings(ctx),
	}), nil
}

func pipelineMessages(loaded *factory.Factory) []*jidokav1.Pipeline {
	pipelines := make([]*jidokav1.Pipeline, 0, len(loaded.Pipelines))
	for name, definition := range loaded.Pipelines {
		pipeline := &jidokav1.Pipeline{
			Name:        name,
			Description: definition.Description,
			Extends:     definition.Extends,
			Harness:     definition.Harness,
			Model:       definition.Model,
			Effort:      definition.Effort,
			Advisor:     definition.Advisor,
			RunsOn:      slices.Clone(definition.RunsOn),
			Timeout:     millis(definition.Timeout.Milliseconds()),
		}
		for _, inputName := range slices.Sorted(maps.Keys(definition.Inputs)) {
			spec := definition.Inputs[inputName]
			pipeline.Inputs = append(pipeline.Inputs, &jidokav1.PipelineInput{Name: inputName, Description: spec.Description, DefaultValue: spec.Default})
		}
		for _, spec := range definition.OnMerge {
			pipeline.OnMerge = append(pipeline.OnMerge, &jidokav1.PipelineTrigger{Pipeline: spec.Pipeline, Inputs: maps.Clone(spec.Vars), Sample: spec.Sample})
		}
		pipeline.Steps = stepDefinitions(loaded, definition)
		pipelines = append(pipelines, pipeline)
	}
	slices.SortFunc(pipelines, func(a, b *jidokav1.Pipeline) int { return strings.Compare(a.Name, b.Name) })
	return pipelines
}

func stepDefinitions(loaded *factory.Factory, pipeline factory.Pipeline) []*jidokav1.StepDefinition {
	steps := make([]*jidokav1.StepDefinition, 0, len(pipeline.Steps))
	for _, step := range pipeline.Steps {
		effective := pipeline.EffectiveStep(step)
		definition := &jidokav1.StepDefinition{
			Name:        step.Name,
			Run:         strings.TrimRight(step.Run, "\n"),
			Timeout:     millis(step.TimeoutMillis),
			IdleTimeout: millis(step.IdleTimeoutMillis),
			Agents:      agentRefs(loaded.StepAgents(effective)),
		}
		if gate := effective.Gate; gate != nil {
			definition.Gate = &jidokav1.StepGate{Message: gate.Message, Timeout: millis(gate.TimeoutMillis), Details: gate.Details, SendBackTo: pipeline.SendBackTo[step.Name]}
		}
		if trigger := effective.Trigger; trigger != nil {
			definition.Trigger = &jidokav1.PipelineTrigger{Pipeline: trigger.Pipeline, Inputs: maps.Clone(trigger.Vars), From: trigger.From, Pipelines: slices.Clone(trigger.Pipelines), Max: int32(trigger.Max)}
		}
		for _, script := range loaded.StepScripts(effective) {
			definition.Scripts = append(definition.Scripts, &jidokav1.StepScript{Path: script.Path, Content: script.Content})
		}
		steps = append(steps, definition)
	}
	return steps
}
