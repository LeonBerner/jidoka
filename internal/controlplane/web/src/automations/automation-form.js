import { initialInputValues, pipelineInputs } from "../new-job.js";

// The form both dialogs edit, one shape for the editor and for a single run:
//   { name, repo, base_branch, pipeline, harness, model, schedule, timezone, vars, prompt }
// A run has no name to give and no schedule to set, and its dialog leaves
// those fields alone. Everything here is pure, so the dialogs only render it.

// savedPipeline is the pipeline an automation names. Older payloads called it
// the preset or the agent.
export function savedPipeline(automation) {
  return automation?.pipeline || automation?.preset || automation?.agent || "";
}

// formFromAutomation is the form for an automation, or an empty one for a new
// automation (null).
export function formFromAutomation(automation) {
  return {
    name: automation?.name || "",
    repo: automation?.repo || "",
    base_branch: automation?.base_branch || "",
    pipeline: savedPipeline(automation),
    harness: automation?.harness || "",
    model: automation?.model || "",
    schedule: automation?.schedule || "",
    timezone: automation?.timezone || "UTC",
    vars: automation?.vars ? { ...automation.vars } : {},
    prompt: automation?.prompt || "",
  };
}

// withCurrent is a list of choices that always holds the value in use, so a
// repository or pipeline that has since gone away still shows as the one chosen.
export function withCurrent(list, value) {
  return value && !list.includes(value) ? [value, ...list] : list;
}

export function findPipeline(pipelines, name) {
  return pipelines.find(item => item.name === name);
}

// varsFor is the values of the inputs a pipeline declares. Those the saved
// automation set stay, but only while the pipeline is the one it was saved with.
function varsFor(pipelines, name, saved) {
  return initialInputValues(findPipeline(pipelines, name), saved && name === savedPipeline(saved) ? saved.vars : null);
}

// changePipeline switches the pipeline and starts its inputs over, since the
// last pipeline's inputs mean nothing to the next.
export function changePipeline(form, name, pipelines, saved) {
  return { ...form, pipeline: name, vars: varsFor(pipelines, name, saved) };
}

// changeHarness switches the harness and drops the model, which names one of
// the last harness's models.
export function changeHarness(form, harness) {
  return harness === form.harness ? form : { ...form, harness, model: "" };
}

// withOptions fills what the form left empty from what the server offers: the
// first repository, the default pipeline, and the inputs that pipeline asks for.
export function withOptions(form, { repositories, pipelines, defaultPipeline }, saved) {
  const pipeline = form.pipeline || defaultPipeline || pipelines[0]?.name || "";
  return {
    ...form,
    repo: form.repo || repositories[0] || "",
    pipeline,
    vars: pipeline ? varsFor(pipelines, pipeline, saved) : form.vars,
  };
}

// resetToSaved puts a run's form back to the automation as saved.
export function resetToSaved(automation, pipelines) {
  const form = formFromAutomation(automation);
  return { ...form, vars: varsFor(pipelines, form.pipeline, automation) };
}

// declaredInputs are the inputs the chosen pipeline asks for, once known.
export function declaredInputs(form, pipelines) {
  return pipelineInputs(findPipeline(pipelines, form.pipeline));
}

