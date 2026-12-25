import type { MessageInitShape } from "@bufbuild/protobuf";
import { HistoryKind, type CreateJobRequestSchema, type GetJobResponse } from "@/gen/jidoka/v1/jobs_pb";
import type { Pipeline } from "@/gen/jidoka/v1/pipelines_pb";
import type { Harnesses } from "./harnesses";

export type DeclaredInput = { name: string; description: string; default: string | undefined; required: boolean };

// randomHex uses getRandomValues, which works on plain http too. randomUUID
// needs a secure context, and a control plane on a LAN address is not one.
function randomHex(): string {
  const bytes = globalThis.crypto.getRandomValues(new Uint8Array(16));
  return Array.from(bytes, byte => byte.toString(16).padStart(2, "0")).join("");
}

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

// A retry of the same fields reuses the last key, so a lost response cannot
// start a second job. CreateJob answers an old key with the old job.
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

export function draftOn(pipeline: string): DraftFields {
  return { repo: "", baseBranch: "", pipeline, inputs: {}, harness: "", model: "", effort: "", advisor: "", prompt: "" };
}

export function formStart(options: { pipelines: Pick<Pipeline, "name" | "inputs">[]; defaultPipeline?: string; repositories: string[] }, harnesses: Harnesses, draft?: DraftFields): DraftFields {
  const offered = (name: string) => harnesses.length === 0 || harnesses.some(harness => harness.name === name);
  const pipeline = options.pipelines.find(item => item.name === draft?.pipeline)?.name ?? initialPipeline(options.pipelines, options.defaultPipeline);
  return {
    repo: draft && options.repositories.includes(draft.repo) ? draft.repo : options.repositories[0] || "",
    baseBranch: draft?.baseBranch ?? "",
    pipeline,
    inputs: initialInputValues(options.pipelines.find(item => item.name === pipeline), draft?.inputs ?? null),
    harness: draft && offered(draft.harness) ? draft.harness : "",
    model: draft?.model ?? "",
    effort: draft?.effort ?? "",
    advisor: draft?.advisor ?? "",
    prompt: draft?.prompt ?? "",
  };
}

// The first line of the prompt becomes the job's title, as the server does it.
export function titleOf(prompt: string, limit = 80): string {
  const line = prompt.trim().split("\n")[0].trim();
  const characters = Array.from(line);
  return characters.length <= limit ? line : `${characters.slice(0, limit - 1).join("").trim()}…`;
}
