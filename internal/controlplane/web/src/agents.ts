import { Isolation, type AgentRef } from "@/gen/jidoka/v1/runners_pb";
import type { Pipeline } from "@/gen/jidoka/v1/pipelines_pb";

// The harnesses Jidoka runs, by the name an agent file gives.
const harnesses: Record<string, string> = { claude: "Claude Code", codex: "Codex", agy: "Antigravity", pi: "Pi" };

export function harnessLabel(harness = ""): string {
  return harnesses[harness] || harness;
}

// harnessList names harnesses for a sentence: "Codex", "Antigravity and Codex".
export function harnessList(names: readonly string[] = []): string {
  const labels = names.map(harnessLabel);
  if (labels.length < 2) return labels.join("");
  return `${labels.slice(0, -1).join(", ")} and ${labels.at(-1)}`;
}

// labelList names host labels for a sentence: "label macos", "labels arm64 and macos".
export function labelList(labels: readonly string[] = []): string {
  if (!labels.length) return "";
  const joined = labels.length < 2 ? labels[0] : `${labels.slice(0, -1).join(", ")} and ${labels.at(-1)}`;
  return `${labels.length === 1 ? "label" : "labels"} ${joined}`;
}

// The isolation levels a runner gives, weakest first: as a fact on their own,
// and inside a sentence. Every runner gives none, so no run waits for it.
const isolations: Partial<Record<Isolation, { alone: string; inSentence: string }>> = {
  [Isolation.NONE]: { alone: "No isolation", inSentence: "" },
  [Isolation.PROCESS]: { alone: "Process isolation", inSentence: "process isolation" },
  [Isolation.CONTAINER]: { alone: "Container isolation", inSentence: "container isolation" },
  [Isolation.GVISOR]: { alone: "gVisor isolation", inSentence: "gVisor isolation" },
  [Isolation.MICROVM]: { alone: "MicroVM isolation", inSentence: "microVM isolation" },
};

// isolationLabel says how strongly a runner keeps a run from its host: "gVisor isolation".
export function isolationLabel(isolation: Isolation): string {
  return isolations[isolation]?.alone ?? "";
}

// isolationNeed names the least isolation queued runs wait for, for a
// sentence: "at least gVisor isolation". It is empty when they wait for none.
export function isolationNeed(isolation = Isolation.UNSPECIFIED): string {
  const name = isolations[isolation]?.inSentence;
  return name ? `at least ${name}` : "";
}

// runnerNeeds names what queued runs wait for and no online runner has, for a
// sentence: "Codex and label gpu", "at least gVisor isolation".
export function runnerNeeds(harnesses: readonly string[] = [], labels: readonly string[] = [], isolation = Isolation.UNSPECIFIED): string {
  return [harnessList(harnesses), labelList(labels), isolationNeed(isolation)].filter(Boolean).join(" and ");
}

// waitingForRunner says what a queued job waits for: any runner, or one with
// the harnesses, host labels or isolation no online runner has.
export function waitingForRunner(harnesses: readonly string[] = [], labels: readonly string[] = [], isolation = Isolation.UNSPECIFIED): string {
  const needs = runnerNeeds(harnesses, labels, isolation);
  return needs ? `Waiting for a runner with ${needs}` : "Waiting for a runner";
}

// agentSummary says what runs an agent: its model, or the harness's default
// model when the agent names none.
export function agentSummary(agent: Pick<AgentRef, "harness" | "model">): string {
  return agent.model || `${harnessLabel(agent.harness)} default`;
}

// agentTitle is the full description, for a tooltip or a screen reader.
export function agentTitle(agent: Pick<AgentRef, "name" | "harness" | "model">): string {
  return `Agent ${agent.name}, on ${harnessLabel(agent.harness)}, model ${agent.model || "the harness default"}`;
}

// pipelineAgents lists each agent a pipeline runs once, in the order its steps
// first run them.
export function pipelineAgents(pipeline: Pipeline | undefined): AgentRef[] {
  const seen = new Map<string, AgentRef>();
  for (const step of pipeline?.steps || []) {
    for (const agent of step.agents || []) {
      const key = `${agent.name}\u0000${agent.harness}\u0000${agent.model || ""}`;
      if (!seen.has(key)) seen.set(key, agent);
    }
  }
  return [...seen.values()];
}
