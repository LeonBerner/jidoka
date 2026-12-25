import { Isolation, type AgentRef } from "@/gen/jidoka/v1/runners_pb";
import type { Pipeline } from "@/gen/jidoka/v1/pipelines_pb";
import { harnessLabel, harnessList, type Harnesses } from "./harnesses";

export function labelList(labels: readonly string[] = []): string {
  if (!labels.length) return "";
  const joined = labels.length < 2 ? labels[0] : `${labels.slice(0, -1).join(", ")} and ${labels.at(-1)}`;
  return `${labels.length === 1 ? "label" : "labels"} ${joined}`;
}

// Every runner gives none, so no run waits for it.
const isolations: Partial<Record<Isolation, { name: string; inSentence: string }>> = {
  [Isolation.NONE]: { name: "none", inSentence: "" },
  [Isolation.PROCESS]: { name: "process", inSentence: "process isolation" },
  [Isolation.CONTAINER]: { name: "container", inSentence: "container isolation" },
  [Isolation.GVISOR]: { name: "gvisor", inSentence: "gVisor isolation" },
  [Isolation.MICROVM]: { name: "microvm", inSentence: "microVM isolation" },
};

export function isolationName(isolation: Isolation): string {
  return isolations[isolation]?.name ?? "";
}

export function isolationNeed(isolation = Isolation.UNSPECIFIED): string {
  const name = isolations[isolation]?.inSentence;
  return name ? `at least ${name}` : "";
}

export function runnerNeeds(harnesses: Harnesses, names: readonly string[] = [], labels: readonly string[] = [], isolation = Isolation.UNSPECIFIED): string {
  return [harnessList(harnesses, names), labelList(labels), isolationNeed(isolation)].filter(Boolean).join(" and ");
}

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
