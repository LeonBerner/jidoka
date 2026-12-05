// What Settings → Pipelines and agents knows about the factory: how a step is
// classed and previewed, how agents group by prompt and by the pipelines that
// run them, and the words the page says. Pure, so it can be tested apart from
// the page.
import type { Agent, AgentUse } from "@/gen/jidoka/v1/agents_pb";
import type { AgentRef } from "@/gen/jidoka/v1/runners_pb";
import type { StepDefinition } from "@/gen/jidoka/v1/pipelines_pb";

// StepKind is what a pipeline step does: wait at a gate, start another
// pipeline, run an agent directly, run a shell script that invokes agents, or
// run shell alone.
export type StepKind = "gate" | "trigger" | "agent" | "script_agent" | "shell";

// stepKind classifies a pipeline step.
export function stepKind(step: Pick<StepDefinition, "gate" | "trigger" | "agents" | "run" | "scripts">): StepKind {
  if (step.gate) return "gate";
  if (step.trigger) return "trigger";
  if (!step.agents.length) return "shell";
  const run = step.run.trim();
  if (!step.scripts.length && step.agents.length === 1 && (!run || run === `jidoka agent ${step.agents[0].name}`)) return "agent";
  return "script_agent";
}

// stepShellPreview is the first line of a shell-only step's command, for its
// compact pipeline node.
function stepShellPreview(step: StepDefinition): string {
  if (step.gate || step.trigger || step.agents.length > 0) return "";
  return step.run.trim().split("\n")[0]?.trim() || "";
}

// stepNodePreview is the short preview shown inside a compact pipeline node for
// non-agent steps (gate message, trigger target pipeline, or shell command).
export function stepNodePreview(step: StepDefinition): string {
  const kind = stepKind(step);
  if (kind === "gate") return step.gate?.message.trim().split("\n")[0]?.trim() || "";
  if (kind === "trigger") return step.trigger ? `→ ${step.trigger.pipeline}` : "";
  if (kind === "shell") return stepShellPreview(step);
  return "";
}

// sortedEntries returns [key, value] pairs of an object in alphabetical key order.
export function sortedEntries(map: Record<string, string> | undefined): [string, string][] {
  return Object.entries(map ?? {}).sort(([a], [b]) => a.localeCompare(b));
}

// durationShort formats milliseconds as a compact duration such as "5m" or "1h 30m".
export function durationShort(millis: number | undefined): string {
  if (!millis || millis <= 0) return "";
  const totalSeconds = Math.round(millis / 1000);
  const hours = Math.floor(totalSeconds / 3600);
  const minutes = Math.floor((totalSeconds % 3600) / 60);
  const seconds = totalSeconds % 60;
  const parts = [];
  if (hours) parts.push(`${hours}h`);
  if (minutes) parts.push(`${minutes}m`);
  if (seconds && !hours) parts.push(`${seconds}s`);
  return parts.join(" ");
}

// agentOverridden reports whether a step runs an agent on a different harness
// or model than the agent file's own front matter.
export function agentOverridden(stepAgent: Pick<AgentRef, "harness" | "model"> | undefined, fileAgent: Pick<Agent, "harness" | "model"> | undefined): boolean {
  if (!stepAgent || !fileAgent) return false;
  return stepAgent.harness !== fileAgent.harness || stepAgent.model !== fileAgent.model;
}

// agentFrontMatter formats an agent file's front matter fields as YAML lines.
export function agentFrontMatter(agent: Pick<Agent, "harness" | "model" | "command"> | undefined): string {
  if (!agent) return "";
  const lines = [];
  if (agent.harness) lines.push(`harness: ${agent.harness}`);
  if (agent.model) lines.push(`model: ${agent.model}`);
  if (agent.command) lines.push(`command: ${agent.command}`);
  return lines.join("\n");
}

export function pipelinesLine(pipelines: unknown[], agents: unknown[]): string {
  const count = (list: unknown[], one: string, many: string) => `${list.length} ${list.length === 1 ? one : many}`;
  return `${count(pipelines, "pipeline", "pipelines")} and ${count(agents, "agent", "agents")}.`;
}

// factoryUpdateLine says how many shipped factory files are out of date.
export function factoryUpdateLine(updates: unknown[]): string {
  if (!updates.length) return "";
  return updates.length === 1
    ? "1 factory file is out of date."
    : `${updates.length} factory files are out of date.`;
}

// agentPipelines are the pipelines that run an agent, in the order its uses
// first name them.
export function agentPipelines(agent: Pick<Agent, "uses">): string[] {
  return [...new Set(agent.uses.map(use => use.pipeline))];
}

// A use of an agent, with the agent file whose use it is.
export type GroupUse = AgentUse & { agent: string };

// AgentGroup is agents that share a prompt, as one row. primary is the one it
// is named for, and variants are every agent in it, primary first.
export type AgentGroup = {
  key: string;
  primary: Agent;
  variants: Agent[];
  pipelines: string[];
  uses: GroupUse[];
  harnesses: string[];
  prompt: string;
};

export type GroupedAgents = {
  primary: AgentGroup[];
  pipelineGroups: { pipeline: string; groups: AgentGroup[] }[];
  unused: AgentGroup[];
  hasShared: boolean;
};

function makeGroup(variants: Agent[]): AgentGroup {
  const sorted = [...variants].sort((a, b) =>
    agentPipelines(b).length - agentPipelines(a).length ||
    a.name.length - b.name.length ||
    a.name.localeCompare(b.name),
  );
  const primary = sorted[0];
  const pipelines = new Set<string>();
  const uses: GroupUse[] = [];
  for (const variant of sorted) {
    for (const pipeline of agentPipelines(variant)) pipelines.add(pipeline);
    for (const use of variant.uses) uses.push({ ...use, agent: variant.name });
  }
  return {
    key: primary.name,
    primary,
    variants: sorted,
    pipelines: [...pipelines].sort((a, b) => a.localeCompare(b)),
    uses,
    harnesses: [...new Set(sorted.map(variant => variant.harness).filter(Boolean))],
    prompt: primary.prompt.trim(),
  };
}

const byPrimaryName = (a: AgentGroup, b: AgentGroup) => a.primary.name.localeCompare(b.primary.name);

// groupAgents organizes agent files so reusable roles stand out, agents with
// identical prompts collapse into one group, pipeline-specific agents group by
// pipeline, and unused agents can stay collapsed.
export function groupAgents(agents: Agent[]): GroupedAgents {
  const active = agents.filter(agent => agent.uses.length > 0);
  const unused = agents.filter(agent => agent.uses.length === 0);

  const byPrompt = new Map<string, Agent[]>();
  const activeBuckets: Agent[][] = [];
  for (const agent of active) {
    const promptKey = agent.prompt.trim();
    if (!promptKey) {
      activeBuckets.push([agent]);
      continue;
    }
    let bucket = byPrompt.get(promptKey);
    if (!bucket) {
      bucket = [];
      byPrompt.set(promptKey, bucket);
      activeBuckets.push(bucket);
    }
    bucket.push(agent);
  }

  const groups = activeBuckets.map(makeGroup).sort(byPrimaryName);
  const shared = groups.filter(group => group.pipelines.length > 1 || group.variants.length > 1);
  const singlePipeline = groups.filter(group => !shared.includes(group));

  const byPipeline = new Map<string, AgentGroup[]>();
  for (const group of singlePipeline) {
    const pipeline = group.pipelines[0];
    byPipeline.set(pipeline, [...byPipeline.get(pipeline) ?? [], group]);
  }
  const pipelineGroups = [...byPipeline.keys()].sort((a, b) => a.localeCompare(b)).map(pipeline => ({ pipeline, groups: byPipeline.get(pipeline)! }));
  const unusedGroups = unused.map(agent => makeGroup([agent])).sort(byPrimaryName);

  if (shared.length > 0) return { primary: shared, pipelineGroups, unused: unusedGroups, hasShared: true };
  if (pipelineGroups.length > 1) return { primary: [], pipelineGroups, unused: unusedGroups, hasShared: false };
  return { primary: singlePipeline, pipelineGroups: [], unused: unusedGroups, hasShared: false };
}
