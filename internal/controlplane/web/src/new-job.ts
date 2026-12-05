import type { MessageInitShape } from "@bufbuild/protobuf";
import type { CreateJobRequestSchema } from "@/gen/jidoka/v1/jobs_pb";
import type { Runner } from "@/gen/jidoka/v1/runners_pb";
import { harnessLabel } from "./agents.js";
import { automationHarnesses, runnerOnline } from "./automations.js";

// A pipeline as /api/v1/pipelines lists it: the steps a job runs, the agents
// that run them, and the inputs it asks for.
export type PipelineSpec = {
  name: string;
  description?: string;
  steps: { name: string; agents: { name: string; harness: string; model?: string }[] }[];
  inputs?: Record<string, { description?: string; default?: string | null }>;
};

// PipelineInput is one input a pipeline asks for. One with a default is optional.
export type PipelineInput = { name: string; description: string; default: string | null | undefined; required: boolean };

export const supportedHarnesses = automationHarnesses;

const modelPlaceholders: Record<string, string> = {
  agy: "Harness default (e.g. gemini-4-neon-high)",
  claude: "Harness default (e.g. sonnet, opus, haiku)",
  codex: "Harness default (e.g. gpt-5-codex, gpt-5)",
  pi: "Harness default (e.g. claude-sonnet-4-5)",
};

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

const trimmedFields = ["harness", "model", "baseBranch"];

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

// pipelineInputs returns a pipeline's declared inputs in alphabetical order.
export function pipelineInputs(pipeline: Pick<PipelineSpec, "inputs"> | undefined): PipelineInput[] {
  const declared = pipeline?.inputs;
  if (!declared || typeof declared !== "object") return [];
  return Object.entries(declared)
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([name, spec]) => ({
      name,
      description: spec?.description || "",
      default: spec?.default,
      required: spec?.default === undefined || spec?.default === null,
    }));
}

// initialInputValues builds the initial input map for a pipeline, applying saved
// overrides when present and falling back to each declared default.
export function initialInputValues(pipeline: Pick<PipelineSpec, "inputs"> | undefined, saved: Record<string, unknown> | null = null): Record<string, string> {
  const values: Record<string, string> = {};
  for (const item of pipelineInputs(pipeline)) {
    if (saved && Object.prototype.hasOwnProperty.call(saved, item.name) && saved[item.name] !== undefined && saved[item.name] !== null) {
      values[item.name] = String(saved[item.name]);
    } else {
      values[item.name] = item.default ?? "";
    }
  }
  return values;
}

// createJobRequest is the CreateJob request for what the form holds. The
// repository is its own field, so no input is called repo.
export function createJobRequest({ key, pipeline, repo, baseBranch = "", prompt, inputs, pipelineInputs: declared, harness = "", model = "" }: {
  key: string;
  pipeline: string;
  repo: string;
  baseBranch?: string;
  prompt: string;
  inputs?: Record<string, unknown>;
  pipelineInputs?: PipelineInput[];
  harness?: string;
  model?: string;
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
    work: { case: "prompt", value: prompt.trim() },
  };
}

// The form can start a job once it has a pipeline, a repository, a prompt, and
// every required pipeline input.
export function canStart({ pipeline, repo, prompt, inputs = {}, pipelineInputs: declared = [] }: { pipeline: string; repo: string; prompt: string; inputs?: Record<string, unknown>; pipelineInputs?: PipelineInput[] }): boolean {
  if (!pipeline || !repo) return false;
  return Object.keys(fieldErrors({ prompt, inputs, pipelineInputs: declared })).length === 0;
}

// fieldErrors says, for each field the form cannot start a job without, what
// to put there. Keys are the prompt and each required input as input:<name>.
// The order is the form's, so the first key is the first field to fix.
export function fieldErrors({ prompt = "", inputs = {}, pipelineInputs: declared = [] }: { prompt?: string; inputs?: Record<string, unknown>; pipelineInputs?: PipelineInput[] }): Record<string, string> {
  const errors: Record<string, string> = {};
  for (const item of declared) {
    if (item.required && !String(inputs?.[item.name] ?? "").trim()) errors[`input:${item.name}`] = `Enter a value for ${item.name}`;
  }
  if (!prompt.trim()) errors.prompt = "Say what the agent should do";
  return errors;
}

// The pipeline to show first: the configured default, or else the first.
export function initialPipeline(pipelines: Pick<PipelineSpec, "name">[], preferred: string | undefined): string {
  return pipelines.find(pipeline => pipeline.name === preferred)?.name ?? pipelines[0]?.name ?? "";
}

// hasOnlineRunner reports whether at least one runner has contacted the
// control plane within the 90-second online window.
export function hasOnlineRunner(runners: Runner[] = [], now = Date.now()): boolean {
  return runners.some(runner => runnerOnline(runner, now));
}

// The first line of the prompt becomes the job's title, as the server does it.
export function titleOf(prompt: string, limit = 80): string {
  const line = prompt.trim().split("\n")[0].trim();
  const characters = Array.from(line);
  return characters.length <= limit ? line : `${characters.slice(0, limit - 1).join("").trim()}…`;
}
