import { expect, test } from "vitest";
import { noOptions } from "@/shared/agent-options";
import { canStart, createJobRequest, fieldErrors, formStart, initialInputValues, initialPipeline, keyFor, newJobKey, pipelineInputs, titleOf } from "./new-job";
import { job, knownHarnesses, pipelineSpec } from "@/testing/fixtures";

test("a new job is a CreateJob request with a key of its own", () => {
  expect(newJobKey(() => "abc")).toBe("ui-abc");
  expect(newJobKey()).not.toBe(newJobKey());
  expect(newJobKey()).toMatch(/^ui-[0-9a-f]{32}$/);
  const expected = (fields = {}) => ({
    key: "ui-1", repository: "owner/repo", pipeline: "coding", baseBranch: "", inputs: {}, options: undefined, work: { case: "prompt", value: "Fix it" }, ...fields,
  });
  expect(createJobRequest({ key: "ui-1", pipeline: "coding", repo: "owner/repo", prompt: "  Fix it \n" }), "the repository is its own field, not an input called repo").toStrictEqual(expected());
  expect(createJobRequest({ key: "ui-1", pipeline: "coding", repo: "owner/repo", prompt: "Fix it", options: { harness: "  ", model: "  " } })).toStrictEqual(expected());
  expect(createJobRequest({ key: "ui-1", pipeline: "coding", repo: "owner/repo", prompt: "Fix it", options: { harness: " codex ", model: " gpt-5-codex " } })).toStrictEqual(expected({ options: { harness: "codex", model: "gpt-5-codex" } }));
  expect(createJobRequest({ key: "ui-1", pipeline: "coding", repo: "owner/repo", prompt: "Fix it", options: { harness: "claude", model: "" } })).toStrictEqual(expected({ options: { harness: "claude" } }));
  expect(createJobRequest({ key: "ui-1", pipeline: "coding", repo: "owner/repo", prompt: "Fix it", options: { harness: "", model: "opus" } })).toStrictEqual(expected({ options: { model: "opus" } }));
  expect(createJobRequest({ key: "ui-1", pipeline: "coding", repo: "owner/repo", baseBranch: "  release/1.2  ", prompt: "Fix it" })).toStrictEqual(expected({ baseBranch: "release/1.2" }));
  expect(createJobRequest({ key: "ui-1", pipeline: "coding", repo: "owner/repo", baseBranch: "   ", prompt: "Fix it" })).toStrictEqual(expected());
  expect(createJobRequest({ key: "ui-1", pipeline: "coding", repo: "owner/repo", prompt: "Fix it", inputs: { repo: "other/repo", issue: "ENG-4" } }).inputs, "an input called repo never reaches the API, which refuses it").toStrictEqual({ issue: "ENG-4" });
});

test("a job needs a pipeline, a repository and a prompt", () => {
  expect(canStart({ pipeline: "coding", repo: "owner/repo", prompt: "Fix it" })).toBe(true);
  for (const missing of [{ pipeline: "" }, { repo: "" }, { prompt: "   \n" }]) {
    expect(canStart({ pipeline: "coding", repo: "owner/repo", prompt: "Fix it", ...missing })).toBe(false);
  }
});

test("the default pipeline is chosen first when it exists", () => {
  const pipelines = [{ name: "coding" }, { name: "spec" }];
  expect(initialPipeline(pipelines, "spec")).toBe("spec");
  expect(initialPipeline(pipelines, "ghost")).toBe("coding");
  expect(initialPipeline([], "coding")).toBe("");
});

test("the title is the prompt's first line, cut like the server cuts it", () => {
  expect(titleOf("\n  Fix the toasts  \nMore detail")).toBe("Fix the toasts");
  expect(titleOf("x".repeat(80))).toBe("x".repeat(80));
  expect(titleOf("é".repeat(90))).toBe(`${"é".repeat(79)}…`);
  expect(titleOf("")).toBe("");
});

test("a retry of the same fields keeps its key and an edit gets a new one", () => {
  let count = 0;
  const make = () => `ui-${++count}`;
  const first = keyFor(null, { repo: "owner/repo", prompt: "Fix it" }, make);
  expect(first.key).toBe("ui-1");
  expect(keyFor(first, { repo: "owner/repo", prompt: "Fix it" }, make)).toBe(first);
  expect(keyFor(first, { repo: "owner/repo", prompt: "Fix it", harness: "", model: "  " }, make)).toBe(first);
  expect(keyFor(first, { repo: "owner/repo", prompt: "Fix it better" }, make).key).toBe("ui-2");
  const withHarness = keyFor(first, { repo: "owner/repo", prompt: "Fix it", harness: "codex" }, make);
  expect(withHarness.key).toBe("ui-3");
  expect(keyFor(withHarness, { repo: "owner/repo", prompt: "Fix it", harness: " codex ", model: "" }, make)).toBe(withHarness);
  const withModel = keyFor(withHarness, { repo: "owner/repo", prompt: "Fix it", harness: "codex", model: "gpt-5-codex" }, make);
  expect(withModel.key).toBe("ui-4");
  const withBase = keyFor(withModel, { repo: "owner/repo", prompt: "Fix it", harness: "codex", model: "gpt-5-codex", baseBranch: "develop" }, make);
  expect(withBase.key).toBe("ui-5");
  expect(keyFor(withBase, { repo: "owner/repo", prompt: "Fix it", harness: "codex", model: "gpt-5-codex", baseBranch: " develop " }, make)).toBe(withBase);
});

test("pipelineInputs, initialInputValues, canStart and createJobRequest handle declared pipeline inputs", () => {
  const deploy = pipelineSpec({
    name: "deploy",
    inputs: [
      { name: "environment", description: "Target environment" },
      { name: "notes", description: "Optional notes", defaultValue: "" },
      { name: "region", description: "AWS region", defaultValue: "us-east-1" },
    ],
  });
  const declared = pipelineInputs(deploy);
  expect(declared).toStrictEqual([
    { name: "environment", description: "Target environment", default: undefined, required: true },
    { name: "notes", description: "Optional notes", default: "", required: false },
    { name: "region", description: "AWS region", default: "us-east-1", required: false },
  ]);
  expect(initialInputValues(deploy)).toStrictEqual({ environment: "", notes: "", region: "us-east-1" });
  expect(canStart({ pipeline: "deploy", repo: "owner/repo", prompt: "Deploy", inputs: { environment: "", region: "us-east-1" }, pipelineInputs: declared })).toBe(false);
  expect(canStart({ pipeline: "deploy", repo: "owner/repo", prompt: "Deploy", inputs: { environment: "staging", region: "us-east-1" }, pipelineInputs: declared })).toBe(true);
  expect(createJobRequest({ key: "ui-1", pipeline: "deploy", repo: "owner/repo", prompt: "Deploy", inputs: { environment: "staging", notes: "", region: "eu-west-1" }, pipelineInputs: declared })).toStrictEqual({ key: "ui-1", repository: "owner/repo", pipeline: "deploy", baseBranch: "", inputs: { environment: "staging", notes: "", region: "eu-west-1" }, options: undefined, work: { case: "prompt", value: "Deploy" } });
});

test("fieldErrors names each field a job cannot start without, in the form's order", () => {
  const declared = pipelineInputs(pipelineSpec({ inputs: [{ name: "cluster", description: "" }, { name: "environment", description: "" }, { name: "region", description: "", defaultValue: "us-east-1" }] }));
  expect(fieldErrors({ prompt: "  ", inputs: { environment: " ", region: "" }, pipelineInputs: declared })).toStrictEqual({
    "input:cluster": "Enter a value for cluster",
    "input:environment": "Enter a value for environment",
    prompt: "Say what the agent should do",
  });
  expect(Object.keys(fieldErrors({ prompt: "", pipelineInputs: declared })), "inputs come before the prompt, as on the form").toStrictEqual(["input:cluster", "input:environment", "prompt"]);
  expect(fieldErrors({ prompt: "Deploy", inputs: { cluster: "a", environment: "b" }, pipelineInputs: declared }), "an input with a default is optional").toStrictEqual({});
  expect(fieldErrors({ prompt: "Fix it" })).toStrictEqual({});
});

test("a draft keeps only what the form still offers", () => {
  const options = { pipelines: [{ name: "default", inputs: [] }], defaultPipeline: "default", repositories: ["owner/repo"] };
  const draft = { repo: "owner/gone", baseBranch: "", pipeline: "removed", inputs: { x: "1" }, options: { ...noOptions, harness: "old-harness", model: "m" }, prompt: "Do it" };
  expect(formStart(options, knownHarnesses, draft)).toStrictEqual({ repo: "owner/repo", baseBranch: "", pipeline: "default", inputs: {}, options: { ...noOptions, model: "m" }, prompt: "Do it" });
  expect(formStart(options, [], draft).options.harness, "the harnesses did not load, so the control plane decides").toBe("old-harness");
  expect(formStart(options, knownHarnesses).prompt).toBe("");
});

test("a new job sends its effort and advisor without the spaces around them", () => {
  expect(createJobRequest({ key: "ui-1", pipeline: "coding", repo: "owner/repo", prompt: "Fix it", options: { effort: " high ", advisor: " opus " } })).toMatchObject({ options: { effort: "high", advisor: "opus" } });
});
