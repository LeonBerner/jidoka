import type { MessageInitShape } from "@bufbuild/protobuf";
import type { Timestamp } from "@bufbuild/protobuf/wkt";
import type { AutomationSpecSchema } from "@/gen/jidoka/v1/automations_pb";
import { timestampMillis } from "./timestamp";
import { readOptionalBudget, type BudgetFields } from "./budget";
import type { DeclaredInput } from "./new-job";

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
  // dailyBudget caps all its runs in a UTC day.
  budget: BudgetFields;
  dailyBudget: BudgetFields;
};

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

export function normalizeInputs(inputs: Record<string, string> | undefined, declared?: DeclaredInput[]): Record<string, string> {
  if (declared) return Object.fromEntries(declared.map(item => [item.name, inputs && Object.hasOwn(inputs, item.name) ? inputs[item.name] : item.default ?? ""]));
  return { ...inputs };
}

// runsOn is not edited in the form, but saving must not drop it.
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
