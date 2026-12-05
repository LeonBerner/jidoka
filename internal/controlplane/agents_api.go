package controlplane

import (
	"context"
	"slices"
	"strings"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
)

// agentAPI serves jidoka.v1.AgentService.
type agentAPI struct{ server *Server }

func (a agentAPI) ListAgents(context.Context, *connect.Request[jidokav1.ListAgentsRequest]) (*connect.Response[jidokav1.ListAgentsResponse], error) {
	loaded := a.server.state().factory
	response := &jidokav1.ListAgentsResponse{}
	if loaded == nil {
		return connect.NewResponse(response), nil
	}
	uses := map[string][]*jidokav1.AgentUse{}
	for _, pipeline := range pipelineMessages(loaded) {
		for _, step := range pipeline.Steps {
			for _, agent := range step.Agents {
				use := &jidokav1.AgentUse{Pipeline: pipeline.Name, Step: step.Name, Harness: agent.Harness, Model: agent.Model}
				if !slices.ContainsFunc(uses[agent.Name], func(seen *jidokav1.AgentUse) bool {
					return seen.Pipeline == use.Pipeline && seen.Step == use.Step && seen.Harness == use.Harness && seen.Model == use.Model
				}) {
					uses[agent.Name] = append(uses[agent.Name], use)
				}
			}
		}
	}
	for name, agent := range loaded.Agents {
		response.Agents = append(response.Agents, &jidokav1.Agent{
			Name:    name,
			Harness: agent.Harness,
			Model:   agent.Model,
			Command: agent.Program,
			Prompt:  agent.Prompt,
			Uses:    uses[name],
		})
	}
	slices.SortFunc(response.Agents, func(a, b *jidokav1.Agent) int { return strings.Compare(a.Name, b.Name) })
	return connect.NewResponse(response), nil
}
