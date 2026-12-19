import type { Automation } from "@/gen/jidoka/v1/automations_pb";
import type { Pipeline } from "@/gen/jidoka/v1/pipelines_pb";
import type { AutomationForm } from "../automations";
import { budgetFields } from "../budget";
import { initialInputValues, pipelineInputs } from "../new-job";

// One form serves the editor and a single run. A run has no name to give and no
// schedule to set, and its dialog leaves those fields alone. Everything here is
// pure, so the dialogs only render it.

export type EditorOptions = { repositories: string[]; pipelines: Pipeline[]; defaultPipeline: string };

// A new automation is null, and gets an empty form.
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

// The value in use is always on offer, so a repository or pipeline that has
// since gone away still shows as the one chosen.
export function withCurrent(list: string[], value: string): string[] {
  return value && !list.includes(value) ? [value, ...list] : list;
}

export function findPipeline(pipelines: Pipeline[], name: string): Pipeline | undefined {
  return pipelines.find(item => item.name === name);
}

// The inputs the saved automation set stay, but only while the pipeline is the
// one it was saved with.
function inputsFor(pipelines: Pipeline[], name: string, saved: Automation | null | undefined): Record<string, string> {
  return initialInputValues(findPipeline(pipelines, name), saved && name === saved.spec?.pipeline ? saved.spec.inputs : null);
}

// The inputs start over, since the last pipeline's inputs mean nothing to the
// next.
export function changePipeline(form: AutomationForm, name: string, pipelines: Pipeline[], saved: Automation | null | undefined): AutomationForm {
  return { ...form, pipeline: name, inputs: inputsFor(pipelines, name, saved) };
}

// The model, effort and advisor are dropped, since they are the last harness's.
export function changeHarness(form: AutomationForm, harness: string): AutomationForm {
  return harness === form.harness ? form : { ...form, harness, model: "", effort: "", advisor: "" };
}

// withOptions fills only what the form left empty: the first repository, the
// default pipeline, and the inputs that pipeline asks for.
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

// declaredInputs are empty until the pipelines are known.
export function declaredInputs(form: AutomationForm, pipelines: Pipeline[]) {
  return pipelineInputs(findPipeline(pipelines, form.pipeline));
}
