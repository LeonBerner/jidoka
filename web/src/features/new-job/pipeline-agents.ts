import type { AgentRef } from "@/gen/tsune/v1/runners_pb";
import type { Pipeline } from "@/gen/tsune/v1/pipelines_pb";
import { agentKey } from "@/shared/agents";

export function pipelineAgents(pipeline: Pipeline | undefined): AgentRef[] {
  const seen = new Map<string, AgentRef>();
  for (const step of pipeline?.steps || []) {
    for (const agent of step.agents || []) {
      const key = agentKey(agent);
      if (!seen.has(key)) seen.set(key, agent);
    }
  }
  return [...seen.values()];
}
