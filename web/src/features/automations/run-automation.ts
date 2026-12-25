import type { MessageInitShape } from "@bufbuild/protobuf";
import type { AutomationSpec, RunAutomationRequestSchema } from "@/gen/jidoka/v1/automations_pb";
import { changedOptions, optionNames, readOptions, type AgentOptions } from "@/shared/agent-options";
import type { DeclaredInput } from "@/shared/new-job";
import { normalizeInputs, type AutomationForm } from "@/shared/automations";

export type RunForm = Pick<AutomationForm, "prompt" | "repository" | "baseBranch" | "pipeline" | "options"> & { inputs?: Record<string, string> };

export function isPromptEdited(current: string | undefined, saved: string | undefined): boolean {
  return (current ?? "").trim() !== (saved ?? "").trim();
}

function inputsEqual(a: Record<string, string>, b: Record<string, string>): boolean {
  const names = Object.keys(a);
  return names.length === Object.keys(b).length && names.every(name => Object.hasOwn(b, name) && a[name] === b[name]);
}

const same = (a: string | undefined, b: string | undefined) => (a ?? "").trim() === (b ?? "").trim();

export function isRunEdited(current: RunForm, saved: AutomationSpec | undefined, declared: DeclaredInput[] = []): boolean {
  const changed = !same(current.prompt, saved?.prompt) || !same(current.repository, saved?.repository) || !same(current.baseBranch, saved?.baseBranch)
    || !same(current.pipeline, saved?.pipeline) || changedOptions(readOptions(saved?.options), readOptions(current.options)).length > 0;
  if (changed) return true;
  if (declared.length > 0) return !inputsEqual(normalizeInputs(current.inputs, declared), normalizeInputs(saved?.inputs, declared));
  return current.inputs !== undefined && !inputsEqual(normalizeInputs(current.inputs), normalizeInputs(saved?.inputs));
}

export function canRunAutomation(prompt: string, inputs: Record<string, string> = {}, declared: DeclaredInput[] = []): boolean {
  if (prompt.trim().length === 0) return false;
  return declared.every(item => !item.required || inputs[item.name]?.trim());
}

// Another harness clears the saved options, so the run sends each one that the form shows.
function sentOptions(saved: AgentOptions, current: AgentOptions): Partial<AgentOptions> {
  const changed = changedOptions(saved, current);
  const sent = optionNames.filter(name => changed.includes(name) || (changed.includes("harness") && current[name] !== ""));
  return Object.fromEntries(sent.map(name => [name, current[name]]));
}

export function runAutomationRequest(name: string, current: RunForm, saved: AutomationSpec | undefined, declared: DeclaredInput[] = []): MessageInitShape<typeof RunAutomationRequestSchema> {
  const request: MessageInitShape<typeof RunAutomationRequestSchema> = { name };
  const prompt = current.prompt.trim();
  if (prompt !== (saved?.prompt ?? "").trim()) request.prompt = prompt;
  const repository = current.repository.trim();
  if (repository && repository !== (saved?.repository ?? "").trim()) request.repository = repository;
  const baseBranch = current.baseBranch.trim();
  if (baseBranch !== (saved?.baseBranch ?? "").trim()) request.baseBranch = baseBranch;
  const pipeline = current.pipeline.trim();
  if (pipeline && pipeline !== (saved?.pipeline ?? "").trim()) request.pipeline = pipeline;
  const options = sentOptions(readOptions(saved?.options), readOptions(current.options));
  if (Object.keys(options).length > 0) request.options = options;
  if (declared.length > 0) {
    const next = normalizeInputs(current.inputs, declared);
    if (request.pipeline !== undefined || !inputsEqual(next, normalizeInputs(saved?.inputs, declared))) request.inputs = { values: next };
  } else if (current.inputs !== undefined) {
    const next = normalizeInputs(current.inputs);
    if (!inputsEqual(next, normalizeInputs(saved?.inputs))) request.inputs = { values: next };
  }
  return request;
}
