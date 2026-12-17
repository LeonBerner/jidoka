import { Isolation, type AgentRef } from "@/gen/jidoka/v1/runners_pb";
import type { Pipeline } from "@/gen/jidoka/v1/pipelines_pb";

const harnesses: Record<string, string> = { claude: "Claude Code", codex: "Codex", agy: "Antigravity", pi: "Pi" };

// harnessLabel names a harness as its log's start line does.
export function harnessLabel(harness = ""): string {
  const program = /^acp:(.+)$/.exec(harness)?.[1];
  if (program) return `${program} (ACP)`;
  return harnesses[harness] || harness;
}

export function harnessList(names: readonly string[] = []): string {
  const labels = names.map(harnessLabel);
  if (labels.length < 2) return labels.join("");
  return `${labels.slice(0, -1).join(", ")} and ${labels.at(-1)}`;
}

export function labelList(labels: readonly string[] = []): string {
  if (!labels.length) return "";
  const joined = labels.length < 2 ? labels[0] : `${labels.slice(0, -1).join(", ")} and ${labels.at(-1)}`;
  return `${labels.length === 1 ? "label" : "labels"} ${joined}`;
}

// Weakest first, with the names runner.yaml uses. Every runner gives none, so no run
// waits for it.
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

// runnerNeeds names what queued runs wait for and no online runner has.
export function runnerNeeds(harnesses: readonly string[] = [], labels: readonly string[] = [], isolation = Isolation.UNSPECIFIED): string {
  return [harnessList(harnesses), labelList(labels), isolationNeed(isolation)].filter(Boolean).join(" and ");
}

// AgentChoice is what an agent runs on. Most agents leave the effort and advisor out.
export type AgentChoice = Pick<AgentRef, "harness" | "model"> & Partial<Pick<AgentRef, "effort" | "advisor">>;

// agentOptions are the options an agent sets beyond its model.
export function agentOptions({ effort, advisor }: Partial<Pick<AgentRef, "effort" | "advisor">>): string[] {
  return [effort, advisor && `advisor ${advisor}`].filter(option => !!option) as string[];
}

// agentSummary reads "claude-opus-5-5 · high · advisor opus".
export function agentSummary(agent: AgentChoice, unnamed = `${harnessLabel(agent.harness)} default`): string {
  return [agent.model || unnamed, ...agentOptions(agent)].join(" · ");
}

export function agentTitle(agent: AgentChoice & Pick<AgentRef, "name">): string {
  return [`Agent ${agent.name}`, `on ${harnessLabel(agent.harness)}`, `model ${agent.model || "the harness default"}`, agent.effort && `effort ${agent.effort}`, agent.advisor && `advisor ${agent.advisor}`].filter(Boolean).join(", ");
}

// agentKey tells one way to run an agent from another.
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
