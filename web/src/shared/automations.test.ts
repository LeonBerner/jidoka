import { expect, test } from "vitest";
import { at } from "@/testing/fixtures";
import { automationSpec, formatDueAt, formatNextDue } from "./automations";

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

test("a manual or scheduled form saves as the automation it describes", () => {
  const form = (fields = {}) => ({ name: "audit", repository: "o/r", baseBranch: "", pipeline: "default", options: { harness: "", model: "", effort: "", advisor: "" }, schedule: "", timezone: "UTC", inputs: {}, prompt: "Go", budget: { tokens: "", usd: "" }, dailyBudget: { tokens: "", usd: "" }, ...fields });
  const spec = (fields = {}) => ({ repository: "owner/app", baseBranch: "", pipeline: "default", prompt: "Audit", schedule: "", timezone: "", harness: "", model: "", effort: "", advisor: "", runsOn: [], inputs: {}, budget: undefined, dailyBudget: undefined, ...fields });
  expect(automationSpec(form({ repository: "owner/app", options: { harness: "codex", model: "gpt-5-codex", effort: "", advisor: "" }, prompt: " Audit " })), "a form without a schedule has no timezone").toStrictEqual(spec({ harness: "codex", model: "gpt-5-codex" }));
  expect(automationSpec(form({ repository: "owner/app", schedule: "0 9 * * *", timezone: "", prompt: "Audit" }))).toStrictEqual(spec({ schedule: "0 9 * * *", timezone: "UTC" }));
  expect(automationSpec(form({ repository: "owner/app", prompt: "Audit" }), { runsOn: ["gpu", "vpc"] }), "saving keeps the labels the form does not edit").toStrictEqual(spec({ runsOn: ["gpu", "vpc"] }));
  expect(automationSpec(form({ repository: "owner/app", baseBranch: " release/2.0 ", prompt: "Audit" }))).toStrictEqual(spec({ baseBranch: "release/2.0" }));
  expect(automationSpec(form({ repository: "owner/app", baseBranch: "  ", prompt: "Audit" }))).toStrictEqual(spec());
  expect(automationSpec(form({ repository: "owner/app", prompt: "Audit", budget: { tokens: "300000", usd: "" }, dailyBudget: { tokens: "", usd: "20" } })), "a unit left empty stays unset").toStrictEqual(spec({ budget: { tokens: 300000n }, dailyBudget: { usd: 20 } }));
});

test("a form saves the inputs that its pipeline declares", () => {
  const declared = [
    { name: "environment", description: "Env", default: undefined, required: true },
    { name: "region", description: "Region", default: "us-east-1", required: false },
  ];
  const form = (inputs: Record<string, string>, fields = {}) => ({ name: "deploy", repository: "o/r", baseBranch: "", pipeline: "deploy", options: { harness: "", model: "", effort: "", advisor: "" }, schedule: "", timezone: "UTC", inputs, prompt: "Go", budget: { tokens: "", usd: "" }, dailyBudget: { tokens: "", usd: "" }, ...fields });
  expect(automationSpec(form({ environment: "staging" }), { pipelineInputs: declared }).inputs).toStrictEqual({ environment: "staging", region: "us-east-1" });
  expect(automationSpec(form({ environment: "staging", region: "us-east-1" })).inputs, "before the pipeline is known the form's inputs go as they are").toStrictEqual({ environment: "staging", region: "us-east-1" });
  expect(automationSpec(form({ environment: "staging" }), { pipelineInputs: [] }).inputs, "a pipeline that declares none takes none").toStrictEqual({});
});
