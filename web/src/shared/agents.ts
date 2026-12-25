import type { AgentRef } from "@/gen/jidoka/v1/runners_pb";
import { harnessLabel, type Harnesses } from "./harnesses";

export type AgentChoice = Pick<AgentRef, "harness" | "model"> & Partial<Pick<AgentRef, "effort" | "advisor">>;

export function agentOptions({ effort, advisor }: Partial<Pick<AgentRef, "effort" | "advisor">>): string[] {
  return [effort, advisor && `advisor ${advisor}`].filter(option => !!option) as string[];
}

export function agentSummary(harnesses: Harnesses, agent: AgentChoice, unnamed = `${harnessLabel(harnesses, agent.harness)} default`): string {
  return [agent.model || unnamed, ...agentOptions(agent)].join(" · ");
}

export function agentTitle(harnesses: Harnesses, agent: AgentChoice & Pick<AgentRef, "name">): string {
  return [`Agent ${agent.name}`, `on ${harnessLabel(harnesses, agent.harness)}`, `model ${agent.model || "the harness default"}`, agent.effort && `effort ${agent.effort}`, agent.advisor && `advisor ${agent.advisor}`].filter(Boolean).join(", ");
}

export function agentKey(agent: AgentChoice & Pick<AgentRef, "name">): string {
  return [agent.name, agent.harness, agent.model, agent.effort, agent.advisor].join("\u0000");
}
