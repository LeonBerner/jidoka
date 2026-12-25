import type { Automation } from "@/gen/jidoka/v1/automations_pb";
import type { Pipeline } from "@/gen/jidoka/v1/pipelines_pb";
import type { AutomationForm } from "@/shared/automations";
import { budgetFields, readOptionalBudget } from "@/shared/budget";
import { initialInputValues, pipelineInputs, type DeclaredInput } from "@/shared/new-job";

export type EditorOptions = { repositories: string[]; pipelines: Pipeline[]; defaultPipeline: string };

export function formFromAutomation(automation: Automation | null | undefined): AutomationForm {
  const spec = automation?.spec;
  return {
    name: automation?.name ?? "",
    repository: spec?.repository ?? "",
    baseBranch: spec?.baseBranch ?? "",
    pipeline: spec?.pipeline ?? "",
    harness: spec?.harness ?? "",
    model: spec?.model ?? "",
    effort: spec?.effort ?? "",
    advisor: spec?.advisor ?? "",
    schedule: spec?.schedule ?? "",
    timezone: spec?.timezone || "UTC",
    inputs: { ...spec?.inputs },
    prompt: spec?.prompt ?? "",
    budget: budgetFields(spec?.budget),
    dailyBudget: budgetFields(spec?.dailyBudget),
  };
}

export function withCurrent(list: string[], value: string): string[] {
  return value && !list.includes(value) ? [value, ...list] : list;
}

export function findPipeline(pipelines: Pipeline[], name: string): Pipeline | undefined {
  return pipelines.find(item => item.name === name);
}

function inputsFor(pipelines: Pipeline[], name: string, saved: Automation | null | undefined): Record<string, string> {
  return initialInputValues(findPipeline(pipelines, name), saved && name === saved.spec?.pipeline ? saved.spec.inputs : null);
}

export function changePipeline(form: AutomationForm, name: string, pipelines: Pipeline[], saved: Automation | null | undefined): AutomationForm {
  return { ...form, pipeline: name, inputs: inputsFor(pipelines, name, saved) };
}

export function changeHarness(form: AutomationForm, harness: string): AutomationForm {
  return harness === form.harness ? form : { ...form, harness, model: "", effort: "", advisor: "" };
}

export function withOptions(form: AutomationForm, { repositories, pipelines, defaultPipeline }: EditorOptions, saved: Automation | null | undefined): AutomationForm {
  const pipeline = form.pipeline || defaultPipeline || pipelines[0]?.name || "";
  return {
    ...form,
    repository: form.repository || repositories[0] || "",
    pipeline,
    inputs: pipeline ? inputsFor(pipelines, pipeline, saved) : form.inputs,
  };
}

export function resetToSaved(automation: Automation | null | undefined, pipelines: Pipeline[]): AutomationForm {
  const form = formFromAutomation(automation);
  return { ...form, inputs: inputsFor(pipelines, form.pipeline, automation) };
}

export function declaredInputs(form: AutomationForm, pipelines: Pipeline[]) {
  return pipelineInputs(findPipeline(pipelines, form.pipeline));
}

export function canSaveAutomation(form: Pick<AutomationForm, "name" | "repository" | "pipeline" | "prompt" | "inputs" | "budget" | "dailyBudget">, { requireName = true, pipelineInputs: declared = [] }: { requireName?: boolean; pipelineInputs?: DeclaredInput[] } = {}): boolean {
  if (requireName && !form.name.trim()) return false;
  if (!form.repository.trim() || !form.pipeline.trim() || !form.prompt.trim()) return false;
  if (readOptionalBudget(form.budget).problem || readOptionalBudget(form.dailyBudget).problem) return false;
  return declared.every(item => !item.required || form.inputs[item.name]?.trim());
}
