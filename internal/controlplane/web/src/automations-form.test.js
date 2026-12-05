import assert from "node:assert/strict";
import test from "node:test";
import { testVite } from "./test-vite.js";

// automation-form.js imports TypeScript, so it loads through Vite.
const { changeHarness, changePipeline, declaredInputs, formFromAutomation, resetToSaved, savedPipeline, withCurrent, withOptions } = await (await testVite()).ssrLoadModule("/src/automations/automation-form.js");

const pipelines = [
  { name: "default" },
  { name: "deploy", inputs: { environment: { description: "Target" }, region: { default: "us-east-1" } } },
];
const saved = { name: "ship", repo: "acme/web", base_branch: "develop", preset: "deploy", harness: "codex", model: "gpt-5-codex", schedule: "0 9 * * 1-5", timezone: "Europe/Oslo", vars: { environment: "staging" }, prompt: "Ship it." };

test("a form holds one shape whether it starts empty or from an automation", () => {
  assert.deepEqual(formFromAutomation(null), { name: "", repo: "", base_branch: "", pipeline: "", harness: "", model: "", schedule: "", timezone: "UTC", vars: {}, prompt: "" });
  const form = formFromAutomation(saved);
  assert.deepEqual(form, { name: "ship", repo: "acme/web", base_branch: "develop", pipeline: "deploy", harness: "codex", model: "gpt-5-codex", schedule: "0 9 * * 1-5", timezone: "Europe/Oslo", vars: { environment: "staging" }, prompt: "Ship it." });
  assert.notEqual(form.vars, saved.vars, "editing the form leaves the saved automation alone");
  assert.equal(savedPipeline({ agent: "old" }), "old", "older payloads named the pipeline the agent");
});

test("a list of choices keeps the value in use, even one the server no longer offers", () => {
  assert.deepEqual(withCurrent(["a", "b"], "b"), ["a", "b"]);
  assert.deepEqual(withCurrent(["a", "b"], "gone"), ["gone", "a", "b"]);
  assert.deepEqual(withCurrent(["a", "b"], ""), ["a", "b"]);
});

test("changing the pipeline starts its inputs over, and going back to the saved one gets the saved values", () => {
  const form = formFromAutomation(saved);
  const toDefault = changePipeline(form, "default", pipelines, saved);
  assert.equal(toDefault.pipeline, "default");
  assert.deepEqual(toDefault.vars, {}, "the next pipeline declares none of the last one's inputs");
  assert.equal(toDefault.prompt, "Ship it.", "nothing else changes");
  const back = changePipeline(toDefault, "deploy", pipelines, saved);
  assert.deepEqual(back.vars, { environment: "staging", region: "us-east-1" });
  const fresh = changePipeline(formFromAutomation(null), "deploy", pipelines, null);
  assert.deepEqual(fresh.vars, { environment: "", region: "us-east-1" }, "a new automation starts from the declared defaults");
});

test("changing the harness drops the model, and choosing the same one keeps it", () => {
  const form = formFromAutomation(saved);
  assert.equal(changeHarness(form, "claude").model, "");
  assert.equal(changeHarness(form, "claude").harness, "claude");
  assert.equal(changeHarness(form, "codex"), form);
});

test("the options fill what the form left empty and nothing it has", () => {
  const options = { repositories: ["acme/api", "acme/web"], pipelines, defaultPipeline: "deploy" };
  const empty = withOptions(formFromAutomation(null), options, null);
  assert.deepEqual([empty.repo, empty.pipeline, empty.vars], ["acme/api", "deploy", { environment: "", region: "us-east-1" }]);
  const kept = withOptions(formFromAutomation(saved), options, saved);
  assert.deepEqual([kept.repo, kept.pipeline, kept.vars], ["acme/web", "deploy", { environment: "staging", region: "us-east-1" }]);
  assert.equal(withOptions(formFromAutomation(null), { repositories: [], pipelines: [], defaultPipeline: "" }, null).pipeline, "");
});

test("a run resets to the automation as saved, and knows which inputs its pipeline asks for", () => {
  assert.deepEqual(resetToSaved(saved, pipelines).vars, { environment: "staging", region: "us-east-1" });
  assert.equal(resetToSaved(saved, pipelines).prompt, "Ship it.");
  assert.deepEqual(declaredInputs(formFromAutomation(saved), pipelines).map(item => [item.name, item.required]), [["environment", true], ["region", false]]);
  assert.deepEqual(declaredInputs(formFromAutomation(saved), []), []);
});
