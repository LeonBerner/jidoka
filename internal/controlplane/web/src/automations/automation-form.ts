import type { Automation } from "@/gen/jidoka/v1/automations_pb";
import type { Pipeline } from "@/gen/jidoka/v1/pipelines_pb";
import type { AutomationForm } from "../automations";
import { initialInputValues, pipelineInputs } from "../new-job";

// The form both dialogs edit, one shape for the editor and for a single run. A
// run has no name to give and no schedule to set, and its dialog leaves those
// fields alone. Everything here is pure, so the dialogs only render it.

// EditorOptions is what the dialogs choose from: the connected repositories,
// the pipelines, and which pipeline is the default.
export type EditorOptions = { repositories: string[]; pipelines: Pipeline[]; defaultPipeline: string };

// formFromAutomation is the form for an automation, or an empty one for a new
// automation (null).
export function formFromAutomation(automation: Automation | null | undefined): AutomationForm {
  const spec = automation?.spec;
  return {
    name: automation?.name ?? "",
    repository: spec?.repository ?? "",
    baseBranch: spec?.baseBranch ?? "",
    pipeline: spec?.pipeline ?? "",
    harness: spec?.harness ?? "",
    model: spec?.model ?? "",
    schedule: spec?.schedule ?? "",
    timezone: spec?.timezone || "UTC",
    inputs: { ...spec?.inputs },
    prompt: spec?.prompt ?? "",
  };
}

// withCurrent is a list of choices that always holds the value in use, so a
// repository or pipeline that has since gone away still shows as the one chosen.
export function withCurrent(list: string[], value: string): string[] {
  return value && !list.includes(value) ? [value, ...list] : list;
}

export function findPipeline(pipelines: Pipeline[], name: string): Pipeline | undefined {
  return pipelines.find(item => item.name === name);
}

// inputsFor is the values of the inputs a pipeline declares. Those the saved
// automation set stay, but only while the pipeline is the one it was saved with.
function inputsFor(pipelines: Pipeline[], name: string, saved: Automation | null | undefined): Record<string, string> {
  return initialInputValues(findPipeline(pipelines, name), saved && name === saved.spec?.pipeline ? saved.spec.inputs : null);
}

// changePipeline switches the pipeline and starts its inputs over, since the
// last pipeline's inputs mean nothing to the next.
export function changePipeline(form: AutomationForm, name: string, pipelines: Pipeline[], saved: Automation | null | undefined): AutomationForm {
  return { ...form, pipeline: name, inputs: inputsFor(pipelines, name, saved) };
}

// changeHarness switches the harness and drops the model, which names one of
// the last harness's models.
export function changeHarness(form: AutomationForm, harness: string): AutomationForm {
  return harness === form.harness ? form : { ...form, harness, model: "" };
}

// withOptions fills what the form left empty from what the server offers: the
// first repository, the default pipeline, and the inputs that pipeline asks for.
export function withOptions(form: AutomationForm, { repositories, pipelines, defaultPipeline }: EditorOptions, saved: Automation | null | undefined): AutomationForm {
  const pipeline = form.pipeline || defaultPipeline || pipelines[0]?.name || "";
  return {
    ...form,
    repository: form.repository || repositories[0] || "",
    pipeline,
    inputs: pipeline ? inputsFor(pipelines, pipeline, saved) : form.inputs,
  };
}

// resetToSaved puts a run's form back to the automation as saved.
export function resetToSaved(automation: Automation | null | undefined, pipelines: Pipeline[]): AutomationForm {
  const form = formFromAutomation(automation);
  return { ...form, inputs: inputsFor(pipelines, form.pipeline, automation) };
}

// declaredInputs are the inputs the chosen pipeline asks for, once known.
export function declaredInputs(form: AutomationForm, pipelines: Pipeline[]) {
  return pipelineInputs(findPipeline(pipelines, form.pipeline));
}
