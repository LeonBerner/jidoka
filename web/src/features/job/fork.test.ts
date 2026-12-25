import { expect, test } from "vitest";
import React from "react";
import { runsWith } from "./compared";
import { emptyMeans } from "./fork";
import { JobPage, JobView } from "./page";
import { noOptions, readOptions } from "@/shared/agent-options";
import { connectFailure, mockApi } from "@/testing/api";
import { buttonNamed, click, eventually, query, render, setValue, staticHtml } from "@/testing/dom";
import { HistoryKind, JobService, JobState, MergeDecision, MergeRisk, PullRequestState, RunService, UserRole, getJob, job, knownHarnesses, runEvents } from "@/testing/fixtures";

const startCommit = "f".repeat(40);
const first = (init: Parameters<typeof job>[0] = {}) => job({ id: "j_1", title: "Retry the upload", repository: "owner/repo", pipeline: "default", state: JobState.PR_READY, options: { harness: "codex", model: "gpt-5" }, ...init });
const pull = (number: number, state: PullRequestState) => ({ number, state, url: `https://github.com/owner/repo/pull/${number}` });
const view = (init: Parameters<typeof getJob>[0] = {}) => getJob({ job: first(), startCommit, history: [{ id: 1n, kind: HistoryKind.REQUEST, body: "Retry the upload" }], ...init });
const page = (detail: ReturnType<typeof view>, role = UserRole.ADMIN) => staticHtml(React.createElement(JobView, { detail, role }));
const dialog = () => query("[data-fork-dialog]");

const serve = (detail = view()) => mockApi()
  .on(RunService.method.listRunEvents, () => runEvents({ events: [] }))
  .on(JobService.method.getJob, () => detail);

test("Fork is on a job whose start commit Jidoka knows, for whoever may run jobs", () => {
  expect(page(view(), UserRole.MEMBER)).toContain("data-fork");
  expect(page(view(), UserRole.VIEWER)).not.toContain("data-fork");
  expect(page(view({ startCommit: "" }))).not.toContain("data-fork");
});

test("an empty field says what the fork keeps", () => {
  const kept = { ...noOptions, harness: "codex", model: "gpt-5", effort: "high" };
  expect(emptyMeans(knownHarnesses, kept, "")).toStrictEqual({ harness: "Same (Codex)", model: "Same (gpt-5)", effort: "Same (high)" });
  expect(emptyMeans(knownHarnesses, kept, "claude"), "another harness keeps no model or effort").toStrictEqual({ harness: "Same (Codex)", model: "Harness default", effort: "Harness default" });
  expect(emptyMeans(knownHarnesses, noOptions, "").model).toBe("Pipeline default");
});

test("a fork sends only what differs, retries with the same key and opens the new job", async () => {
  let refuse = true;
  const api = serve().on(JobService.method.forkJob, () => refuse ? connectFailure("unavailable", "the forge did not answer") : { job: first({ id: "j_2", forkedFrom: "j_1" }), created: true });
  await render(React.createElement(JobPage, { jobID: "j_1", role: UserRole.MEMBER }));
  await eventually(() => query("[data-fork]"));
  await click(buttonNamed("Fork"));
  expect(query<HTMLTextAreaElement>("#fork-prompt", dialog()).value).toBe("Retry the upload");
  await setValue(query<HTMLSelectElement>("#fork-harness", dialog()), "claude");
  await click(buttonNamed("Start fork", dialog()));
  await eventually(() => expect(query("[data-slot=error-banner]", dialog()).textContent).toMatch(/^Couldn’t fork the job\. /));
  refuse = false;
  await click(buttonNamed("Start fork", dialog()));
  await eventually(() => expect(window.location.hash).toBe("#/jobs/j_2"));

  const [lost, sent] = api.calls(JobService.method.forkJob).map(call => call.request);
  expect(sent).toMatchObject({ jobId: "j_1", prompt: "Retry the upload" });
  expect(readOptions(sent.options)).toStrictEqual({ ...noOptions, harness: "claude" });
  expect(sent.key).toBe(lost.key);
});

const compared = (forkState: PullRequestState) => view({
  job: first({ pullRequest: pull(7, PullRequestState.OPEN) }),
  compared: [
    { job: first({ pullRequest: pull(7, PullRequestState.OPEN) }), checks: { failed: 1, passed: 2 } },
    {
      job: first({ id: "j_2", forkedFrom: "j_1", options: { harness: "claude", model: "opus" }, state: JobState.DONE, pullRequest: pull(9, forkState), mergeGate: { decision: MergeDecision.APPROVE, risk: MergeRisk.LOW, reason: "Small." } }),
      figures: { tokens: 1200n, costUsd: 0.4, elapsed: { seconds: 125n } },
      change: { files: 2n, additions: 30n, deletions: 5n },
    },
  ],
});

test("the job page compares a job with its forks", async () => {
  serve(compared(PullRequestState.OPEN));
  await render(React.createElement(JobPage, { jobID: "j_1", role: UserRole.MEMBER }));
  await eventually(() => query("[data-compared]"));
  expect(query<HTMLAnchorElement>("[data-compared-job=j_2] a").getAttribute("href")).toBe("#/jobs/j_2");
  const table = [...query("[data-compared] table").querySelectorAll("tr")].map(row => [...row.children].map(cell => cell.textContent));
  expect(table).toStrictEqual([
    ["Measure", "This job", "j_2"],
    ["Runs with", "Codex, gpt-5", "Claude Code, opus"],
    ["State", "Needs you", "Done"],
    ["Pull request", "#7Open", "#9Open"],
    ["Merge gate risk", "None", "Low"],
    ["Checks", "1 of 3 checks failed", "Not known"],
    ["Files changed", "None", "2"],
    ["Lines changed", "None", "+30 −5"],
    ["Run time", "None", "2m 5s"],
    ["Spend", "None", "1.2k tokens · $0.40"],
  ]);
  expect(document.querySelector("[data-other-pull-request]"), "nothing merged yet").toBe(null);
});

test("once one pull request merged, the page asks about the one that is still open", async () => {
  serve(compared(PullRequestState.MERGED));
  await render(React.createElement(JobPage, { jobID: "j_1", role: UserRole.MEMBER }));
  await eventually(() => query("[data-other-pull-request]"));
  const notice = query("[data-other-pull-request]");
  expect(notice.textContent).toContain("Pull request #9 merged");
  expect(query<HTMLAnchorElement>("a", notice).href).toBe("https://github.com/owner/repo/pull/7");
});

test("a fork names the job it was forked from, and a job with no fork shows no comparison", () => {
  expect(page(view({ job: first({ id: "j_2", forkedFrom: "j_1" }) }))).toMatch(/Forked from[\s\S]*#\/jobs\/j_1/);
  expect(page(view())).not.toContain("data-compared");
});

test("runsWith names what a job chose, or its pipeline's default", () => {
  expect(runsWith(knownHarnesses, { options: { harness: "claude", model: "opus", effort: "high" } })).toBe("Claude Code, opus, high");
  expect(runsWith(knownHarnesses, { options: { harness: "", model: "", effort: "" } })).toBe("Pipeline default");
});
