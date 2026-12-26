package controlplane

import (
	"context"
	"slices"
	"strings"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
)

type agentAPI struct{ current *current }

func (a agentAPI) ListAgents(context.Context, *connect.Request[tsunev1.ListAgentsRequest]) (*connect.Response[tsunev1.ListAgentsResponse], error) {
	loaded := a.current.Settings().Factory
	response := &tsunev1.ListAgentsResponse{}
	if loaded == nil {
		return connect.NewResponse(response), nil
	}
	uses := map[string][]*tsunev1.AgentUse{}
	for _, pipeline := range pipelineMessages(loaded) {
		for _, step := range pipeline.Steps {
			for _, agent := range step.Agents {
				use := &tsunev1.AgentUse{Pipeline: pipeline.Name, Step: step.Name, Options: agent.Options}
				if !slices.ContainsFunc(uses[agent.Name], func(seen *tsunev1.AgentUse) bool { return proto.Equal(seen, use) }) {
					uses[agent.Name] = append(uses[agent.Name], use)
				}
			}
		}
	}
	for name, agent := range loaded.Agents {
		response.Agents = append(response.Agents, &tsunev1.Agent{
			Name:    name,
			Options: optionsToAPI(agent.AgentOptions),
			Command: agent.Program,
			Prompt:  strings.ToValidUTF8(agent.Prompt, "\uFFFD"),
			Uses:    uses[name],
		})
	}
	slices.SortFunc(response.Agents, func(a, b *tsunev1.Agent) int { return strings.Compare(a.Name, b.Name) })
	return connect.NewResponse(response), nil
}
