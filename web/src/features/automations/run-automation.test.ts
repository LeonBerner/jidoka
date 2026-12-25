import { expect, test } from "vitest";
import { noOptions } from "@/shared/agent-options";
import { AutomationSpecSchema, create } from "@/testing/fixtures";
import { canRunAutomation, isPromptEdited, isRunEdited, runAutomationRequest } from "./run-automation";

test("runAutomationRequest overrides only the fields the run changed", () => {
  expect(isPromptEdited("Check PRs", "Check PRs")).toBe(false);
  expect(isPromptEdited("  Check PRs  ", "Check PRs")).toBe(false);
  expect(isPromptEdited("Check only flaky tests", "Check PRs")).toBe(true);

  expect(canRunAutomation("")).toBe(false);
  expect(canRunAutomation("   \n  ")).toBe(false);
  expect(canRunAutomation("Check PRs")).toBe(true);

  const saved = create(AutomationSpecSchema, { repository: "owner/app", pipeline: "default", options: { harness: "claude", model: "opus" }, prompt: "Check PRs", baseBranch: "", inputs: {} });
  const options = { ...noOptions, harness: "claude", model: "opus" };
  const form = (fields = {}) => ({ repository: "owner/app", pipeline: "default", options, prompt: "Check PRs", baseBranch: "", ...fields });
  expect(isRunEdited(form(), saved)).toBe(false);
  expect(runAutomationRequest("daily", form(), saved)).toStrictEqual({ name: "daily" });
  expect(runAutomationRequest("daily", form({ prompt: "  Custom prompt  " }), saved)).toStrictEqual({ name: "daily", prompt: "Custom prompt" });
  expect(runAutomationRequest("daily", form({ repository: "owner/api", pipeline: "neon", options: { ...options, harness: "codex", model: "gpt-5-codex" } }), saved)).toStrictEqual({ name: "daily", repository: "owner/api", pipeline: "neon", options: { harness: "codex", model: "gpt-5-codex" } });
  expect(runAutomationRequest("daily", form({ options: { ...options, harness: "", model: "" } }), saved)).toStrictEqual({ name: "daily", options: { harness: "", model: "" } });
});

test("a run overrides the inputs of its pipeline, and needs each required one", () => {
  const declared = [
    { name: "environment", description: "Env", default: undefined, required: true },
    { name: "region", description: "Region", default: "us-east-1", required: false },
  ];
  const saved = create(AutomationSpecSchema, { repository: "o/r", pipeline: "deploy", options: { harness: "", model: "" }, prompt: "Go", baseBranch: "", inputs: { environment: "staging", region: "us-east-1" } });
  const run = (inputs: Record<string, string>) => ({ repository: "o/r", pipeline: "deploy", options: noOptions, prompt: "Go", baseBranch: "", inputs });
  expect(isRunEdited(run({ environment: "staging", region: "us-east-1" }), saved, declared)).toBe(false);
  expect(runAutomationRequest("deploy", run({ environment: "staging", region: "us-east-1" }), saved, declared)).toStrictEqual({ name: "deploy" });
  expect(isRunEdited(run({ environment: "prod", region: "us-east-1" }), saved, declared)).toBe(true);
  expect(runAutomationRequest("deploy", run({ environment: "prod", region: "us-east-1" }), saved, declared)).toStrictEqual({ name: "deploy", inputs: { values: { environment: "prod", region: "us-east-1" } } });
  expect(canRunAutomation("Go", { environment: "" }, declared)).toBe(false);
  expect(canRunAutomation("Go", { environment: "prod" }, declared)).toBe(true);
});

test("a run overrides the base branch only when it differs, and can clear it", () => {
  const saved = create(AutomationSpecSchema, { repository: "owner/app", baseBranch: "develop", pipeline: "default", options: { harness: "", model: "" }, prompt: "Verify", inputs: {} });
  const run = (baseBranch: string) => ({ repository: "owner/app", baseBranch, pipeline: "default", options: noOptions, prompt: "Verify" });
  expect(isRunEdited(run("develop"), saved)).toBe(false);
  expect(runAutomationRequest("release", run("develop"), saved)).toStrictEqual({ name: "release" });
  expect(isRunEdited(run("staging"), saved)).toBe(true);
  expect(runAutomationRequest("release", run("staging"), saved)).toStrictEqual({ name: "release", baseBranch: "staging" });
  expect(runAutomationRequest("release", run(""), saved)).toStrictEqual({ name: "release", baseBranch: "" });
});

test("a run overrides the effort and advisor only where they differ", () => {
  const saved = create(AutomationSpecSchema, { repository: "o/r", pipeline: "default", options: { harness: "claude", effort: "high", advisor: "opus" }, prompt: "Go" });
  const run = (effort: string, advisor: string) => ({ repository: "o/r", pipeline: "default", options: { ...noOptions, harness: "claude", effort, advisor }, prompt: "Go", baseBranch: "" });
  expect(isRunEdited(run("high", "opus"), saved)).toBe(false);
  expect(runAutomationRequest("daily", run("high", "opus"), saved)).toStrictEqual({ name: "daily" });
  expect(isRunEdited(run("low", ""), saved)).toBe(true);
  expect(runAutomationRequest("daily", run("low", ""), saved)).toStrictEqual({ name: "daily", options: { effort: "low", advisor: "" } });
});

test.each([
  ["another model", { model: "haiku" }, { model: "haiku" }],
  ["another effort", { effort: "low" }, { effort: "low" }],
  ["another advisor", { advisor: "fable" }, { advisor: "fable" }],
  ["no model", { model: "" }, { model: "" }],
  ["no effort", { effort: "" }, { effort: "" }],
  ["no advisor", { advisor: "" }, { advisor: "" }],
  ["another harness and an effort", { harness: "codex", model: "", effort: "ultra", advisor: "" }, { harness: "codex", model: "", effort: "ultra", advisor: "" }],
  ["another harness and the saved effort", { harness: "codex", model: "", advisor: "" }, { harness: "codex", model: "", effort: "high", advisor: "" }],
])("a run with %s sends only that", (_, changed, sent) => {
  const options = { ...noOptions, harness: "claude", model: "sonnet", effort: "high", advisor: "opus" };
  const saved = create(AutomationSpecSchema, { repository: "o/r", pipeline: "default", prompt: "Go", options });
  const form = { repository: "o/r", pipeline: "default", prompt: "Go", baseBranch: "", options: { ...options, ...changed } };
  expect(isRunEdited(form, saved)).toBe(true);
  expect(runAutomationRequest("daily", form, saved)).toStrictEqual({ name: "daily", options: sent });
});
