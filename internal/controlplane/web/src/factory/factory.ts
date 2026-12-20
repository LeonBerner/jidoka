// What the Factory pages show, worked out from the factory and GetStats. Pure,
// so it can be tested apart from the pages.
import type { Agent } from "@/gen/jidoka/v1/agents_pb";
import type { GetFactoryChangesResponse, ListPipelinesResponse, Pipeline, StepDefinition } from "@/gen/jidoka/v1/pipelines_pb";
import type { AgentChoice } from "../agents";
import { doneRate, formatCount, formatMillis, formatPercent, formatUSD, type ModelStats, type StatsGroup, type StatsView } from "../stats";

export const factoryDays = 30;

const pipelineFile = (name: string) => `factory/pipelines/${name}.yaml`;
const agentFile = (name: string) => `factory/agents/${name}.md`;

// A figure with nothing to count says so in words.
export type PipelineFigures = { jobs: string; successRate: string; costPerJob: string; medianRun: string };

// isDefault says a job that names no pipeline runs this one. figures are
// missing until GetStats answers.
export type PipelineRow = { pipeline: Pipeline; file: string; isDefault: boolean; figures?: PipelineFigures };

export type AgentSteps = { step: string; pipelines: string[] };

export type AgentFigures = { stepSuccess: string; costPerStep: string };

// figures are missing until GetStats answers.
export type AgentRow = { agent: Agent; file: string; steps: AgentSteps[]; figures?: AgentFigures };

// pipelineRows keeps the order of ListPipelines. A pipeline GetStats does not
// name ran no job.
export function pipelineRows(listed: Pick<ListPipelinesResponse, "pipelines" | "defaultPipeline">, stats: StatsView | undefined): PipelineRow[] {
  const groups = new Map(stats?.byPipeline.map(group => [group.name, group]));
  return listed.pipelines.map(pipeline => ({
    pipeline,
    file: pipelineFile(pipeline.name),
    isDefault: pipeline.name === listed.defaultPipeline,
    figures: stats && pipelineFigures(groups.get(pipeline.name)),
  }));
}

function pipelineFigures(group: StatsGroup | undefined): PipelineFigures {
  const jobs = group?.jobs?.total ?? 0;
  return {
    jobs: formatCount(jobs),
    successRate: formatPercent(doneRate(group)),
    costPerJob: costPer(group, jobs),
    medianRun: formatMillis(group?.runTime),
  };
}

export function agentRows(agents: Agent[], stats: StatsView | undefined): AgentRow[] {
  return agents.map(agent => ({
    agent,
    file: agentFile(agent.name),
    steps: agentSteps(agent),
    figures: stats && agentFigures(agent, stats.modelSteps),
  }));
}

// A step that several pipelines share is one entry.
function agentSteps(agent: Pick<Agent, "uses">): AgentSteps[] {
  const byStep = new Map<string, string[]>();
  for (const { step, pipeline } of agent.uses) {
    const pipelines = byStep.get(step) ?? [];
    if (!pipelines.includes(pipeline)) pipelines.push(pipeline);
    byStep.set(step, pipelines);
  }
  return [...byStep].map(([step, pipelines]) => ({ step, pipelines }));
}

const useKey = (step: string, harness: string, model: string) => `${step}\u0000${harness}\u0000${model}`;

// GetStats counts a step by its name. So two pipelines that run the agent in a
// step of the same name are one entry, counted once.
function agentFigures(agent: Pick<Agent, "uses">, modelSteps: ModelStats[]): AgentFigures {
  const uses = new Set(agent.uses.map(use => useKey(use.step, use.harness, use.model)));
  const ran = modelSteps.filter(entry => uses.has(useKey(entry.step, entry.harness, entry.model)));
  const total = (field: "passed" | "failed" | "steps" | "costUsd" | "costUnknown") => ran.reduce((sum, entry) => sum + entry[field], 0);
  const ended = total("passed") + total("failed");
  return {
    stepSuccess: formatPercent(ended ? total("passed") / ended : NaN),
    costPerStep: costPer({ costUsd: total("costUsd"), hasCost: ran.some(entry => entry.hasCost), costUnknown: total("costUnknown") }, total("steps")),
  };
}

type Spend = { costUsd: number; hasCost: boolean; costUnknown: number };

// costPer gives a cost such as "$3.34", with a "+" when some runs reported no
// cost. It gives "Not reported" when none did, and "None yet" when there is
// nothing to share it out over.
function costPer(spend: Spend | undefined, count: number): string {
  if (!spend || !count) return "None yet";
  if (!spend.hasCost && !spend.costUsd) return "Not reported";
  return `${formatUSD(spend.costUsd / count)}${spend.costUnknown > 0 ? "+" : ""}`;
}

// An agent step runs one agent directly. A script_agent step runs a shell
// script that invokes agents.
export type StepKind = "gate" | "trigger" | "agent" | "script_agent" | "shell";

export function stepKind(step: Pick<StepDefinition, "gate" | "trigger" | "agents" | "run" | "scripts">): StepKind {
  if (step.gate) return "gate";
  if (step.trigger) return "trigger";
  if (!step.agents.length) return "shell";
  const run = step.run.trim();
  if (!step.scripts.length && step.agents.length === 1 && (!run || run === `jidoka agent ${step.agents[0].name}`)) return "agent";
  return "script_agent";
}

// A step that runs an agent shows its agents instead of a preview.
export function stepPreview(step: StepDefinition): string {
  const kind = stepKind(step);
  if (kind === "gate") return step.gate?.message.trim().split("\n")[0]?.trim() || "";
  if (kind === "trigger") return step.trigger ? `→ ${step.trigger.from ? `${step.trigger.pipelines.join(", ")} from ${step.trigger.from}` : step.trigger.pipeline}` : "";
  if (kind === "shell") return step.run.trim().split("\n")[0]?.trim() || "";
  return "";
}

export function sortedEntries(map: Record<string, string> | undefined): [string, string][] {
  return Object.entries(map ?? {}).sort(([a], [b]) => a.localeCompare(b));
}

// "5m" or "1h 30m".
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

// agentOverridden compares what a step's agent runs on with the agent file's own
// front matter.
export function agentOverridden(stepAgent: AgentChoice | undefined, fileAgent: AgentChoice | undefined): boolean {
  if (!stepAgent || !fileAgent) return false;
  return (["harness", "model", "effort", "advisor"] as const).some(key => (stepAgent[key] ?? "") !== (fileAgent[key] ?? ""));
}

export function agentFrontMatter(agent: AgentChoice & Pick<Agent, "command"> | undefined): string {
  if (!agent) return "";
  return (["harness", "model", "effort", "advisor", "command"] as const).filter(key => agent[key]).map(key => `${key}: ${agent[key]}`).join("\n");
}

export function factoryUpdateLine(updates: unknown[]): string {
  if (!updates.length) return "";
  return updates.length === 1
    ? "1 factory file is out of date."
    : `${updates.length} factory files are out of date.`;
}

export function factoryFilesLine(files: number): string {
  return files === 1 ? "1 factory file changed since the last reload" : `${files} factory files changed since the last reload`;
}

// Any page of the Factory shows the factory directory's changes while a file
// differs or the directory does not load. A pipeline's page shows them only
// while they touch that pipeline.
export function showsFactoryChanges(changes: GetFactoryChangesResponse | undefined, pipeline?: string): changes is GetFactoryChangesResponse {
  if (!changes || (!changes.files.length && !changes.problem)) return false;
  return pipeline === undefined || changes.pipelines.includes(pipeline);
}
