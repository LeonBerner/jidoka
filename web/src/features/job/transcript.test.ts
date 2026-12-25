import { expect, test } from "vitest";
import React from "react";
import { JobView } from "./page";
import { mockApi } from "@/testing/api";
import { click, eventually, query, queryAll, render, selectTab } from "@/testing/dom";
import { JobState, RunService, RunState, StepState, getJob, job, pipelineStep, processOutput, run, runEvents, step, stepStarted, type RunEvent } from "@/testing/fixtures";

const now = new Date().toISOString();
const implementLog = [
  "Claude Code started with claude-opus-4-5",
  "The toast closes before its timer ends.",
  "▸ Read src/toast.tsx",
  "▸ Run npm test",
  "  failed: 1 test failed",
  "▸ Edit src/toast.tsx",
  "Finished after 4 turns in 1m2s, $0.12",
].join("\n") + "\n";

const events: RunEvent[] = [stepStarted("checkout", now), processOutput("Cloned owner/repo\n"), stepStarted("implement", now), processOutput(implementLog)];

async function showJob() {
  mockApi().on(RunService.method.listRunEvents, () => runEvents({ events }));
  const detail = getJob({
    job: job({ id: "j_1", title: "Fix the toasts", repository: "owner/repo", state: JobState.FAILED, createdAt: now, updatedAt: now }),
    steps: [pipelineStep({ name: "checkout" }), pipelineStep({ name: "implement", agents: [{ name: "implement", options: { harness: "claude" } }] })],
    runs: [run({ id: "run_1", state: RunState.FAILED, failedStep: "implement", startedAt: now, endedAt: now, steps: [
      step({ name: "checkout", state: StepState.SUCCEEDED, duration: 4000 }),
      step({ name: "implement", state: StepState.FAILED, duration: 62000, agents: [{ name: "implement", options: { harness: "claude" } }] }),
    ] })],
  });
  await render(React.createElement(JobView, { detail }));
  await eventually(() => query("[data-step-panel] [data-log]"));
}

const tabs = () => queryAll("[data-step-panel] [role='tab']").map(tab => tab.textContent);
const stepRow = (name: string) => query(`[data-runs] li[data-step="${name}"] > button`);

test("an agent step reads as a transcript beside its log: the agent's words, each call and why it failed, and how it ended", async () => {
  await showJob();
  expect(tabs()).toStrictEqual(["Log", "Transcript", "Changes", "Route"]);
  expect(query("[data-step-panel] [data-log]").textContent, "the log stays the first view").toBe(implementLog);

  await selectTab("Transcript");
  const entries = queryAll("[data-transcript] > li");
  expect(entries.map(entry => [entry.dataset.entry, entry.textContent])).toStrictEqual([
    ["start", "Claude Code started with claude-opus-4-5"],
    ["message", "The toast closes before its timer ends."],
    ["call", "Readsrc/toast.tsx"],
    ["call", "Runnpm testFailed: 1 test failed"],
    ["call", "Editsrc/toast.tsx"],
    ["summary", "Finished after 4 turns in 1m2s, $0.12"],
  ]);
  expect(query("[data-transcript]").getAttribute("aria-label")).toBe("Transcript of implement");
  expect(query("[data-call-failure]").textContent).toBe("Failed: 1 test failed");
  expect(query("[data-step-status]").textContent, "the step's state shows above its transcript too").toMatch(/Failed/);
});

test("a step no agent ran has no transcript, and shows its log while the transcript is the tab picked", async () => {
  await showJob();
  await selectTab("Transcript");
  await click(stepRow("checkout"));
  expect(tabs()).toStrictEqual(["Log", "Changes", "Route"]);
  expect(query("[data-step-panel] [data-log]").textContent).toBe("Cloned owner/repo\n");

  await click(stepRow("implement"));
  expect(query("[data-transcript]"), "the transcript comes back on the agent step").toBeTruthy();
});

test("while an agent step runs, a call it keeps repeating shows above its transcript and where it was found", async () => {
  const log = ["▸ Run npm test", "  failed: FAIL", "  same failure 3 times: Bash", "▸ Run npm test", "  failed: FAIL", "  same failure 4 times: Bash"].join("\n") + "\n";
  mockApi().on(RunService.method.listRunEvents, () => runEvents({ events: [stepStarted("implement", now), processOutput(log)] }));
  const detail = getJob({
    job: job({ id: "j_1", title: "Fix the toasts", repository: "owner/repo", state: JobState.RUNNING, createdAt: now, updatedAt: now }),
    steps: [pipelineStep({ name: "implement", agents: [{ name: "implement", options: { harness: "claude" } }] })],
    runs: [run({ id: "run_1", state: RunState.RUNNING, startedAt: now })],
  });
  await render(React.createElement(JobView, { detail }));
  await eventually(() => query("[data-step-repeats]"));
  expect(query("[data-step-repeats]").textContent).toBe("Repeating a call: Bash failed the same way 4 times.");

  await selectTab("Transcript");
  expect(queryAll("[data-transcript] > li").map(entry => [entry.dataset.entry, entry.textContent])).toStrictEqual([
    ["call", "Runnpm testFailed: FAIL"],
    ["repeat", "Bash failed the same way 4 times"],
    ["call", "Runnpm testFailed: FAIL"],
  ]);
});
