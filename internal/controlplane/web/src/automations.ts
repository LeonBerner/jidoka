// What the Automations page knows about an automation. Pure, so the dialogs only
// render it.
import type { MessageInitShape } from "@bufbuild/protobuf";
import type { Timestamp } from "@bufbuild/protobuf/wkt";
import type { AutomationSpec, AutomationSpecSchema, RunAutomationRequestSchema } from "@/gen/jidoka/v1/automations_pb";
import type { Runner } from "@/gen/jidoka/v1/runners_pb";
import { timestampMillis } from "@/lib/timestamp";
import { readOptionalBudget, type BudgetFields } from "./budget";
import type { DeclaredInput } from "./new-job";

export const automationHarnesses = ["agy", "claude", "codex", "pi"];

export const automationExample = `---
schedule: "0 9 * * 1-5"   # optional; omit for manual-only
timezone: UTC
repo: owner/name
pipeline: default
base_branch: develop      # optional; defaults to repository default branch
harness: codex            # optional; agy, claude, codex or pi
model: gpt-5-codex        # optional
effort: high              # optional; how hard the model thinks
---
Review open pull requests and report any that are ready to merge.`;

// A run has no name to give and no schedule to set, and its dialog leaves those
// alone.
export type AutomationForm = {
  name: string;
  repository: string;
  baseBranch: string;
  pipeline: string;
  harness: string;
  model: string;
  effort: string;
  advisor: string;
  schedule: string;
  timezone: string;
  inputs: Record<string, string>;
  prompt: string;
  // budget caps each job the automation starts, and dailyBudget all its runs
  // in a UTC day. Empty fields cap nothing.
  budget: BudgetFields;
  dailyBudget: BudgetFields;
};

// inputs is unset until the pipeline is known to declare some, so a run sends none
// of its own before.
export type RunForm = Pick<AutomationForm, "prompt" | "repository" | "baseBranch" | "pipeline" | "harness" | "model" | "effort" | "advisor"> & { inputs?: Record<string, string> };

export function formatNextDue(value: Timestamp | undefined, now = Date.now()): string {
  const time = timestampMillis(value);
  if (!Number.isFinite(time)) return "Unknown";
  const diffSeconds = Math.floor((time - now) / 1000);
  if (diffSeconds <= 0) return "Due now";
  if (diffSeconds < 60) return "in <1m";
  const minutes = Math.floor(diffSeconds / 60);
  if (minutes < 60) return `in ${minutes}m`;
  const hours = Math.floor(minutes / 60);
  const remMinutes = minutes % 60;
  if (hours < 24) return remMinutes ? `in ${hours}h ${remMinutes}m` : `in ${hours}h`;
  const days = Math.floor(hours / 24);
  const remHours = hours % 24;
  if (days < 7 && remHours) return `in ${days}d ${remHours}h`;
  return `in ${days}d`;
}

export function formatDueAt(value: Timestamp | undefined, timeZone?: string): string {
  const time = timestampMillis(value);
  if (!Number.isFinite(time)) return "";
  const date = new Date(time);
  const options: Intl.DateTimeFormatOptions = { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", hour12: false, timeZoneName: "short" };
  try {
    return new Intl.DateTimeFormat("en-US", timeZone ? { ...options, timeZone } : options).format(date);
  } catch {
    return date.toISOString().replace("T", " ").slice(0, 16) + " UTC";
  }
}

export function isPromptEdited(current: string | undefined, saved: string | undefined): boolean {
  return (current ?? "").trim() !== (saved ?? "").trim();
}

// Until the pipeline's declared inputs are known, normalizeInputs keeps what the
// form has.
function normalizeInputs(inputs: Record<string, string> | undefined, declared?: DeclaredInput[]): Record<string, string> {
  if (declared) return Object.fromEntries(declared.map(item => [item.name, inputs && Object.hasOwn(inputs, item.name) ? inputs[item.name] : item.default ?? ""]));
  return { ...inputs };
}

function inputsEqual(a: Record<string, string>, b: Record<string, string>): boolean {
  const names = Object.keys(a);
  return names.length === Object.keys(b).length && names.every(name => Object.hasOwn(b, name) && a[name] === b[name]);
}

const same = (a: string | undefined, b: string | undefined) => (a ?? "").trim() === (b ?? "").trim();

export function isRunEdited(current: RunForm, saved: AutomationSpec | undefined, declared: DeclaredInput[] = []): boolean {
  const changed = !same(current.prompt, saved?.prompt) || !same(current.repository, saved?.repository) || !same(current.baseBranch, saved?.baseBranch)
    || !same(current.pipeline, saved?.pipeline) || !same(current.harness, saved?.harness) || !same(current.model, saved?.model)
    || !same(current.effort, saved?.effort) || !same(current.advisor, saved?.advisor);
  if (changed) return true;
  if (declared.length > 0) return !inputsEqual(normalizeInputs(current.inputs, declared), normalizeInputs(saved?.inputs, declared));
  return current.inputs !== undefined && !inputsEqual(normalizeInputs(current.inputs), normalizeInputs(saved?.inputs));
}

export function canRunAutomation(prompt: string, inputs: Record<string, string> = {}, declared: DeclaredInput[] = []): boolean {
  if (prompt.trim().length === 0) return false;
  return declared.every(item => !item.required || inputs[item.name]?.trim());
}

export function canSaveAutomation(form: Pick<AutomationForm, "name" | "repository" | "pipeline" | "prompt" | "inputs" | "budget" | "dailyBudget">, { requireName = true, pipelineInputs: declared = [] }: { requireName?: boolean; pipelineInputs?: DeclaredInput[] } = {}): boolean {
  if (requireName && !form.name.trim()) return false;
  if (!form.repository.trim() || !form.pipeline.trim() || !form.prompt.trim()) return false;
  if (readOptionalBudget(form.budget).problem || readOptionalBudget(form.dailyBudget).problem) return false;
  return declared.every(item => !item.required || form.inputs[item.name]?.trim());
}

// The timezone is empty without a schedule, and UTC when a schedule names none.
// runsOn is not edited in the form, but saving must not drop it. declared is set
// once the pipeline is known.
export function automationSpec(form: AutomationForm, { pipelineInputs: declared, runsOn = [] }: { pipelineInputs?: DeclaredInput[]; runsOn?: string[] } = {}): MessageInitShape<typeof AutomationSpecSchema> {
  const schedule = form.schedule.trim();
  return {
    repository: form.repository.trim(),
    baseBranch: form.baseBranch.trim(),
    pipeline: form.pipeline.trim(),
    prompt: form.prompt.trim(),
    schedule,
    timezone: schedule ? form.timezone.trim() || "UTC" : "",
    harness: form.harness.trim(),
    model: form.model.trim(),
    effort: form.effort.trim(),
    advisor: form.advisor.trim(),
    runsOn,
    inputs: normalizeInputs(form.inputs, declared),
    budget: readOptionalBudget(form.budget).budget,
    dailyBudget: readOptionalBudget(form.dailyBudget).budget,
  };
}

// runAutomationRequest overrides only what the form changed, so a run left as saved
// is the saved automation as it is.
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
  const harness = current.harness.trim();
  if (harness !== (saved?.harness ?? "").trim()) request.harness = harness;
  const model = current.model.trim();
  if (model !== (saved?.model ?? "").trim()) request.model = model;
  const effort = current.effort.trim();
  if (effort !== (saved?.effort ?? "").trim()) request.effort = effort;
  const advisor = current.advisor.trim();
  if (advisor !== (saved?.advisor ?? "").trim()) request.advisor = advisor;
  if (declared.length > 0) {
    const next = normalizeInputs(current.inputs, declared);
    if (request.pipeline !== undefined || !inputsEqual(next, normalizeInputs(saved?.inputs, declared))) request.inputs = { values: next };
  } else if (current.inputs !== undefined) {
    const next = normalizeInputs(current.inputs);
    if (!inputsEqual(next, normalizeInputs(saved?.inputs))) request.inputs = { values: next };
  }
  return request;
}

const runnerOnlineWindowMillis = 90_000;

export function runnerOnline(runner: Pick<Runner, "lastContact"> | undefined, now = Date.now()): boolean {
  const seen = timestampMillis(runner?.lastContact);
  return Number.isFinite(seen) && now - seen < runnerOnlineWindowMillis;
}

export function onlineHarnessSet(runners: Pick<Runner, "lastContact" | "harnesses">[] = [], now = Date.now()): Set<string> {
  const set = new Set<string>();
  for (const runner of runners) {
    if (!runnerOnline(runner, now)) continue;
    for (const name of runner.harnesses) {
      if (name !== "steps") set.add(name);
    }
  }
  return set;
}
