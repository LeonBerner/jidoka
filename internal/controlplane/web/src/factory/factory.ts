// What the Factory pages know about the factory: each pipeline and agent as
// the row a page renders, with the figures GetStats has for it, how a step is
// classed and previewed, and the words the pages say. Pure, so it can be
// tested apart from the pages.
import type { Agent } from "@/gen/jidoka/v1/agents_pb";
import type { GetFactoryChangesResponse, ListPipelinesResponse, Pipeline, StepDefinition } from "@/gen/jidoka/v1/pipelines_pb";
import type { AgentRef } from "@/gen/jidoka/v1/runners_pb";
import { doneRate, formatCount, formatMillis, formatPercent, formatUSD, type ModelStats, type StatsGroup, type StatsView } from "../stats";

// factoryDays is how many days back the figures on the Factory pages look.
export const factoryDays = 30;

const pipelineFile = (name: string) => `factory/pipelines/${name}.yaml`;
const agentFile = (name: string) => `factory/agents/${name}.md`;

// PipelineFigures are how a pipeline's jobs went in the last factoryDays days,
// as the words each figure shows. A figure with nothing to count says so.
export type PipelineFigures = { jobs: string; successRate: string; costPerJob: string; medianRun: string };

// PipelineRow is one pipeline as the Factory pages show it: the pipeline as
// its file says, where that file is, whether a job that names no pipeline runs
// it, and its figures, which are missing until GetStats answers.
export type PipelineRow = { pipeline: Pipeline; file: string; isDefault: boolean; figures?: PipelineFigures };

// AgentSteps is a step that runs an agent, and the pipelines it is in.
export type AgentSteps = { step: string; pipelines: string[] };

// AgentFigures are how the steps that run an agent went in the last
// factoryDays days.
export type AgentFigures = { stepSuccess: string; costPerStep: string };

// AgentRow is one agent as the Agents page shows it: the agent as its file
// says, where that file is, the steps that run it, and their figures, which
// are missing until GetStats answers.
export type AgentRow = { agent: Agent; file: string; steps: AgentSteps[]; figures?: AgentFigures };

// pipelineRows is every pipeline ListPipelines lists, in its order, with what
// GetStats says of its jobs. A pipeline GetStats does not name ran no job.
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

// agentRows is every agent ListAgents lists, in its order, with the steps
// that run it and what GetStats says of them.
export function agentRows(agents: Agent[], stats: StatsView | undefined): AgentRow[] {
  return agents.map(agent => ({
    agent,
    file: agentFile(agent.name),
    steps: agentSteps(agent),
    figures: stats && agentFigures(agent, stats.modelSteps),
  }));
}

// agentSteps groups an agent's uses by step, so a step that several
// pipelines share is one entry.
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

// agentFigures adds up the model_steps entries for the steps that run an
// agent, on the harness and model each runs it with. GetStats counts a step by
// its name, so two pipelines that run the agent in a step of the same name are
// one entry, counted once.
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

// costPer is what each of count things cost on average: "$3.34", with a "+"
// when some runs reported no cost, "Not reported" when none did, and "None
// yet" when there is nothing to share it out over.
function costPer(spend: Spend | undefined, count: number): string {
  if (!spend || !count) return "None yet";
  if (!spend.hasCost && !spend.costUsd) return "Not reported";
  return `${formatUSD(spend.costUsd / count)}${spend.costUnknown > 0 ? "+" : ""}`;
}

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

// stepPreview is one line that says what a step without an agent does: a
// gate's question, a trigger's pipeline, or the first line of a shell
// command. A step that runs an agent shows its agents instead.
export function stepPreview(step: StepDefinition): string {
  const kind = stepKind(step);
  if (kind === "gate") return step.gate?.message.trim().split("\n")[0]?.trim() || "";
  if (kind === "trigger") return step.trigger ? `→ ${step.trigger.pipeline}` : "";
  if (kind === "shell") return step.run.trim().split("\n")[0]?.trim() || "";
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

// factoryUpdateLine says how many shipped factory files are out of date.
export function factoryUpdateLine(updates: unknown[]): string {
  if (!updates.length) return "";
  return updates.length === 1
    ? "1 factory file is out of date."
    : `${updates.length} factory files are out of date.`;
}

// factoryFilesLine says how many files of the factory directory differ from
// the live factory.
export function factoryFilesLine(files: number): string {
  return files === 1 ? "1 factory file changed since the last reload" : `${files} factory files changed since the last reload`;
}

// showsFactoryChanges says whether a page shows the factory directory's
// changes: any page of the Factory while a file differs or the directory does
// not load, and a pipeline's page only while they touch that pipeline.
export function showsFactoryChanges(changes: GetFactoryChangesResponse | undefined, pipeline?: string): changes is GetFactoryChangesResponse {
  if (!changes || (!changes.files.length && !changes.problem)) return false;
  return pipeline === undefined || changes.pipelines.includes(pipeline);
}
