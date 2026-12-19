import { expect, test } from "vitest";
import { automation, pipelineSpec } from "./test-fixtures";

import { changeHarness, changePipeline, declaredInputs, formFromAutomation, resetToSaved, withCurrent, withOptions } from "@/automations/automation-form";

const pipelines = [
  pipelineSpec({ name: "default", inputs: [] }),
  pipelineSpec({ name: "deploy", inputs: [{ name: "environment", description: "Target" }, { name: "region", defaultValue: "us-east-1" }] }),
];
const saved = automation({ name: "ship", spec: { repository: "acme/web", baseBranch: "develop", pipeline: "deploy", harness: "codex", model: "gpt-5-codex", schedule: "0 9 * * 1-5", timezone: "Europe/Oslo", inputs: { environment: "staging" }, prompt: "Ship it.", dailyBudget: { usd: 5 } } });

test("a form holds one shape whether it starts empty or from an automation", () => {
  expect(formFromAutomation(null)).toStrictEqual({ name: "", repository: "", baseBranch: "", pipeline: "", harness: "", model: "", effort: "", advisor: "", schedule: "", timezone: "UTC", inputs: {}, prompt: "", budget: { tokens: "", usd: "" }, dailyBudget: { tokens: "", usd: "" } });
  const form = formFromAutomation(saved);
  expect(form).toStrictEqual({ name: "ship", repository: "acme/web", baseBranch: "develop", pipeline: "deploy", harness: "codex", model: "gpt-5-codex", effort: "", advisor: "", schedule: "0 9 * * 1-5", timezone: "Europe/Oslo", inputs: { environment: "staging" }, prompt: "Ship it.", budget: { tokens: "", usd: "" }, dailyBudget: { tokens: "", usd: "5" } });
  expect(form.inputs, "editing the form leaves the saved automation alone").not.toBe(saved.spec?.inputs);
});

test("a list of choices keeps the value in use, even one the server no longer offers", () => {
  expect(withCurrent(["a", "b"], "b")).toStrictEqual(["a", "b"]);
  expect(withCurrent(["a", "b"], "gone")).toStrictEqual(["gone", "a", "b"]);
  expect(withCurrent(["a", "b"], "")).toStrictEqual(["a", "b"]);
});

test("changing the pipeline starts its inputs over, and going back to the saved one gets the saved values", () => {
  const form = formFromAutomation(saved);
  const toDefault = changePipeline(form, "default", pipelines, saved);
  expect(toDefault.pipeline).toBe("default");
  expect(toDefault.inputs, "the next pipeline declares none of the last one's inputs").toStrictEqual({});
  expect(toDefault.prompt, "nothing else changes").toBe("Ship it.");
  const back = changePipeline(toDefault, "deploy", pipelines, saved);
  expect(back.inputs).toStrictEqual({ environment: "staging", region: "us-east-1" });
  const fresh = changePipeline(formFromAutomation(null), "deploy", pipelines, null);
  expect(fresh.inputs, "a new automation starts from the declared defaults").toStrictEqual({ environment: "", region: "us-east-1" });
});

test("changing the harness drops the model, and choosing the same one keeps it", () => {
  const form = formFromAutomation(saved);
  expect(changeHarness(form, "claude").model).toBe("");
  expect(changeHarness(form, "claude").harness).toBe("claude");
  expect(changeHarness(form, "codex")).toBe(form);
});

test("the options fill what the form left empty and nothing it has", () => {
  const options = { repositories: ["acme/api", "acme/web"], pipelines, defaultPipeline: "deploy" };
  const empty = withOptions(formFromAutomation(null), options, null);
  expect([empty.repository, empty.pipeline, empty.inputs]).toStrictEqual(["acme/api", "deploy", { environment: "", region: "us-east-1" }]);
  const kept = withOptions(formFromAutomation(saved), options, saved);
  expect([kept.repository, kept.pipeline, kept.inputs]).toStrictEqual(["acme/web", "deploy", { environment: "staging", region: "us-east-1" }]);
  expect(withOptions(formFromAutomation(null), { repositories: [], pipelines: [], defaultPipeline: "" }, null).pipeline).toBe("");
});

test("a run resets to the automation as saved, and knows which inputs its pipeline asks for", () => {
  expect(resetToSaved(saved, pipelines).inputs).toStrictEqual({ environment: "staging", region: "us-east-1" });
  expect(resetToSaved(saved, pipelines).prompt).toBe("Ship it.");
  expect(declaredInputs(formFromAutomation(saved), pipelines).map(item => [item.name, item.required])).toStrictEqual([["environment", true], ["region", false]]);
  expect(declaredInputs(formFromAutomation(saved), [])).toStrictEqual([]);
});
