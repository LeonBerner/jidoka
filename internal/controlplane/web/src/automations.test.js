import assert from "node:assert/strict";
import test from "node:test";
import { at, runner } from "./test-fixtures.js";
import { testVite } from "./test-vite.js";

// automations.ts is TypeScript, so it loads through Vite.
const {
  automationExample, automationSpec, canRunAutomation, canSaveAutomation, formatDueAt, formatNextDue,
  isPromptEdited, isRunEdited, onlineHarnessSet, runAutomationRequest,
} = await (await testVite()).ssrLoadModule("/src/automations.ts");

test("formatNextDue describes future run times cleanly", () => {
  const now = Date.parse("2026-11-25T12:00:00Z");
  assert.equal(formatNextDue(undefined, now), "Unknown");
  assert.equal(formatNextDue(at("2026-11-25T11:59:00Z"), now), "Due now");
  assert.equal(formatNextDue(at("2026-11-25T12:00:00Z"), now), "Due now");
  assert.equal(formatNextDue(at("2026-11-25T12:00:30Z"), now), "in <1m");
  assert.equal(formatNextDue(at("2026-11-25T12:45:00Z"), now), "in 45m");
  assert.equal(formatNextDue(at("2026-11-25T14:00:00Z"), now), "in 2h");
  assert.equal(formatNextDue(at("2026-11-25T14:15:00Z"), now), "in 2h 15m");
  assert.equal(formatNextDue(at("2026-11-27T15:00:00Z"), now), "in 2d 3h");
  assert.equal(formatNextDue(at("2026-12-05T15:00:00Z"), now), "in 10d");
});

test("formatDueAt formats in the given timezone and falls back safely", () => {
  assert.equal(formatDueAt(undefined, "UTC"), "");
  assert.match(formatDueAt(at("2026-11-26T09:00:00Z"), "UTC"), /Nov 26.*09:00/);
  assert.match(formatDueAt(at("2026-11-26T09:00:00Z"), "Not/A_Zone"), /2026-11-26 09:00 UTC/);
});

test("runAutomationRequest overrides only the fields the run changed", () => {
  assert.equal(isPromptEdited("Check PRs", "Check PRs"), false);
  assert.equal(isPromptEdited("  Check PRs  ", "Check PRs"), false);
  assert.equal(isPromptEdited("Check only flaky tests", "Check PRs"), true);

  assert.equal(canRunAutomation(""), false);
  assert.equal(canRunAutomation("   \n  "), false);
  assert.equal(canRunAutomation("Check PRs"), true);

  const saved = { repository: "owner/app", pipeline: "default", harness: "claude", model: "opus", prompt: "Check PRs", baseBranch: "", inputs: {} };
  const form = (fields = {}) => ({ repository: "owner/app", pipeline: "default", harness: "claude", model: "opus", prompt: "Check PRs", baseBranch: "", ...fields });
  assert.equal(isRunEdited(form(), saved), false);
  assert.deepEqual(runAutomationRequest("daily", form(), saved), { name: "daily" });
  assert.deepEqual(runAutomationRequest("daily", form({ prompt: "  Custom prompt  " }), saved), { name: "daily", prompt: "Custom prompt" });
  assert.deepEqual(
    runAutomationRequest("daily", form({ repository: "owner/api", pipeline: "neon", harness: "codex", model: "gpt-5-codex" }), saved),
    { name: "daily", repository: "owner/api", pipeline: "neon", harness: "codex", model: "gpt-5-codex" },
  );
  assert.deepEqual(runAutomationRequest("daily", form({ harness: "", model: "" }), saved), { name: "daily", harness: "", model: "" });
  assert.match(automationExample, /schedule:.*\ntimezone:.*\nrepo:.*\npipeline:/);
});

test("automationSpec and canSaveAutomation handle manual and scheduled forms", () => {
  const form = (fields = {}) => ({ name: "audit", repository: "o/r", baseBranch: "", pipeline: "default", harness: "", model: "", schedule: "", timezone: "UTC", inputs: {}, prompt: "Go", ...fields });
  assert.equal(canSaveAutomation(form({ name: "" })), false);
  assert.equal(canSaveAutomation(form({ name: "" }), { requireName: false }), true);
  assert.equal(canSaveAutomation(form()), true);

  const spec = (fields = {}) => ({ repository: "owner/app", baseBranch: "", pipeline: "default", prompt: "Audit", schedule: "", timezone: "", harness: "", model: "", runsOn: [], inputs: {}, ...fields });
  assert.deepEqual(
    automationSpec(form({ repository: "owner/app", harness: "codex", model: "gpt-5-codex", prompt: " Audit " })),
    spec({ harness: "codex", model: "gpt-5-codex" }),
    "a form without a schedule has no timezone",
  );
  assert.deepEqual(automationSpec(form({ repository: "owner/app", schedule: "0 9 * * *", timezone: "", prompt: "Audit" })), spec({ schedule: "0 9 * * *", timezone: "UTC" }));
  assert.deepEqual(automationSpec(form({ repository: "owner/app", prompt: "Audit" }), { runsOn: ["gpu", "vpc"] }), spec({ runsOn: ["gpu", "vpc"] }), "saving keeps the labels the form does not edit");
  assert.deepEqual(automationSpec(form({ repository: "owner/app", baseBranch: " release/2.0 ", prompt: "Audit" })), spec({ baseBranch: "release/2.0" }));
  assert.deepEqual(automationSpec(form({ repository: "owner/app", baseBranch: "  ", prompt: "Audit" })), spec());

  const now = Date.parse("2026-11-29T12:00:00Z");
  assert.deepEqual(
    [...onlineHarnessSet([
      runner({ name: "fresh", lastContact: "2026-11-29T11:59:30Z", harnesses: ["steps", "claude", "codex"] }),
      runner({ name: "boundary", lastContact: "2026-11-29T11:58:30Z", harnesses: ["steps", "pi"] }),
      runner({ name: "stale", lastContact: "2026-11-29T11:50:00Z", harnesses: ["steps", "agy"] }),
      { name: "missing-contact", harnesses: ["steps", "agy"] },
    ], now)],
    ["claude", "codex"],
  );
});

test("automation helpers validate, serialize, and override pipeline inputs", () => {
  const declared = [
    { name: "environment", description: "Env", default: undefined, required: true },
    { name: "region", description: "Region", default: "us-east-1", required: false },
  ];
  const form = (inputs, fields = {}) => ({ name: "deploy", repository: "o/r", baseBranch: "", pipeline: "deploy", harness: "", model: "", schedule: "", timezone: "UTC", inputs, prompt: "Go", ...fields });
  assert.equal(canSaveAutomation(form({ environment: "", region: "us-east-1" }), { pipelineInputs: declared }), false);
  assert.equal(canSaveAutomation(form({ environment: "staging", region: "us-east-1" }), { pipelineInputs: declared }), true);
  assert.deepEqual(automationSpec(form({ environment: "staging" }), { pipelineInputs: declared }).inputs, { environment: "staging", region: "us-east-1" });
  assert.deepEqual(automationSpec(form({ environment: "staging", region: "us-east-1" })).inputs, { environment: "staging", region: "us-east-1" }, "before the pipeline is known the form's inputs go as they are");
  assert.deepEqual(automationSpec(form({ environment: "staging" }), { pipelineInputs: [] }).inputs, {}, "a pipeline that declares none takes none");

  const saved = { repository: "o/r", pipeline: "deploy", harness: "", model: "", prompt: "Go", baseBranch: "", inputs: { environment: "staging", region: "us-east-1" } };
  const run = inputs => ({ repository: "o/r", pipeline: "deploy", harness: "", model: "", prompt: "Go", baseBranch: "", inputs });
  assert.equal(isRunEdited(run({ environment: "staging", region: "us-east-1" }), saved, declared), false);
  assert.deepEqual(runAutomationRequest("deploy", run({ environment: "staging", region: "us-east-1" }), saved, declared), { name: "deploy" });
  assert.equal(isRunEdited(run({ environment: "prod", region: "us-east-1" }), saved, declared), true);
  assert.deepEqual(
    runAutomationRequest("deploy", run({ environment: "prod", region: "us-east-1" }), saved, declared),
    { name: "deploy", inputs: { values: { environment: "prod", region: "us-east-1" } } },
  );
  assert.equal(canRunAutomation("Go", { environment: "" }, declared), false);
  assert.equal(canRunAutomation("Go", { environment: "prod" }, declared), true);
});

test("a run overrides the base branch only when it differs, and can clear it", () => {
  const saved = { repository: "owner/app", baseBranch: "develop", pipeline: "default", harness: "", model: "", prompt: "Verify", inputs: {} };
  const run = baseBranch => ({ repository: "owner/app", baseBranch, pipeline: "default", harness: "", model: "", prompt: "Verify" });
  assert.equal(isRunEdited(run("develop"), saved), false);
  assert.deepEqual(runAutomationRequest("release", run("develop"), saved), { name: "release" });
  assert.equal(isRunEdited(run("staging"), saved), true);
  assert.deepEqual(runAutomationRequest("release", run("staging"), saved), { name: "release", baseBranch: "staging" });
  assert.deepEqual(runAutomationRequest("release", run(""), saved), { name: "release", baseBranch: "" });
});
