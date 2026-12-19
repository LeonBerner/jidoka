import { expect, test } from "vitest";
import { at, AutomationSpecSchema, create, runner } from "./test-fixtures";

import {
  automationExample, automationSpec, canRunAutomation, canSaveAutomation, formatDueAt, formatNextDue,
  isPromptEdited, isRunEdited, onlineHarnessSet, runAutomationRequest,
} from "@/automations";

test("formatNextDue describes future run times cleanly", () => {
  const now = Date.parse("2026-11-25T12:00:00Z");
  expect(formatNextDue(undefined, now)).toBe("Unknown");
  expect(formatNextDue(at("2026-11-25T11:59:00Z"), now)).toBe("Due now");
  expect(formatNextDue(at("2026-11-25T12:00:00Z"), now)).toBe("Due now");
  expect(formatNextDue(at("2026-11-25T12:00:30Z"), now)).toBe("in <1m");
  expect(formatNextDue(at("2026-11-25T12:45:00Z"), now)).toBe("in 45m");
  expect(formatNextDue(at("2026-11-25T14:00:00Z"), now)).toBe("in 2h");
  expect(formatNextDue(at("2026-11-25T14:15:00Z"), now)).toBe("in 2h 15m");
  expect(formatNextDue(at("2026-11-27T15:00:00Z"), now)).toBe("in 2d 3h");
  expect(formatNextDue(at("2026-12-05T15:00:00Z"), now)).toBe("in 10d");
});

test("formatDueAt formats in the given timezone and falls back safely", () => {
  expect(formatDueAt(undefined, "UTC")).toBe("");
  expect(formatDueAt(at("2026-11-26T09:00:00Z"), "UTC")).toMatch(/Nov 26.*09:00/);
  expect(formatDueAt(at("2026-11-26T09:00:00Z"), "Not/A_Zone")).toMatch(/2026-11-26 09:00 UTC/);
});

test("runAutomationRequest overrides only the fields the run changed", () => {
  expect(isPromptEdited("Check PRs", "Check PRs")).toBe(false);
  expect(isPromptEdited("  Check PRs  ", "Check PRs")).toBe(false);
  expect(isPromptEdited("Check only flaky tests", "Check PRs")).toBe(true);

  expect(canRunAutomation("")).toBe(false);
  expect(canRunAutomation("   \n  ")).toBe(false);
  expect(canRunAutomation("Check PRs")).toBe(true);

  const saved = create(AutomationSpecSchema, { repository: "owner/app", pipeline: "default", harness: "claude", model: "opus", prompt: "Check PRs", baseBranch: "", inputs: {} });
  const form = (fields = {}) => ({ repository: "owner/app", pipeline: "default", harness: "claude", model: "opus", effort: "", advisor: "", prompt: "Check PRs", baseBranch: "", ...fields });
  expect(isRunEdited(form(), saved)).toBe(false);
  expect(runAutomationRequest("daily", form(), saved)).toStrictEqual({ name: "daily" });
  expect(runAutomationRequest("daily", form({ prompt: "  Custom prompt  " }), saved)).toStrictEqual({ name: "daily", prompt: "Custom prompt" });
  expect(runAutomationRequest("daily", form({ repository: "owner/api", pipeline: "neon", harness: "codex", model: "gpt-5-codex" }), saved)).toStrictEqual({ name: "daily", repository: "owner/api", pipeline: "neon", harness: "codex", model: "gpt-5-codex" });
  expect(runAutomationRequest("daily", form({ harness: "", model: "" }), saved)).toStrictEqual({ name: "daily", harness: "", model: "" });
  expect(automationExample).toMatch(/schedule:.*\ntimezone:.*\nrepo:.*\npipeline:/);
});

test("automationSpec and canSaveAutomation handle manual and scheduled forms", () => {
  const form = (fields = {}) => ({ name: "audit", repository: "o/r", baseBranch: "", pipeline: "default", harness: "", model: "", effort: "", advisor: "", schedule: "", timezone: "UTC", inputs: {}, prompt: "Go", budget: { tokens: "", usd: "" }, dailyBudget: { tokens: "", usd: "" }, ...fields });
  expect(canSaveAutomation(form({ name: "" }))).toBe(false);
  expect(canSaveAutomation(form({ name: "" }), { requireName: false })).toBe(true);
  expect(canSaveAutomation(form())).toBe(true);

  const spec = (fields = {}) => ({ repository: "owner/app", baseBranch: "", pipeline: "default", prompt: "Audit", schedule: "", timezone: "", harness: "", model: "", effort: "", advisor: "", runsOn: [], inputs: {}, budget: undefined, dailyBudget: undefined, ...fields });
  expect(automationSpec(form({ repository: "owner/app", harness: "codex", model: "gpt-5-codex", prompt: " Audit " })), "a form without a schedule has no timezone").toStrictEqual(spec({ harness: "codex", model: "gpt-5-codex" }));
  expect(automationSpec(form({ repository: "owner/app", schedule: "0 9 * * *", timezone: "", prompt: "Audit" }))).toStrictEqual(spec({ schedule: "0 9 * * *", timezone: "UTC" }));
  expect(automationSpec(form({ repository: "owner/app", prompt: "Audit" }), { runsOn: ["gpu", "vpc"] }), "saving keeps the labels the form does not edit").toStrictEqual(spec({ runsOn: ["gpu", "vpc"] }));
  expect(automationSpec(form({ repository: "owner/app", baseBranch: " release/2.0 ", prompt: "Audit" }))).toStrictEqual(spec({ baseBranch: "release/2.0" }));
  expect(automationSpec(form({ repository: "owner/app", baseBranch: "  ", prompt: "Audit" }))).toStrictEqual(spec());
  expect(automationSpec(form({ repository: "owner/app", prompt: "Audit", budget: { tokens: "300000", usd: "" }, dailyBudget: { tokens: "", usd: "20" } })), "a unit left empty stays unset").toStrictEqual(spec({ budget: { tokens: 300000n }, dailyBudget: { usd: 20 } }));
  expect(canSaveAutomation(form({ dailyBudget: { tokens: "", usd: "-1" } })), "a budget below zero").toBe(false);

  const now = Date.parse("2026-11-29T12:00:00Z");
  expect([...onlineHarnessSet([
      runner({ name: "fresh", lastContact: "2026-11-29T11:59:30Z", harnesses: ["steps", "claude", "codex"] }),
      runner({ name: "boundary", lastContact: "2026-11-29T11:58:30Z", harnesses: ["steps", "pi"] }),
      runner({ name: "stale", lastContact: "2026-11-29T11:50:00Z", harnesses: ["steps", "agy"] }),
      runner({ name: "missing-contact", harnesses: ["steps", "agy"] }),
    ], now)]).toStrictEqual(["claude", "codex"]);
});

test("automation helpers validate, serialize, and override pipeline inputs", () => {
  const declared = [
    { name: "environment", description: "Env", default: undefined, required: true },
    { name: "region", description: "Region", default: "us-east-1", required: false },
  ];
  const form = (inputs: Record<string, string>, fields = {}) => ({ name: "deploy", repository: "o/r", baseBranch: "", pipeline: "deploy", harness: "", model: "", effort: "", advisor: "", schedule: "", timezone: "UTC", inputs, prompt: "Go", budget: { tokens: "", usd: "" }, dailyBudget: { tokens: "", usd: "" }, ...fields });
  expect(canSaveAutomation(form({ environment: "", region: "us-east-1" }), { pipelineInputs: declared })).toBe(false);
  expect(canSaveAutomation(form({ environment: "staging", region: "us-east-1" }), { pipelineInputs: declared })).toBe(true);
  expect(automationSpec(form({ environment: "staging" }), { pipelineInputs: declared }).inputs).toStrictEqual({ environment: "staging", region: "us-east-1" });
  expect(automationSpec(form({ environment: "staging", region: "us-east-1" })).inputs, "before the pipeline is known the form's inputs go as they are").toStrictEqual({ environment: "staging", region: "us-east-1" });
  expect(automationSpec(form({ environment: "staging" }), { pipelineInputs: [] }).inputs, "a pipeline that declares none takes none").toStrictEqual({});

  const saved = create(AutomationSpecSchema, { repository: "o/r", pipeline: "deploy", harness: "", model: "", prompt: "Go", baseBranch: "", inputs: { environment: "staging", region: "us-east-1" } });
  const run = (inputs: Record<string, string>) => ({ repository: "o/r", pipeline: "deploy", harness: "", model: "", effort: "", advisor: "", prompt: "Go", baseBranch: "", inputs });
  expect(isRunEdited(run({ environment: "staging", region: "us-east-1" }), saved, declared)).toBe(false);
  expect(runAutomationRequest("deploy", run({ environment: "staging", region: "us-east-1" }), saved, declared)).toStrictEqual({ name: "deploy" });
  expect(isRunEdited(run({ environment: "prod", region: "us-east-1" }), saved, declared)).toBe(true);
  expect(runAutomationRequest("deploy", run({ environment: "prod", region: "us-east-1" }), saved, declared)).toStrictEqual({ name: "deploy", inputs: { values: { environment: "prod", region: "us-east-1" } } });
  expect(canRunAutomation("Go", { environment: "" }, declared)).toBe(false);
  expect(canRunAutomation("Go", { environment: "prod" }, declared)).toBe(true);
});

test("a run overrides the base branch only when it differs, and can clear it", () => {
  const saved = create(AutomationSpecSchema, { repository: "owner/app", baseBranch: "develop", pipeline: "default", harness: "", model: "", prompt: "Verify", inputs: {} });
  const run = (baseBranch: string) => ({ repository: "owner/app", baseBranch, pipeline: "default", harness: "", model: "", effort: "", advisor: "", prompt: "Verify" });
  expect(isRunEdited(run("develop"), saved)).toBe(false);
  expect(runAutomationRequest("release", run("develop"), saved)).toStrictEqual({ name: "release" });
  expect(isRunEdited(run("staging"), saved)).toBe(true);
  expect(runAutomationRequest("release", run("staging"), saved)).toStrictEqual({ name: "release", baseBranch: "staging" });
  expect(runAutomationRequest("release", run(""), saved)).toStrictEqual({ name: "release", baseBranch: "" });
});

test("a run overrides the effort and advisor only where they differ", () => {
  const saved = create(AutomationSpecSchema, { repository: "o/r", pipeline: "default", harness: "claude", effort: "high", advisor: "opus", prompt: "Go" });
  const run = (effort: string, advisor: string) => ({ repository: "o/r", pipeline: "default", harness: "claude", model: "", effort, advisor, prompt: "Go", baseBranch: "" });
  expect(isRunEdited(run("high", "opus"), saved)).toBe(false);
  expect(runAutomationRequest("daily", run("high", "opus"), saved)).toStrictEqual({ name: "daily" });
  expect(isRunEdited(run("low", ""), saved)).toBe(true);
  expect(runAutomationRequest("daily", run("low", ""), saved)).toStrictEqual({ name: "daily", effort: "low", advisor: "" });
});
