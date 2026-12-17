import type { MessageInitShape } from "@bufbuild/protobuf";
import { HistoryKind, type CreateJobRequestSchema, type GetJobResponse } from "@/gen/jidoka/v1/jobs_pb";
import type { Pipeline } from "@/gen/jidoka/v1/pipelines_pb";
import type { Runner } from "@/gen/jidoka/v1/runners_pb";
import { harnessLabel } from "./agents";
import { automationHarnesses, runnerOnline } from "./automations";

export type DeclaredInput = { name: string; description: string; default: string | undefined; required: boolean };

export const supportedHarnesses = automationHarnesses;

const modelPlaceholders: Record<string, string> = {
  agy: "Harness default (e.g. gemini-4-neon-high)",
  claude: "Harness default (e.g. sonnet, opus, haiku)",
  codex: "Harness default (e.g. gpt-5-codex, gpt-5)",
  pi: "Harness default (e.g. claude-sonnet-4-5)",
};

// The levels each harness takes, weakest first, as internal/harness lists them.
const efforts: Record<string, string[]> = {
  agy: [],
  claude: ["low", "medium", "high", "xhigh", "max"],
  codex: ["low", "medium", "high", "xhigh", "max", "ultra"],
  pi: ["off", "minimal", "low", "medium", "high", "xhigh", "max"],
};

// With no harness chosen, it offers the levels every harness with an effort
// takes. The server checks them against the pipeline's agents.
export function effortLevels(harness = ""): string[] {
  return efforts[harness] ?? efforts.claude;
}

// Only Claude Code takes an advisor.
export function takesAdvisor(harness = ""): boolean {
  return harness === "" || harness === "claude";
}

export function harnessOptionLabel(name: string, onlineHarnesses = new Set<string>()): string {
  const label = harnessLabel(name);
  if (onlineHarnesses.size > 0 && !onlineHarnesses.has(name)) return `${label} (no online runner)`;
  return label;
}

export function modelPlaceholder(harness = ""): string {
  return modelPlaceholders[String(harness ?? "").trim()] || "Pipeline / harness default";
}

// randomHex uses getRandomValues, which works on plain http too. randomUUID
// needs a secure context, and a control plane on a LAN address is not one.
function randomHex(): string {
  const bytes = globalThis.crypto.getRandomValues(new Uint8Array(16));
  return Array.from(bytes, byte => byte.toString(16).padStart(2, "0")).join("");
}

// CreateJob takes a key so a retried request starts one job, not two.
export function newJobKey(random = randomHex): string {
  return `ui-${random()}`;
}

const trimmedFields = ["harness", "model", "effort", "advisor", "baseBranch"];

function normalizedKeyFields(body: Record<string, unknown>) {
  const normalized: Record<string, unknown> = {};
  for (const [name, value] of Object.entries(body)) {
    if (trimmedFields.includes(name)) {
      const trimmed = String(value ?? "").trim();
      if (trimmed) normalized[name] = trimmed;
      continue;
    }
    normalized[name] = value;
  }
  return normalized;
}

// keyFor keeps one key for one request. A retry of the same fields reuses the
// last key, so a lost response cannot start a second job. Edited fields get a
// new key, because CreateJob would answer an old key with the old job.
export function keyFor(last: { key: string; fields: string } | null | undefined, body: Record<string, unknown>, make = newJobKey): { key: string; fields: string } {
  const fields = JSON.stringify(normalizedKeyFields(body));
  if (last && last.fields === fields) return last;
  return { key: make(), fields };
}

export function pipelineInputs(pipeline: Pick<Pipeline, "inputs"> | undefined): DeclaredInput[] {
  return (pipeline?.inputs ?? []).map(({ name, description, defaultValue }) => ({ name, description, default: defaultValue, required: defaultValue === undefined }));
}

export function initialInputValues(pipeline: Pick<Pipeline, "inputs"> | undefined, saved: Record<string, string> | null = null): Record<string, string> {
  const values: Record<string, string> = {};
  for (const item of pipelineInputs(pipeline)) {
    values[item.name] = saved && Object.hasOwn(saved, item.name) ? saved[item.name] : item.default ?? "";
  }
  return values;
}

// The repository is its own field, so no input is called repo.
export function createJobRequest({ key, pipeline, repo, baseBranch = "", prompt, inputs, pipelineInputs: declared, harness = "", model = "", effort = "", advisor = "" }: {
  key: string;
  pipeline: string;
  repo: string;
  baseBranch?: string;
  prompt: string;
  inputs?: Record<string, unknown>;
  pipelineInputs?: DeclaredInput[];
  harness?: string;
  model?: string;
  effort?: string;
  advisor?: string;
}): MessageInitShape<typeof CreateJobRequestSchema> {
  const values: Record<string, string> = {};
  if (declared && declared.length > 0) {
    for (const item of declared) {
      const hasValue = inputs && Object.prototype.hasOwnProperty.call(inputs, item.name);
      values[item.name] = hasValue ? String(inputs[item.name] ?? "") : (item.default ?? "");
    }
  } else if (inputs) {
    for (const [name, value] of Object.entries(inputs)) {
      if (value !== undefined && value !== null) values[name] = String(value);
    }
  }
  delete values.repo;
  return {
    key,
    repository: repo,
    pipeline,
    baseBranch: baseBranch.trim(),
    inputs: values,
    harness: harness.trim(),
    model: model.trim(),
    effort: effort.trim(),
    advisor: advisor.trim(),
    work: { case: "prompt", value: prompt.trim() },
  };
}

export function canStart({ pipeline, repo, prompt, inputs = {}, pipelineInputs: declared = [] }: { pipeline: string; repo: string; prompt: string; inputs?: Record<string, unknown>; pipelineInputs?: DeclaredInput[] }): boolean {
  if (!pipeline || !repo) return false;
  return Object.keys(fieldErrors({ prompt, inputs, pipelineInputs: declared })).length === 0;
}

// Keys are the prompt and each required input as input:<name>. The order is the
// form's, so the first key is the first field to fix.
export function fieldErrors({ prompt = "", inputs = {}, pipelineInputs: declared = [] }: { prompt?: string; inputs?: Record<string, unknown>; pipelineInputs?: DeclaredInput[] }): Record<string, string> {
  const errors: Record<string, string> = {};
  for (const item of declared) {
    if (item.required && !String(inputs?.[item.name] ?? "").trim()) errors[`input:${item.name}`] = `Enter a value for ${item.name}`;
  }
  if (!prompt.trim()) errors.prompt = "Say what the agent should do";
  return errors;
}

export function initialPipeline(pipelines: Pick<Pipeline, "name">[], preferred: string | undefined): string {
  return pipelines.find(pipeline => pipeline.name === preferred)?.name ?? pipelines[0]?.name ?? "";
}

export type DraftFields = { repo: string; baseBranch: string; pipeline: string; inputs: Record<string, string>; harness: string; model: string; effort: string; advisor: string; prompt: string };

// draftFrom fills the form for Start one like this.
export function draftFrom({ job, history }: Pick<GetJobResponse, "job" | "history">): DraftFields {
  return {
    repo: job?.repository ?? "",
    baseBranch: job?.baseBranch ?? "",
    pipeline: job?.pipeline ?? "",
    inputs: { ...job?.inputs },
    harness: job?.harness ?? "",
    model: job?.model ?? "",
    effort: job?.effort ?? "",
    advisor: job?.advisor ?? "",
    prompt: history.find(entry => entry.kind === HistoryKind.REQUEST)?.body ?? "",
  };
}

// draftOn fills the form for Start a job with it, on a pipeline's page.
export function draftOn(pipeline: string): DraftFields {
  return { repo: "", baseBranch: "", pipeline, inputs: {}, harness: "", model: "", effort: "", advisor: "", prompt: "" };
}

// A field of the draft is kept where the choices still offer what it names, and is
// the form's default everywhere else.
export function formStart(options: { pipelines: Pick<Pipeline, "name" | "inputs">[]; defaultPipeline?: string; repositories: string[] }, draft?: DraftFields): DraftFields {
  const pipeline = options.pipelines.find(item => item.name === draft?.pipeline)?.name ?? initialPipeline(options.pipelines, options.defaultPipeline);
  return {
    repo: draft && options.repositories.includes(draft.repo) ? draft.repo : options.repositories[0] || "",
    baseBranch: draft?.baseBranch ?? "",
    pipeline,
    inputs: initialInputValues(options.pipelines.find(item => item.name === pipeline), draft?.inputs ?? null),
    harness: draft && supportedHarnesses.includes(draft.harness) ? draft.harness : "",
    model: draft?.model ?? "",
    effort: draft?.effort ?? "",
    advisor: draft?.advisor ?? "",
    prompt: draft?.prompt ?? "",
  };
}

export function hasOnlineRunner(runners: Runner[] = [], now = Date.now()): boolean {
  return runners.some(runner => runnerOnline(runner, now));
}

// The first line of the prompt becomes the job's title, as the server does it.
export function titleOf(prompt: string, limit = 80): string {
  const line = prompt.trim().split("\n")[0].trim();
  const characters = Array.from(line);
  return characters.length <= limit ? line : `${characters.slice(0, limit - 1).join("").trim()}…`;
}
