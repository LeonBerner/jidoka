import { expect, test, type TestContext } from "vitest";
import React, { act } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { JSDOM } from "jsdom";
import type { JsonObject } from "@bufbuild/protobuf";
import { connectFailure, connectReply, connectRequest, type Friendly } from "./test-fixtures";
import { srcDir } from "./test-files";

import * as api from "./test-fixtures";
import { query, queryAll } from "./test-dom";
import type { LucideIcon } from "lucide-react";
import type { JobStateName } from "@/jobs";
import type { StepStateName } from "@/step-log";
import { JobState, RunState, StepState, StepKind, GateDecision, HistoryKind, PullRequestState, MergeDecision, MergeRisk, job, run, step, historyEntry, figures, child, pipelineStep, getJob, runEvents, stepStarted, processOutput, runPatch, reply } from "./test-fixtures";

const now = new Date().toISOString();
const baseJob = { id: "t_1", title: "Fix the toasts", repository: "owner/repo", pipeline: "default", createdAt: now, updatedAt: now };

// detail is a GetJob reply: the job, and what the call sends about it.
const detail = (jobInit: Parameters<typeof job>[0] = {}, rest: Parameters<typeof getJob>[0] = {}) => getJob({ job: job({ ...baseJob, ...jobInit }), ...rest });
const pipelineOf = (...names: string[]) => names.map(name => pipelineStep({ name }));
const entry = (id: number, kind: api.HistoryKind, body: string, author = "jidoka", createdAt = now) => historyEntry({ id: BigInt(id), kind, author, body, createdAt });
const ok = (state: api.StepState, name: string, duration?: number, extra: Friendly<typeof api.StepResultSchema> = {}) => step({ name, state, duration, ...extra });
const pullRequest = (number: number, init: Friendly<typeof api.PullRequestSchema> = {}) => ({ number, url: `https://github.com/owner/repo/pull/${number}`, state: PullRequestState.OPEN, stateChangedAt: now, ...init });

async function loadPage() {
  return (await import("@/job/page"));
}

const staticPage = async () => {
  const { JobView } = await loadPage();
  return (detail: api.GetJobResponse, role = api.UserRole.ADMIN) => renderToStaticMarkup(React.createElement(JobView, { detail, role }));
};

// serve answers the Connect calls the job page makes, and keeps each one: its
// method, its message as protobuf JSON, and the signal it can be aborted by. A
// run's events are empty unless the test says. handle returns a Response for a
// procedure it knows.
type Call = { procedure: string | undefined; url: string; method: string; request: JsonObject; signal: AbortSignal | null | undefined };

function serve(handle: (call: Call) => Response | undefined = () => undefined) {
  const calls: Call[] = [];
  const fetch: typeof globalThis.fetch = async (url, init) => {
    const procedure = /\/api\/jidoka\.v1\.\w+\/(\w+)/.exec(String(url))?.[1];
    const call = { procedure, url: String(url), method: init?.method ?? "GET", request: connectRequest(url, init), signal: init?.signal };
    calls.push(call);
    return handle(call) ?? (procedure === "ListRunEvents" ? reply(api.ListRunEventsResponseSchema, runEvents()) : connectFailure("internal", `unexpected ${url}`));
  };
  return { fetch, calls, of: (procedure: string) => calls.filter(call => call.procedure === procedure) };
}

// mount puts the page in a browser of its own, where fetch is the test's.
async function mount(context: TestContext, { fetch, url = "http://localhost/#/jobs/t_1" }: { fetch: typeof globalThis.fetch; url?: string }) {
  const dom = new JSDOM('<div id="root"></div>', { url });
  const previous = new Map<string, PropertyDescriptor | undefined>();
  for (const name of ["window", "document", "navigator", "HTMLElement", "MouseEvent", "KeyboardEvent", "Event", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: Reflect.get(dom.window, name) });
  }
  globalThis.fetch = fetch;
  Reflect.set(globalThis, "IS_REACT_ACT_ENVIRONMENT", true);
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(query("#root"));
  context.onTestFinished(async () => {
    await act(async () => root.unmount());
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else Reflect.deleteProperty(globalThis, name);
    }
  });
  const mod = await (await import("@/job/page"));
  return {
    dom,
    mod,
    render: (element: React.ReactElement) => act(async () => root.render(element)),
    click: (element: Element | null | undefined) => act(async () => {
      if (!element) throw new Error("nothing to click");
      element.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
    }),
    // wait lets the page's own timers and requests run until it has what it waits for.
    wait: async (until: () => unknown) => { for (let i = 0; i < 50 && !until(); i++) await act(() => new Promise(resolve => setTimeout(resolve, 20))); },
  };
}

const button = (scope: string, name: string) => queryAll(`${scope} button`).find(element => element.textContent?.trim() === name);

test("a failed job says why at the top, and a result's links can be clicked", { timeout: 30000 }, async () => {
  const page = await staticPage();

  const failed = page(detail({ state: JobState.FAILED }, {
    history: [entry(1, HistoryKind.REQUEST, "Fix it", "alice"), entry(2, HistoryKind.MESSAGE, "Jidoka could not get a GitHub token from the GitHub App: not installed.")],
    runs: [run({ id: "run_1", state: RunState.FAILED, startedAt: now, endedAt: now })],
  }));
  const panel = /<section data-job-failure[^>]*>(.*?)<\/section>/.exec(failed);
  expect(panel, failed).toBeTruthy();
  expect(panel?.[1]).toMatch(/could not get a GitHub token from the GitHub App: not installed\.</);
  expect(failed.indexOf("data-job-failure") < failed.indexOf("Attempt 1"), "the reason comes before the attempts").toBeTruthy();
  expect(failed, "a run with no steps draws no empty pipeline").not.toMatch(/data-pipeline/);

  const reported = page(detail({ state: JobState.FAILED }, {
    history: [entry(1, HistoryKind.MESSAGE, "The tests would not pass.")],
    runs: [
      run({ id: "run_1", state: RunState.SUCCEEDED, startedAt: now, endedAt: now, report: { summary: "An older result." } }),
      run({ id: "run_2", state: RunState.FAILED, startedAt: now, endedAt: now, report: { summary: "The tests would not pass." } }),
    ],
  }));
  expect(reported, reported).toMatch(/data-job-failure/);
  expect(reported.split("The tests would not pass.").length - 1, "the reason shows once in the panel and once in History").toBe(2);
  expect(reported, "a failed job shows no Result beside its reason").not.toMatch(/data-job-result/);
  expect(reported, "an earlier attempt's result does not show under the reason").not.toMatch(/An older result\./);

  const done = page(detail({ state: JobState.DONE }, {
    runs: [run({ id: "run_1", state: RunState.SUCCEEDED, startedAt: now, endedAt: now, report: { summary: "Merged: https://github.com/owner/repo/pull/642" } })],
  }));
  expect(done).toMatch(/Merged: <a data-slot="text-link" href="https:\/\/github.com\/owner\/repo\/pull\/642" target="_blank" rel="noreferrer"[^>]*>https:\/\/github.com\/owner\/repo\/pull\/642<svg/);
  expect(done, "a job that passed shows no failure").not.toMatch(/data-job-failure/);
});

test("a run that failed before any step started says no steps ran", { timeout: 30000 }, async context => {
  const server = serve();
  const { mod, render, wait } = await mount(context, { fetch: server.fetch });
  const view = detail({ state: JobState.FAILED }, { runs: [run({ id: "run_1", state: RunState.FAILED, startedAt: now, endedAt: now })] });
  await render(React.createElement(mod.JobView, { detail: view }));
  await wait(() => document.body.textContent.includes("No steps ran."));
  expect(server.calls.map(call => [call.procedure, call.request]), "it asks for the run's events from the start, once").toStrictEqual([["ListRunEvents", { runId: "run_1" }]]);
  expect(query("[data-attempt]").textContent).toMatch(/No steps ran\./);
  expect(document.body.textContent).not.toMatch(/Loading steps/);
});

test("pr_ready stands out as Needs you, shows Run again and Cancel, and active jobs offer Cancel only", { timeout: 30000 }, async () => {
  const page = await staticPage();
  const mergeSteps = [ok(StepState.SUCCEEDED, "merge-gate", 12000), ok(StepState.SUCCEEDED, "merge", 1000)];
  const succeeded = (steps: api.StepResult[]) => run({ id: "run_1", state: RunState.SUCCEEDED, startedAt: now, endedAt: now, steps });

  const queued = page(detail({ state: JobState.QUEUED }, { runs: [run({ id: "run_1", state: RunState.QUEUED })] }));
  expect(queued).toMatch(/>Cancel job<\/button>/);
  expect(queued).not.toMatch(/>Run again<\/button>/);
  expect(queued).not.toMatch(/>Delete job<\/button>/);

  const running = page(detail({ state: JobState.RUNNING }, { runs: [run({ id: "run_1", state: RunState.RUNNING, startedAt: now })] }));
  expect(running).toMatch(/>Cancel job<\/button>/);
  expect(running).not.toMatch(/>Run again<\/button>/);
  expect(running).not.toMatch(/>Delete job<\/button>/);

  const needsYouDetail = detail({ state: JobState.PR_READY, pullRequest: pullRequest(12) }, {
    steps: pipelineOf("merge-gate", "merge"),
    runs: [run({ id: "run_1", state: RunState.SUCCEEDED, startedAt: now, endedAt: now, report: { summary: "Left open: merge gate requires human review." }, steps: mergeSteps })],
  });
  const needsYou = page(needsYouDetail, api.UserRole.ADMIN);
  expect(needsYou).toMatch(/data-slot="status-badge"[^>]*data-andon="attention"[^>]*><svg[^>]*lucide-hand[^>]*>.*?<\/svg>Needs you<\/span>/);
  expect(needsYou).toMatch(/data-state="held"[^>]*>.*merge.*Held/);
  expect(needsYou).toMatch(/<dt[^>]*>Pull request<\/dt><dd[^>]*><a data-slot="badge" href="https:\/\/github.com\/owner\/repo\/pull\/12"[^>]*aria-label="Pull request #12, open">.*?<\/a><span[^>]*><time/);
  expect(needsYou).toMatch(/>Run again<\/button>/);
  expect(needsYou).toMatch(/>Cancel job<\/button>/);
  expect(needsYou).toMatch(/>Delete job<\/button>/);

  const needsYouMember = page(needsYouDetail, api.UserRole.MEMBER);
  expect(needsYouMember).toMatch(/>Run again<\/button>/);
  expect(needsYouMember).toMatch(/>Cancel job<\/button>/);
  expect(needsYouMember).not.toMatch(/>Delete job<\/button>/);

  const needsYouViewer = page(needsYouDetail, api.UserRole.VIEWER);
  expect(needsYouViewer).not.toMatch(/>Run again<\/button>/);
  expect(needsYouViewer).not.toMatch(/>Cancel job<\/button>/);
  expect(needsYouViewer).not.toMatch(/>Delete job<\/button>/);

  const heldByMergeGate = page(detail({
    state: JobState.PR_READY,
    pullRequest: pullRequest(13),
    mergeGate: { decision: MergeDecision.HUMAN_REVIEW, risk: MergeRisk.HIGH, reason: "merge gate requires human review" },
  }, { steps: pipelineOf("merge-gate", "merge"), runs: [succeeded(mergeSteps)] }));
  expect(heldByMergeGate).toMatch(/data-slot="status-badge"[^>]*data-andon="attention"[^>]*><svg[^>]*lucide-hand[^>]*>.*?<\/svg>Needs you<\/span>/);
  expect(heldByMergeGate).toMatch(/data-state="held"[^>]*>.*merge.*Held/);
  expect(heldByMergeGate).toMatch(/>Run again<\/button>/);
  expect(heldByMergeGate).toMatch(/>Cancel job<\/button>/);
  expect(heldByMergeGate).toMatch(/>Delete job<\/button>/);

  const waitingForCI = page(detail({ state: JobState.PR_READY, pullRequest: pullRequest(14, { waitsForChecks: true }) }, { steps: pipelineOf("merge-gate", "merge"), runs: [succeeded(mergeSteps)] }));
  expect(waitingForCI).toMatch(/data-slot="status-badge"[^>]*data-andon="running"[^>]*><svg[^>]*animate-spin-running[^>]*>.*?<\/svg>Waiting for CI<\/span>/);
  expect(waitingForCI, "auto-merging PR waiting on CI must not mark merge Held").not.toMatch(/data-state="held"/);
  expect(waitingForCI).not.toMatch(/Needs you/);
  expect(waitingForCI).toMatch(/>Cancel job<\/button>/);
  expect(waitingForCI).not.toMatch(/>Run again<\/button>/);
  expect(waitingForCI).not.toMatch(/>Delete job<\/button>/);

  const ended: Record<string, [JobState, RunState]> = { done: [JobState.DONE, RunState.SUCCEEDED], failed: [JobState.FAILED, RunState.FAILED], cancelled: [JobState.CANCELLED, RunState.CANCELLED] };
  for (const [name, [jobState, runState]] of Object.entries(ended)) {
    const endedDetail = detail({ state: jobState }, {
      steps: pipelineOf("merge"),
      runs: [run({ id: "run_1", state: runState, startedAt: now, endedAt: now, steps: [ok(StepState.SUCCEEDED, "merge", 1000)] })],
    });
    const asAdmin = page(endedDetail, api.UserRole.ADMIN);
    expect(asAdmin, `${name} admin shows Run again`).toMatch(/>Run again<\/button>/);
    expect(asAdmin, `${name} admin hides Cancel`).not.toMatch(/>Cancel job<\/button>/);
    expect(asAdmin, `${name} admin shows Delete`).toMatch(/>Delete job<\/button>/);

    const asMember = page(endedDetail, api.UserRole.MEMBER);
    expect(asMember, `${name} member shows Run again`).toMatch(/>Run again<\/button>/);
    expect(asMember, `${name} member hides Cancel`).not.toMatch(/>Cancel job<\/button>/);
    expect(asMember, `${name} member hides Delete`).not.toMatch(/>Delete job<\/button>/);

    const asViewer = page(endedDetail, api.UserRole.VIEWER);
    expect(asViewer, `${name} viewer hides Run again`).not.toMatch(/>Run again<\/button>/);
    expect(asViewer, `${name} viewer hides Cancel`).not.toMatch(/>Cancel job<\/button>/);
    expect(asViewer, `${name} viewer hides Delete`).not.toMatch(/>Delete job<\/button>/);
  }

  const done = page(detail({ state: JobState.DONE }, { steps: pipelineOf("merge"), runs: [succeeded([ok(StepState.SUCCEEDED, "merge", 1000)])] }));
  expect(done).toMatch(/data-slot="status-badge"[^>]*data-andon="done"[^>]*><svg[^>]*lucide-check[^>]*>.*?<\/svg>Done<\/span>/);
  expect(done).not.toMatch(/data-state="held"/);
});

test("Cancel job asks in place, Escape backs out, and confirming cancels the job through CancelJob and refreshes, or shows an error", { timeout: 30000 }, async context => {
  let failCancel = false;
  const server = serve(({ procedure }) => {
    if (procedure !== "CancelJob") return undefined;
    return failCancel ? connectFailure("failed_precondition", "job has already ended") : connectReply({});
  });
  const { dom, mod, render, click } = await mount(context, { fetch: server.fetch });
  let refreshed = 0;
  const view = detail({ state: JobState.RUNNING }, { runs: [run({ id: "run_1", state: RunState.RUNNING, startedAt: now })] });
  await render(React.createElement(mod.JobView, { detail: view, onChange: () => { refreshed++; } }));

  const questionSelector = '[data-job-actions] [role="group"][aria-label="Cancel this job?"]';
  const question = () => document.querySelector(questionSelector);

  expect(button("[data-job-actions]", "Cancel job"), "expected a Cancel job button").toBeTruthy();
  await click(button("[data-job-actions]", "Cancel job"));
  expect(question(), "Cancel job asks in place first").toBeTruthy();
  expect(query(questionSelector).textContent).toMatch(/Its runner stops the work/);
  expect(document.activeElement?.textContent, "focus moves to the way back").toBe("Keep");
  expect(server.of("CancelJob").length, "nothing is cancelled before the confirmation").toBe(0);

  await act(async () => query(questionSelector).dispatchEvent(new dom.window.KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
  expect(question(), "Escape backs out").toBe(null);
  expect(document.activeElement, "focus returns to Cancel job").toBe(button("[data-job-actions]", "Cancel job"));
  expect(server.of("CancelJob").length).toBe(0);

  await click(button("[data-job-actions]", "Cancel job"));
  await click(button('[role="group"]', "Cancel job"));
  expect(server.of("CancelJob").map(call => [call.method, call.request])).toStrictEqual([["POST", { jobId: "t_1" }]]);
  expect(refreshed).toBe(1);

  failCancel = true;
  await click(button("[data-job-actions]", "Cancel job"));
  await click(button('[role="group"]', "Cancel job"));
  expect(query('[data-job-actions] [role="alert"]').textContent, "the server's words, without the code in front").toMatch(/^job has already ended$/);
  expect(question(), "a failed cancel puts the button back").toBe(null);
  expect(document.activeElement, "and focus with it").toBe(button("[data-job-actions]", "Cancel job"));
  expect(refreshed).toBe(1);
});

test("JobPage stops polling on terminal jobs and restarts polling on Run again", { timeout: 30000 }, async context => {
  const replies = [
    detail({ state: JobState.RUNNING }, { runs: [run({ id: "run_1", state: RunState.RUNNING, startedAt: now })] }),
    detail({ state: JobState.DONE, pullRequest: pullRequest(12, { state: PullRequestState.MERGED }) }, { runs: [run({ id: "run_1", state: RunState.SUCCEEDED, startedAt: now, endedAt: now })] }),
    detail({ state: JobState.RUNNING }, { runs: [run({ id: "run_1", state: RunState.SUCCEEDED, startedAt: now, endedAt: now }), run({ id: "run_2", state: RunState.QUEUED })] }),
  ];
  let next = 0;
  const server = serve(({ procedure }) => {
    if (procedure === "GetJob") return reply(api.GetJobResponseSchema, replies[Math.min(next++, replies.length - 1)]);
    if (procedure === "RerunJob") return connectReply({});
    return undefined;
  });
  const { dom, mod, render, click } = await mount(context, { fetch: server.fetch });
  const scheduled = new Map();
  let nextTimerID = 1;
  dom.window.setTimeout = (fn, delay) => {
    const id = nextTimerID++;
    scheduled.set(id, { fn, delay });
    return id;
  };
  dom.window.clearTimeout = id => { scheduled.delete(id); };

  await render(React.createElement(mod.JobPage, { jobID: "t_1" }));
  const loads = () => server.of("GetJob").map(call => call.request);

  expect(loads(), "the page asks for the job by its ID").toStrictEqual([{ jobId: "t_1" }]);
  expect(server.of("GetJob")[0].method, "reading a job is a GET").toBe("GET");
  const pollTimers = () => [...scheduled.entries()].filter(([, entry]) => entry.delay === 2000);
  expect(pollTimers().length >= 1, "active job should schedule a 2s poll timer").toBeTruthy();

  // Fire scheduled 2s timers; the job transitions to a terminal done+merged state.
  for (const [id, entry] of pollTimers()) {
    scheduled.delete(id);
    await act(async () => { await entry.fn(); });
  }
  expect(loads().length).toBe(2);
  expect(pollTimers().length, "terminal job must stop scheduling 2s poll timers").toBe(0);

  // Clicking Run again restarts polling.
  const rerunButton = queryAll("[data-job-actions] button").find(element => element.textContent?.includes("Run again"));
  expect(rerunButton, "expected Run again button on terminal job").toBeTruthy();
  await click(rerunButton);
  expect(server.of("RerunJob").map(call => call.request)).toStrictEqual([{ jobId: "t_1" }]);
  expect(loads().length).toBe(3);
  expect(pollTimers().length >= 1, "clicking Run again must restart 2s polling").toBeTruthy();
});

test("JobPage aborts the read of a job it leaves, and says what went wrong with a read that failed", { timeout: 30000 }, async context => {
  let failing = true;
  const server = serve(({ procedure }) => {
    if (procedure !== "GetJob") return undefined;
    return failing ? connectFailure("not_found", "job not found") : reply(api.GetJobResponseSchema, detail({ state: JobState.DONE }));
  });
  const { mod, render, wait } = await mount(context, { fetch: server.fetch });
  await render(React.createElement(mod.JobPage, { jobID: "t_gone" }));
  await wait(() => document.querySelector("[data-slot=error-banner]"));
  expect(query("[data-slot=error-banner]").textContent).toMatch(/job not found/);
  expect(query("[data-slot=error-banner]").textContent, "the code is not part of what a person reads").not.toMatch(/\[not_found\]/);
  expect(server.of("GetJob")[0].signal, "the read can be aborted").toBeTruthy();
  failing = false;
  await render(React.createElement(mod.JobPage, { key: "t_1", jobID: "t_1" }));
  await wait(() => document.querySelector("[data-job-head]"));
  expect(document.querySelector("[data-job-head]"), "the page shows the job it was given").toBeTruthy();
  expect(server.of("GetJob")[0].signal?.aborted, "leaving a job aborts its read").toBe(true);
});

test("pollJob stops only on terminal states with no active run and no open or waiting pull request", { timeout: 30000 }, async () => {
  const { pollJob } = await loadPage();
  const runStates: Partial<Record<JobState, RunState>> = { [JobState.DONE]: RunState.SUCCEEDED, [JobState.FAILED]: RunState.FAILED, [JobState.CANCELLED]: RunState.CANCELLED };
  const ended = (state: JobState, extra: Parameters<typeof job>[0] = {}) => detail({ state, ...extra }, { runs: [run({ id: "run_1", state: runStates[state], endedAt: now })] });

  expect(pollJob(null)).toBe(true);
  expect(pollJob(detail({ state: JobState.RUNNING }))).toBe(true);
  expect(pollJob(detail({ state: JobState.WAITING, gate: { step: "approve-spec", message: "Build this spec?" } }, { runs: [run({ id: "run_1", state: RunState.WAITING, endedAt: now })] }))).toBe(true);
  expect(pollJob(detail({ state: JobState.PR_READY, pullRequest: pullRequest(1) }))).toBe(true);
  expect(pollJob(detail({ state: JobState.PR_READY, pullRequest: pullRequest(1, { waitsForChecks: true }) }))).toBe(true);
  expect(pollJob(ended(JobState.DONE))).toBe(false);
  expect(pollJob(ended(JobState.DONE, { pullRequest: pullRequest(1, { state: PullRequestState.MERGED }) }))).toBe(false);
  expect(pollJob(ended(JobState.FAILED))).toBe(false);
  expect(pollJob(ended(JobState.CANCELLED))).toBe(false);
  expect(pollJob(detail({ state: JobState.CANCELLED }, { runs: [run({ id: "run_1", state: RunState.CANCELLED })] }))).toBe(true);
  expect(pollJob(detail({ state: JobState.CANCELLED }, { runs: [run({ id: "run_1", state: RunState.RUNNING })] }))).toBe(true);
  expect(pollJob(ended(JobState.FAILED, { pullRequest: pullRequest(1) }))).toBe(true);
  expect(pollJob(ended(JobState.DONE, { pullRequest: pullRequest(1, { state: PullRequestState.MERGED, waitsForChecks: true }) }))).toBe(true);
});

test("JobView shows the Merge gate panel for low, medium, and high verdicts and omits it when absent", { timeout: 30000 }, async () => {
  const { JobView } = await loadPage();
  const page = (overrides: Parameters<typeof job>[0]) => renderToStaticMarkup(React.createElement(JobView, {
    detail: detail({ state: JobState.PR_READY, pullRequest: pullRequest(42), ...overrides }, { runs: [run({ id: "run_1", state: RunState.SUCCEEDED, startedAt: now, endedAt: now })] }),
  }));

  const approvedLow = page({
    state: JobState.DONE,
    pullRequest: pullRequest(42, { state: PullRequestState.MERGED }),
    mergeGate: { decision: MergeDecision.APPROVE, risk: MergeRisk.LOW, reason: "Low-risk UI copy fix covered by unit tests." },
  });
  expect(approvedLow).toMatch(/<section data-slot="panel" aria-labelledby="[^"]+" class="[^"]*" data-merge-gate="true" data-decision="approve" data-risk="low">/);
  expect(approvedLow).toMatch(/<h2 id="[^"]+" class="[^"]*">Merge gate<\/h2>/);
  expect(approvedLow).toMatch(/data-andon="done" data-merge-decision="true"><svg[^>]*lucide-shield-check[^>]*>.*?<\/svg>Approved<\/span>/);
  expect(approvedLow).toMatch(/data-slot="badge" class="[^"]*\brisk-badge" data-risk="low"[^>]*>Low<\/span>/);
  expect(approvedLow).toMatch(/Low-risk UI copy fix covered by unit tests\./);
  expect(approvedLow.indexOf("data-merge-gate") < approvedLow.indexOf("Attempt 1"), "merge gate panel sits before attempts").toBeTruthy();

  const mediumRisk = page({ mergeGate: { decision: MergeDecision.APPROVE, risk: MergeRisk.MEDIUM, reason: "Changes API response schema." } });
  expect(mediumRisk).toMatch(/data-merge-gate="true" data-decision="approve" data-risk="medium"/);
  expect(mediumRisk).toMatch(/<\/svg>Approved<\/span>/);
  expect(mediumRisk).toMatch(/data-slot="badge" class="[^"]*\brisk-badge" data-risk="medium"[^>]*>Medium<\/span>/);
  expect(mediumRisk).toMatch(/Changes API response schema\./);

  const highRisk = page({ mergeGate: { decision: MergeDecision.HUMAN_REVIEW, risk: MergeRisk.HIGH, reason: "Alters authentication token handling and session cookies." } });
  expect(highRisk).toMatch(/data-merge-gate="true" data-decision="human_review" data-risk="high"/);
  expect(highRisk).toMatch(/data-andon="attention" data-merge-decision="true"><svg[^>]*lucide-shield-alert[^>]*>.*?<\/svg>Human review<\/span>/);
  expect(highRisk).toMatch(/<span data-slot="status-badge"[^>]*\brisk-badge" data-andon="attention" data-risk="high"[^>]*><svg[^>]*lucide-hand[^>]*>.*?<\/svg>High<\/span>/);
  expect(highRisk).toMatch(/Alters authentication token handling and session cookies\./);

  const reasonOnly = page({ mergeGate: { reason: "Held for manual verification." } });
  expect(reasonOnly).toMatch(/data-merge-gate="true"/);
  expect(reasonOnly).toMatch(/Held for manual verification\./);
  expect(reasonOnly).not.toMatch(/\brisk-badge\b/);
  expect(reasonOnly).not.toMatch(/data-merge-decision/);

  const absent = page({});
  expect(absent, "panel is omitted when no merge-gate fields exist").not.toMatch(/data-merge-gate/);
  expect(absent).not.toMatch(/\brisk-badge\b/);
});

test("failed jobs past checkout with a checkpoint show Retry from <step> alongside Run again", { timeout: 30000 }, async () => {
  const { JobView, resumableStep } = await loadPage();
  const page = (view: api.GetJobResponse) => renderToStaticMarkup(React.createElement(JobView, { detail: view }));
  const planned = pipelineOf("checkout", "implement", "review", "publish");

  const failedAtReview = page(detail({ state: JobState.FAILED }, {
    steps: planned,
    runs: [run({
      id: "run_1",
      state: RunState.FAILED,
      failedStep: "review",
      hasCheckpoint: true,
      startedAt: now,
      endedAt: now,
      steps: [
        ok(StepState.SUCCEEDED, "checkout"),
        ok(StepState.SUCCEEDED, "implement"),
        ok(StepState.FAILED, "review", undefined, { error: "exit 1" }),
        ok(StepState.SKIPPED, "publish"),
      ],
    })],
  }));
  expect(failedAtReview).toMatch(/>Retry from review<\/button>/);
  expect(failedAtReview).toMatch(/>Run again<\/button>/);

  // Checkout failure or missing checkpoint must not show Retry from <step>.
  const failedAtCheckout = page(detail({ state: JobState.FAILED }, {
    steps: planned,
    runs: [run({ id: "run_1", state: RunState.FAILED, failedStep: "checkout", hasCheckpoint: true, startedAt: now, endedAt: now })],
  }));
  expect(failedAtCheckout).not.toMatch(/Retry from/);
  expect(failedAtCheckout).toMatch(/>Run again<\/button>/);

  const noCheckpoint = page(detail({ state: JobState.FAILED }, {
    steps: planned,
    runs: [run({ id: "run_1", state: RunState.FAILED, failedStep: "review", hasCheckpoint: false, startedAt: now, endedAt: now })],
  }));
  expect(noCheckpoint).not.toMatch(/Retry from/);
  expect(noCheckpoint).toMatch(/>Run again<\/button>/);

  // Non-failed jobs never offer Retry from <step>.
  expect(resumableStep("done", run({ failedStep: "review", hasCheckpoint: true }), planned)).toBe("");
  expect(resumableStep("failed", run({ failedStep: "publish", hasCheckpoint: true }), planned)).toBe("publish");
  const unnamed = run({ hasCheckpoint: true, steps: [ok(StepState.SUCCEEDED, "checkout"), ok(StepState.SUCCEEDED, "implement"), ok(StepState.TIMED_OUT, "review")] });
  expect(resumableStep("failed", unnamed, []), "with no failed step named, the first that failed or timed out is the one").toBe("review");
});

test("clicking Retry from <step> asks RerunJob from that step and refreshes", { timeout: 30000 }, async context => {
  const server = serve(({ procedure }) => procedure === "RerunJob" ? connectReply({}) : undefined);
  const { mod, render, click } = await mount(context, { fetch: server.fetch });
  let refreshed = 0;
  const view = detail({ state: JobState.FAILED }, {
    steps: pipelineOf("checkout", "implement", "review"),
    runs: [run({ id: "run_1", state: RunState.FAILED, failedStep: "review", hasCheckpoint: true, startedAt: now, endedAt: now })],
  });
  await render(React.createElement(mod.JobView, { detail: view, onChange: () => { refreshed++; } }));

  const retryButton = queryAll("[data-job-actions] button").find(element => element.textContent?.includes("Retry from review"));
  expect(retryButton, "expected Retry from review button").toBeTruthy();
  await click(retryButton);
  expect(server.of("RerunJob").map(call => [call.method, call.request])).toStrictEqual([["POST", { jobId: "t_1", fromStep: "review" }]]);
  expect(refreshed).toBe(1);

  const fullButton = queryAll("[data-job-actions] button").find(element => element.textContent?.includes("Run again"));
  expect(fullButton, "expected Run again button").toBeTruthy();
  await click(fullButton);
  expect(server.of("RerunJob")[1].request, "Run again names no step").toStrictEqual({ jobId: "t_1" });
  expect(refreshed).toBe(2);
});

test("JobView displays non-empty job inputs under job facts and omits empty ones", { timeout: 30000 }, async () => {
  const { JobView } = await loadPage();
  const page = (inputs?: Record<string, string>) => renderToStaticMarkup(React.createElement(JobView, {
    detail: detail({ state: JobState.DONE, inputs }, { runs: [run({ id: "run_1", state: RunState.SUCCEEDED, startedAt: now, endedAt: now })] }),
  }));

  const withInputs = page({ region: "us-east-1", environment: "staging", notes: "", repo: "owner/repo" });
  expect(withInputs).toMatch(/<dt[^>]*>Inputs<\/dt>/);
  expect(withInputs).toMatch(/<code[^>]*>environment<\/code><span>staging<\/span>/);
  expect(withInputs).toMatch(/<code[^>]*>region<\/code><span>us-east-1<\/span>/);
  expect(withInputs, "empty input value is omitted").not.toMatch(/<code[^>]*>notes<\/code>/);
  expect(withInputs, "built-in repo is omitted from Inputs").not.toMatch(/<code[^>]*>repo<\/code>/);

  const onlyEmpty = page({ notes: "" });
  expect(onlyEmpty).not.toMatch(/<dt[^>]*>Inputs<\/dt>/);

  const absent = page(undefined);
  expect(absent).not.toMatch(/<dt[^>]*>Inputs<\/dt>/);
});

test("admin Delete job asks in place, then calls DeleteJob and navigates to #/jobs, or shows an error", { timeout: 30000 }, async context => {
  let failDelete = false;
  const server = serve(({ procedure }) => {
    if (procedure !== "DeleteJob") return undefined;
    return failDelete ? connectFailure("failed_precondition", "the job is still running") : connectReply({});
  });
  const { mod, render, click } = await mount(context, { fetch: server.fetch });
  const view = detail({ state: JobState.PR_READY, pullRequest: pullRequest(12) }, { runs: [run({ id: "run_1", state: RunState.SUCCEEDED, startedAt: now, endedAt: now })] });
  await render(React.createElement(mod.JobView, { detail: view, role: api.UserRole.ADMIN }));

  const question = '[data-job-actions] [role="group"][aria-label="Delete this job?"]';
  const deleteButton = () => queryAll("[data-job-actions] > button").find(element => element.textContent?.trim() === "Delete job");
  const confirmButton = () => queryAll(`${question} button`).find(element => element.textContent?.trim() === "Delete job");
  const cancelConfirmButton = () => queryAll(`${question} button`).find(element => element.textContent?.trim() === "Keep");

  expect(deleteButton(), "expected Delete button for admin on needs_you job").toBeTruthy();
  expect(confirmButton(), "confirmation is hidden until Delete is clicked").toBe(undefined);

  // Step 1: clicking Delete opens inline confirmation without deleting yet.
  await click(deleteButton());
  expect(confirmButton(), "expected the Delete job confirmation").toBeTruthy();
  expect(cancelConfirmButton(), "expected Keep to back out").toBeTruthy();
  expect(query(question).textContent).toMatch(/Its attempts, logs and history go for good/);
  expect(server.of("DeleteJob").length).toBe(0);

  // Dismissing confirmation hides Confirm delete without deleting.
  await click(cancelConfirmButton());
  expect(deleteButton(), "expected Delete button back after Cancel").toBeTruthy();
  expect(confirmButton()).toBe(undefined);
  expect(server.of("DeleteJob").length).toBe(0);

  // A failed delete shows alert and keeps the user on the job page.
  failDelete = true;
  await click(deleteButton());
  await click(confirmButton());
  expect(query('[data-job-actions] [role="alert"]').textContent).toMatch(/the job is still running/);
  expect(window.location.hash).toBe("#/jobs/t_1");

  // Confirmed delete succeeds and navigates back to #/jobs.
  failDelete = false;
  await click(deleteButton());
  await click(confirmButton());
  expect(server.of("DeleteJob").map(call => [call.method, call.request])).toStrictEqual([["POST", { jobId: "t_1" }], ["POST", { jobId: "t_1" }]]);
  expect(window.location.hash).toBe("#/jobs");
});

test("waiting job renders Gate panel with escaped <pre> details, timing, waiting pipeline step, totals, and viewer hiding", { timeout: 30000 }, async () => {
  const { JobView, formatCountdown } = await loadPage();
  const page = (view: api.GetJobResponse, role = api.UserRole.ADMIN) => renderToStaticMarkup(React.createElement(JobView, { detail: view, role }));

  const baseNow = Date.parse("2026-11-28T12:00:00Z");
  expect(formatCountdown(api.at("2026-11-28T12:00:45Z"), baseNow)).toBe("45s");
  expect(formatCountdown(api.at("2026-11-28T12:05:30Z"), baseNow)).toBe("5m 30s");
  expect(formatCountdown(api.at("2026-11-28T14:15:00Z"), baseNow)).toBe("2h 15m");
  expect(formatCountdown(api.at("2026-11-30T15:00:00Z"), baseNow)).toBe("2d 3h");
  expect(formatCountdown(api.at("2026-11-28T11:59:59Z"), baseNow)).toBe("Timed out");
  expect(formatCountdown(undefined, baseNow)).toBe("");

  const future = new Date(Date.now() + 2 * 60 * 60 * 1000).toISOString();
  const view = detail({
    state: JobState.WAITING,
    gate: {
      step: "approve-spec",
      message: "Build this spec?",
      details: "# Spec\n<script>alert('xss')</script><img src=x onerror=alert(1)>",
      waitingSince: now,
      timeoutAt: future,
    },
  }, {
    figures: figures({ elapsed: 125_000, tokens: 42_000n, costUsd: 0.35 }), // 2m 5s, excluding wait time
    steps: pipelineOf("checkout", "spec", "approve-spec", "implement"),
    runs: [run({
      id: "run_1",
      state: RunState.WAITING,
      runner: "runner-1",
      startedAt: now,
      endedAt: now,
      steps: [
        ok(StepState.SUCCEEDED, "checkout", 5000),
        ok(StepState.SUCCEEDED, "spec", 120000, { tokens: 42000n, costUsd: 0.35 }),
        ok(StepState.WAITING, "approve-spec", undefined, { kind: StepKind.GATE }),
        ok(StepState.SKIPPED, "implement"),
      ],
    })],
  });

  const asAdmin = page(view, api.UserRole.ADMIN);
  expect(asAdmin).toMatch(/data-slot="status-badge"[^>]*data-andon="attention"><svg[^>]*lucide-hand[^>]*>.*?<\/svg>Needs approval<\/span>/);
  expect(asAdmin, "the gate is edged in the attention colour").toMatch(/<section data-gate="true" aria-labelledby="job-gate" class="[^"]*border-\(--status-attention\)/);
  expect(asAdmin).toMatch(/<h2 id="job-gate"[^>]*>Gate<\/h2>/);
  expect(asAdmin).toMatch(/<code data-slot="code" class="[^"]*" data-gate-step="true">approve-spec<\/code>/);
  expect(asAdmin).toMatch(/Build this spec\?/);
  expect(asAdmin).toMatch(/<pre data-slot="code-block" class="[^"]*" data-gate-details="true" tabindex="0" aria-label="Gate details"># Spec\n&lt;script&gt;alert\(&#x27;xss&#x27;\)&lt;\/script&gt;&lt;img src=x onerror=alert\(1\)&gt;<\/pre>/);
  expect(asAdmin, "gate details must never render raw HTML").not.toMatch(/<script>/);
  expect(asAdmin).toMatch(/Paused <time dateTime=/);
  expect(asAdmin).toMatch(/Times out in <time dateTime=/);
  expect(asAdmin).toMatch(/>Approve<\/button>/);
  expect(asAdmin).toMatch(/>Deny<\/button>/);
  expect(asAdmin).toMatch(/aria-label="Reason"/);
  expect(asAdmin).toMatch(/>Cancel job<\/button>/);
  expect(asAdmin).not.toMatch(/>Run again<\/button>/);
  expect(asAdmin).not.toMatch(/>Delete job<\/button>/);
  expect(asAdmin.indexOf("data-gate=") < asAdmin.indexOf("Attempt 1"), "Gate panel appears before attempts").toBeTruthy();
  expect(asAdmin.indexOf("data-gate=") < asAdmin.indexOf("data-job-facts"), "the gate comes straight under the title, before the facts").toBeTruthy();
  expect(asAdmin.indexOf("data-job-head") < asAdmin.indexOf("data-gate=")).toBeTruthy();

  // Waiting step shows cleanly in both Pipeline and Step list with "Waiting" (not "0s").
  expect(asAdmin).toMatch(/<li data-state="waiting"[^>]*>.*?data-pipeline-name="true"[^>]*>approve-spec<\/span><\/span><span data-pipeline-meta="true"[^>]*>Waiting<\/span>/);
  expect(asAdmin).toMatch(/<li data-step="approve-spec" data-state="waiting"[^>]*>.*?data-step-time="true"[^>]*>Waiting<\/span>/);

  // Combined elapsed time and spend from the job's figures appear in job facts.
  expect(asAdmin).toMatch(/<dt[^>]*>Run time<\/dt><dd[^>]*><span[^>]*>2m 5s<\/span><\/dd>/);
  expect(asAdmin).toMatch(/<dt[^>]*>Spend<\/dt><dd[^>]*><span>42k tokens · \$0\.35<\/span><\/dd>/);

  // Member sees Approve/Deny controls; viewer hides Approve/Deny controls and reason input.
  const asMember = page(view, api.UserRole.MEMBER);
  expect(asMember).toMatch(/>Approve<\/button>/);
  expect(asMember).toMatch(/>Deny<\/button>/);

  const asViewer = page(view, api.UserRole.VIEWER);
  expect(asViewer, "viewer still sees gate message and details").toMatch(/<section data-gate="true"/);
  expect(asViewer).toMatch(/Build this spec\?/);
  expect(asViewer, "viewer must not see Approve").not.toMatch(/>Approve<\/button>/);
  expect(asViewer, "viewer must not see Deny").not.toMatch(/>Deny<\/button>/);
  expect(asViewer, "viewer must not see reason input").not.toMatch(/aria-label="Reason"/);
  expect(asViewer, "viewer must not see Cancel").not.toMatch(/>Cancel job<\/button>/);
});

test("GatePanel submits Approve and Deny with optional reason and refreshes, or shows error", { timeout: 30000 }, async context => {
  let failNext = false;
  const server = serve(({ procedure }) => {
    if (procedure !== "ApproveGate" && procedure !== "DenyGate") return undefined;
    return failNext ? connectFailure("failed_precondition", "job is not waiting at a gate") : connectReply({});
  });
  const { dom, mod, render, click } = await mount(context, { fetch: server.fetch });
  let refreshed = 0;
  const view = detail({ state: JobState.WAITING, gate: { step: "approve-prod", message: "Promote to production?", details: "All smoke tests passed.", waitingSince: now } }, {
    runs: [run({ id: "run_1", state: RunState.WAITING, startedAt: now, endedAt: now, steps: [ok(StepState.WAITING, "approve-prod", undefined, { kind: StepKind.GATE })] })],
  });
  await render(React.createElement(mod.JobView, { detail: view, role: api.UserRole.MEMBER, onChange: () => { refreshed++; } }));

  const reasonInput = () => query<HTMLInputElement>('[data-gate] input[aria-label="Reason"]');
  const approveButton = () => button("[data-gate]", "Approve");
  const denyButton = () => button("[data-gate]", "Deny");
  const setReason = async (value: string) => {
    const input = reasonInput();
    const setter = Object.getOwnPropertyDescriptor(dom.window.HTMLInputElement.prototype, "value")?.set;
    if (!setter) throw new Error("no value setter");
    await act(async () => {
      setter.call(input, value);
      input.dispatchEvent(new dom.window.Event("input", { bubbles: true }));
    });
  };

  // Approve with a reason sends it and refreshes.
  await setReason("Looks good, ship it");
  await click(approveButton());
  expect(server.of("ApproveGate").map(call => [call.method, call.request])).toStrictEqual([["POST", { jobId: "t_1", reason: "Looks good, ship it" }]]);
  expect(refreshed).toBe(1);
  expect(reasonInput().value, "reason clears after successful decision").toBe("");

  // Deny with a reason sends it and refreshes.
  await setReason("Hold until after freeze");
  await click(denyButton());
  expect(server.of("DenyGate").map(call => [call.method, call.request])).toStrictEqual([["POST", { jobId: "t_1", reason: "Hold until after freeze" }]]);
  expect(refreshed).toBe(2);

  // Approve without a reason sends none.
  await click(approveButton());
  expect(server.of("ApproveGate")[1].request).toStrictEqual({ jobId: "t_1" });
  expect(refreshed).toBe(3);

  // Conflict error renders alert inside Gate panel.
  failNext = true;
  await click(denyButton());
  expect(query('[data-gate] [role="alert"]').textContent).toMatch(/^job is not waiting at a gate$/);
  expect(refreshed).toBe(3);
});

test("JobView renders parent job link and inline chained pipeline cards below the parent pipeline with child-aware polling", { timeout: 30000 }, async () => {
  const { JobView, pollJob } = await loadPage();
  const stamp = new Date().toISOString();
  const title = "Ship billing v2";

  const parentDetail = getJob({
    job: job({ id: "t_parent", title, repository: "owner/repo", pipeline: "feature", state: JobState.DONE, source: "linear", createdBy: "alice", createdAt: stamp, updatedAt: stamp }),
    steps: pipelineOf("checkout", "build"),
    runs: [run({
      id: "run_parent",
      state: RunState.SUCCEEDED,
      runner: "vm-main",
      startedAt: stamp,
      endedAt: stamp,
      steps: [ok(StepState.SUCCEEDED, "checkout", 2000), ok(StepState.SUCCEEDED, "build", 10000)],
    })],
    children: [
      child({
        id: "t_child_1",
        pipeline: "gpu-tests",
        state: JobState.RUNNING,
        title,
        runner: "vm-gpu-1",
        triggerOrigin: "run-gpu",
        steps: [{ name: "checkout", state: StepState.SUCCEEDED, duration: 3000 }, { name: "benchmark", state: StepState.RUNNING }],
      }),
      child({
        id: "t_child_2",
        pipeline: "deploy",
        state: JobState.WAITING,
        title,
        runner: "vm-deploy",
        triggerOrigin: "on_merge",
        gateStep: "approve-prod",
        gateMessage: "Promote to production?",
        steps: [{ name: "stage", state: StepState.SUCCEEDED, duration: 5000 }, { name: "approve-prod", state: StepState.WAITING }, { name: "prod", state: StepState.PENDING }],
      }),
      child({
        id: "t_child_3",
        pipeline: "smoke",
        state: JobState.DONE,
        title,
        runner: "vm-smoke",
        triggerOrigin: "start-smoke",
        summary: "All 42 smoke checks passed.",
        steps: [{ name: "smoke", state: StepState.SUCCEEDED, duration: 8000 }],
      }),
    ],
  });
  const parentHTML = renderToStaticMarkup(React.createElement(JobView, { detail: parentDetail }));
  expect(parentHTML).toMatch(/<dt[^>]*>Pipeline<\/dt><dd[^>]*><code[^>]*>feature<\/code><\/dd>/);
  expect(parentHTML).not.toMatch(/Parent job/);
  expect(parentHTML).toMatch(/<section data-slot="panel" aria-labelledby="[^"]+" class="[^"]*" data-chained="true">[\s\S]*?<h2 id="[^"]+"[^>]*>Chained pipelines<\/h2>/);
  expect(parentHTML.indexOf("Attempt 1") < parentHTML.indexOf("data-chained="), "chained pipelines appear connected below the parent pipeline").toBeTruthy();
  expect(parentHTML).toMatch(/href="#\/jobs\/t_child_1"/);
  expect(parentHTML).toMatch(/data-chained-pipeline="true">gpu-tests<\/span>/);
  expect(parentHTML).toMatch(/data-chained-job="t_child_1".*?data-andon="running"><svg[^>]*animate-spin-running[^>]*>.*?<\/svg>Running<\/span>/);
  expect(parentHTML).toMatch(/From <code[^>]*>run-gpu<\/code>/);
  expect(parentHTML).toMatch(/On vm-gpu-1/);
  expect(parentHTML).toMatch(/aria-label="gpu-tests pipeline"/);
  expect(parentHTML).toMatch(/data-pipeline-name="true"[^>]*>benchmark<\/span><\/span><span data-pipeline-meta="true"[^>]*>Running<\/span>/);

  expect(parentHTML).toMatch(/href="#\/jobs\/t_child_2"/);
  expect(parentHTML).toMatch(/data-chained-pipeline="true">deploy<\/span>/);
  expect(parentHTML).toMatch(/On merge/);
  expect(parentHTML).toMatch(/data-chained-job="t_child_2".*?data-andon="attention"><svg[^>]*lucide-hand[^>]*>.*?<\/svg>Needs approval<\/span>/);
  expect(parentHTML).toMatch(/Waiting at <code[^>]*>approve-prod<\/code>: Promote to production\?/);
  expect(parentHTML).toMatch(/>Review gate<\/a>/);
  expect(parentHTML, "no em or en dashes in copy").not.toMatch(/[—–]/);

  expect(parentHTML).toMatch(/href="#\/jobs\/t_child_3"/);
  expect(parentHTML).toMatch(/All 42 smoke checks passed\./);

  // pollJob keeps polling while any direct child is active (queued, running, waiting, waiting for checks)
  // and stops once all direct children finish (done, failed, cancelled, needs you).
  const withChild = (init: Friendly<typeof api.ChildJobSchema>) => getJob({ job: parentDetail.job, runs: parentDetail.runs, children: [child({ id: "t_c", pipeline: "deploy", title: "Child", ...init })] });
  const active = { queued: { state: JobState.QUEUED }, running: { state: JobState.RUNNING }, waiting: { state: JobState.WAITING }, waiting_for_ci: { state: JobState.PR_READY, waitsForChecks: true } };
  for (const [name, init] of Object.entries(active)) expect(pollJob(withChild(init)), `pollJob must keep polling while child is ${name}`).toBe(true);
  const finished = { done: JobState.DONE, failed: JobState.FAILED, cancelled: JobState.CANCELLED, needs_you: JobState.PR_READY };
  for (const [name, state] of Object.entries(finished)) expect(pollJob(withChild({ state })), `pollJob must stop when parent and child are finished (${name})`).toBe(false);

  // Child job shows Parent job link and Trigger source, and omits chained pipelines when it has no children.
  const childHTML = renderToStaticMarkup(React.createElement(JobView, {
    detail: getJob({ job: job({ id: "t_child_1", title, repository: "owner/repo", pipeline: "deploy", state: JobState.RUNNING, source: "trigger", parentId: "t_parent", createdBy: "trigger", createdAt: stamp, updatedAt: stamp }) }),
  }));
  expect(childHTML).toMatch(/<dt[^>]*>Parent job<\/dt><dd[^>]*><a data-slot="text-link" href="#\/jobs\/t_parent"[^>]*>t_parent<\/a><\/dd>/);
  expect(childHTML).toMatch(/data-source="trigger".*?<span>Trigger<\/span>/);
  expect(childHTML).not.toMatch(/data-chained=/);
});

// eventsOf answers ListRunEvents from a table of each run's events.
const eventsOf = (table: Record<string, api.RunEvent[]>) => ({ procedure, request }: Call) => procedure === "ListRunEvents" ? reply(api.ListRunEventsResponseSchema, runEvents({ events: table[String(request.runId)] ?? [] })) : undefined;

test("gate-resumed runs render as one unified pipeline with pre-gate logs, resolved gate, and collapsed restore", { timeout: 30000 }, async context => {
  const server = serve(eventsOf({
    run_1: [
      stepStarted("checkout", "2026-11-29T10:00:00Z"), processOutput("Cloned origin/main\n"),
      stepStarted("spec", "2026-11-29T10:00:04Z"), processOutput("Wrote design spec\n"),
    ],
    run_2: [
      stepStarted("checkout", "2026-11-29T10:20:00Z"), processOutput("Switched to a new branch 'jidoka/t_1'\n", "stderr"),
      stepStarted("implement", "2026-11-29T10:20:02Z"), processOutput("Implemented feature\n"),
    ],
  }));
  const { dom, mod, render, click, wait } = await mount(context, { fetch: server.fetch });

  const view = detail({ state: JobState.DONE, gate: { decision: GateDecision.APPROVED, decidedBy: "alice", reason: "Looks solid" } }, {
    history: [entry(1, HistoryKind.COMMENT, 'Approved gate "approve-spec": Looks solid', "alice", "2026-11-29T10:19:55Z")],
    steps: pipelineOf("checkout", "spec", "approve-spec", "implement"),
    runs: [
      run({
        id: "run_1",
        state: RunState.WAITING,
        runner: "vm-1",
        startedAt: "2026-11-29T10:00:00Z",
        endedAt: "2026-11-29T10:00:34Z",
        steps: [
          ok(StepState.SUCCEEDED, "checkout", 4000),
          ok(StepState.SUCCEEDED, "spec", 30000),
          ok(StepState.WAITING, "approve-spec", undefined, { kind: StepKind.GATE }),
          ok(StepState.SKIPPED, "implement"),
        ],
      }),
      run({
        id: "run_2",
        state: RunState.SUCCEEDED,
        runner: "vm-2",
        resumeFromStep: "implement",
        startedAt: "2026-11-29T10:20:00Z",
        endedAt: "2026-11-29T10:20:42Z",
        steps: [
          ok(StepState.SUCCEEDED, "checkout", 2000),
          ok(StepState.SKIPPED, "spec", undefined, { resumed: true }),
          ok(StepState.SKIPPED, "approve-spec", undefined, { kind: StepKind.GATE, resumed: true }),
          ok(StepState.SUCCEEDED, "implement", 40000),
        ],
      }),
    ],
  });

  await render(React.createElement(mod.JobView, { detail: view }));
  await wait(() => document.querySelector("[data-restore] summary"));
  expect(server.of("ListRunEvents").map(call => call.request.runId).sort(), "every run of the attempt has its events read").toStrictEqual(["run_1", "run_2"]);

  // Only one Attempt 1 section exists; no Attempt 2 and no stale Waiting status.
  const runSections = queryAll("section[data-attempt]");
  expect(runSections.length, "gate-resumed runs must stitch into one logical execution").toBe(1);
  expect(query("header h2", runSections[0]).textContent).toBe("Attempt 1");
  expect(query("header", runSections[0]).textContent).toMatch(/Succeeded on vm-2/);
  expect(runSections[0].textContent).not.toMatch(/Attempt 2|waiting on vm-1|Resumed/);

  // Pipeline and step rows show green pre-gate steps, Approved gate with approver/reason, and post-gate step.
  const stepRows = queryAll("ol[data-steps] > li[data-step]");
  expect(stepRows.map(li => [query("[data-step-name]", li).textContent, li.getAttribute("data-state"), query("[data-step-time]", li).textContent])).toStrictEqual([
      ["checkout", "succeeded", "4s"],
      ["spec", "succeeded", "30s"],
      ["approve-spec", "approved", "Approved"],
      ["implement", "succeeded", "40s"],
    ]);
  expect(query("[data-step-note]", stepRows[2]).textContent).toBe("by alice: Looks solid");

  // Pre-gate checkout and spec are collapsed initially and expand to show pre-gate logs (never resumed checkout).
  const checkoutBtn = query("button[aria-expanded]", stepRows[0]);
  expect(checkoutBtn.getAttribute("aria-expanded")).toBe("false");
  await click(checkoutBtn);
  expect(query("[data-log]", stepRows[0]).textContent).toMatch(/Cloned origin\/main/);

  await click(stepRows[1].querySelector("button[aria-expanded]"));
  expect(query("[data-log]", stepRows[1]).textContent).toMatch(/Wrote design spec/);

  // Behind-the-scenes workspace restore is tucked into a collapsed <details> under the approved gate.
  const restore = query<HTMLDetailsElement>("details[data-restore]", stepRows[2]);
  expect(restore, "expected collapsed workspace-restore detail under approved gate").toBeTruthy();
  expect(restore.open, "successful workspace restore must stay collapsed by default").toBe(false);
  expect(query("summary", restore).textContent).toMatch(/Workspace restored on vm-2/);
  await click(restore.querySelector("summary"));
  expect(restore.open).toBe(true);
  expect(query("[data-log]", restore).textContent).toMatch(/Switched to a new branch/);
  expect(dom.window.document.querySelector("[data-restore]")).toBeTruthy();
});

test("the bytes of a run's events are the text of its steps, decoded whole across events", { timeout: 30000 }, async context => {
  const bytes = new TextEncoder().encode("grüße ▸ Read go.mod\n");
  const server = serve(eventsOf({
    run_1: [
      stepStarted("test", now),
      processOutput(bytes.slice(0, 3)), // splits the ü
      processOutput(bytes.slice(3)),
      processOutput("a line on stderr\n", "stderr"),
    ],
  }));
  const { mod, render, wait } = await mount(context, { fetch: server.fetch });
  const view = detail({ state: JobState.FAILED }, {
    steps: pipelineOf("test"),
    runs: [run({ id: "run_1", state: RunState.FAILED, startedAt: now, endedAt: now, steps: [ok(StepState.FAILED, "test", 1000, { error: "exit status 1" })] })],
  });
  await render(React.createElement(mod.JobView, { detail: view }));
  await wait(() => document.querySelector("[data-log]"));
  expect(query('li[data-step="test"] [data-log]').textContent).toBe("grüße ▸ Read go.mod\na line on stderr\n");
});

test("failed workspace restore auto-expands, denied/timed-out gates resolve cleanly, and genuine retries stay separate", { timeout: 30000 }, async () => {
  const { JobView } = await loadPage();
  const page = (view: api.GetJobResponse) => renderToStaticMarkup(React.createElement(JobView, { detail: view }));
  const planned = pipelineOf("checkout", "spec", "approve-spec", "implement");
  const waitingRun = (steps: api.StepResult[]) => run({ id: "run_1", state: RunState.WAITING, runner: "vm-1", startedAt: now, endedAt: now, steps });

  // 1. Failed workspace restore auto-expands <details class="step-restore" open>.
  const restoreFailed = page(detail({ state: JobState.FAILED, gate: { decision: GateDecision.APPROVED, decidedBy: "alice" } }, {
    steps: planned,
    runs: [
      waitingRun([
        ok(StepState.SUCCEEDED, "checkout", 4000),
        ok(StepState.SUCCEEDED, "spec", 15000),
        ok(StepState.WAITING, "approve-spec", undefined, { kind: StepKind.GATE }),
        ok(StepState.SKIPPED, "implement"),
      ]),
      run({
        id: "run_2",
        state: RunState.FAILED,
        runner: "vm-2",
        resumeFromStep: "implement",
        startedAt: now,
        endedAt: now,
        steps: [
          ok(StepState.FAILED, "checkout", 1000, { error: "git fetch exited 128" }),
          ok(StepState.SKIPPED, "spec", undefined, { resumed: true }),
          ok(StepState.SKIPPED, "approve-spec", undefined, { kind: StepKind.GATE, resumed: true }),
          ok(StepState.SKIPPED, "implement"),
        ],
      }),
    ],
  }));
  expect(restoreFailed).not.toMatch(/Attempt 2/);
  expect(restoreFailed).toMatch(/<details data-slot="disclosure" open="" class="[^"]*" data-restore="true" data-state="failed">/);
  expect(restoreFailed).toMatch(/Workspace restore failed on vm-2/);
  expect(restoreFailed).toMatch(/git fetch exited 128/);

  // 2. Denied gate renders Denied (not stale Waiting).
  const denied = page(detail({ state: JobState.CANCELLED, gate: { decision: GateDecision.DENIED, decidedBy: "carol", reason: "Hold off" } }, {
    steps: planned,
    runs: [waitingRun([
      ok(StepState.SUCCEEDED, "checkout", 3000),
      ok(StepState.SUCCEEDED, "spec", 12000),
      ok(StepState.WAITING, "approve-spec", undefined, { kind: StepKind.GATE }),
      ok(StepState.SKIPPED, "implement"),
    ])],
  }));
  expect(denied).toMatch(/<li data-step="approve-spec" data-state="denied"[^>]*>.*by carol: Hold off.*Denied/);
  expect(denied).not.toMatch(/waiting on vm-1/);

  // 3. Timed-out gate renders Timed out (not stale Waiting).
  const timedOut = page(detail({ state: JobState.CANCELLED, gate: { decision: GateDecision.TIMED_OUT } }, {
    steps: planned,
    runs: [waitingRun([ok(StepState.SUCCEEDED, "checkout", 3000), ok(StepState.WAITING, "approve-spec", undefined, { kind: StepKind.GATE })])],
  }));
  expect(timedOut).toMatch(/<li data-step="approve-spec" data-state="timed_out"[^>]*>.*Timed out/);
  expect(timedOut).not.toMatch(/waiting on vm-1/);

  // 4. Genuine retry after failure (checkpoint retry) keeps Attempt 2 and Attempt 1 separate.
  const retryAfterFail = page(detail({ state: JobState.DONE }, {
    steps: planned,
    runs: [
      run({ id: "run_1", state: RunState.FAILED, runner: "vm-1", failedStep: "implement", startedAt: now, endedAt: now }),
      run({ id: "run_2", state: RunState.SUCCEEDED, runner: "vm-2", resumeFromStep: "implement", startedAt: now, endedAt: now }),
    ],
  }));
  expect(retryAfterFail).toMatch(/<h2 id="attempt-2"[^>]*>Attempt 2<\/h2>/);
  expect(retryAfterFail).toMatch(/Resumed from <code[^>]*>implement<\/code>/);
  expect(retryAfterFail).toMatch(/<h2 id="attempt-1"[^>]*>Attempt 1<\/h2>/);

  // 5. Manual rerun / PR Steward requeue keeps Attempt 2 and Attempt 1 separate.
  const manualRerun = page(detail({ state: JobState.RUNNING }, {
    steps: planned,
    runs: [
      run({ id: "run_1", state: RunState.SUCCEEDED, runner: "vm-1", startedAt: now, endedAt: now }),
      run({ id: "run_2", state: RunState.RUNNING, runner: "vm-2", startedAt: now }),
    ],
  }));
  expect(manualRerun).toMatch(/<h2 id="attempt-2"[^>]*>Attempt 2<\/h2>/);
  expect(manualRerun).toMatch(/<h2 id="attempt-1"[^>]*>Attempt 1<\/h2>/);
});

test("JobPage handles SignedOutError in useRunsEvents, RunAgain, and CancelJob and drops unused useRunEvents", { timeout: 30000 }, async context => {
  let mode = "events-401";
  const server = serve(({ procedure }) => {
    if (procedure === "ListRunEvents") return mode === "events-401" ? connectFailure("unauthenticated", "unauthorized") : undefined;
    if (procedure === "RerunJob" || procedure === "CancelJob" || procedure === "GetRunPatch") return connectFailure("unauthenticated", "unauthorized");
    return undefined;
  });
  const { mod, render, click, wait } = await mount(context, { fetch: server.fetch });
  expect("useRunEvents" in mod, "unused useRunEvents helper should be removed").toBe(false);
  const { JobView } = mod;

  // 1. 401 while polling run events calls onSignedOut and does not render a stale error banner.
  let signedOutCalls = 0;
  const onSignedOut = () => { signedOutCalls += 1; };
  const activeDetail = detail({ state: JobState.RUNNING }, { runs: [run({ id: "run_live", state: RunState.RUNNING, runner: "vm-1", startedAt: now })] });
  await render(React.createElement(JobView, { detail: activeDetail, onSignedOut }));
  await wait(() => signedOutCalls >= 1);
  expect(signedOutCalls, "useRunsEvents must invoke onSignedOut on 401").toBe(1);
  expect(document.querySelector("[data-attempt] [data-slot=error-banner]"), "401 should sign out cleanly instead of showing a run error banner").toBe(null);
  expect(server.of("ListRunEvents").length).toBe(1);

  // 2. 401 on CancelJob calls onSignedOut.
  mode = "ok-events";
  await render(React.createElement(JobView, { key: "cancel-401", detail: activeDetail, onSignedOut }));
  const cancelBtn = queryAll("button").find(element => element.textContent?.trim() === "Cancel job");
  expect(cancelBtn).toBeTruthy();
  await click(cancelBtn);
  await click(button('[role="group"]', "Cancel job"));
  await wait(() => signedOutCalls >= 2);
  expect(signedOutCalls, "CancelJob must invoke onSignedOut on 401").toBe(2);
  expect(document.querySelector("[data-job-actions] [role=alert]"), "and shows no error").toBe(null);

  // 3. 401 on RunAgain calls onSignedOut.
  const finishedDetail = detail({ state: JobState.FAILED }, { runs: [run({ id: "run_done", state: RunState.FAILED, runner: "vm-1", startedAt: now, endedAt: now })] });
  await render(React.createElement(JobView, { key: "rerun-401", detail: finishedDetail, onSignedOut }));
  const rerunBtn = queryAll("button").find(element => element.textContent?.trim() === "Run again");
  expect(rerunBtn).toBeTruthy();
  await click(rerunBtn);
  await wait(() => signedOutCalls >= 3);
  expect(signedOutCalls, "RunAgain must invoke onSignedOut on 401").toBe(3);

  // 4. 401 on the patch download calls onSignedOut.
  const patchDetail = detail({ state: JobState.FAILED }, { runs: [run({ id: "run_patch", state: RunState.FAILED, hasPatch: true, startedAt: now, endedAt: now })] });
  await render(React.createElement(JobView, { key: "patch-401", detail: patchDetail, onSignedOut }));
  await click(button("[data-attempt-patch]", "Download the change as a patch"));
  await wait(() => signedOutCalls >= 4);
  expect(signedOutCalls, "the patch download must invoke onSignedOut on 401").toBe(4);
});

test("the patch of a run that could not push is saved as a file from GetRunPatch, and a failure says why", { timeout: 30000 }, async context => {
  const text = "From 1a2b3c Mon Sep 17 00:00:00 2001\nSubject: [PATCH] Use Postgres\n";
  let missing = false;
  const server = serve(({ procedure }) => {
    if (procedure !== "GetRunPatch") return undefined;
    return missing
      ? connectFailure("not_found", "run run_1 has no patch")
      : reply(api.GetRunPatchResponseSchema, runPatch({ patch: new TextEncoder().encode(text), fileName: "jidoka-t_1-run_1.patch" }));
  });
  const { dom, mod, render, click, wait } = await mount(context, { fetch: server.fetch });

  const page = (view: api.GetJobResponse) => renderToStaticMarkup(React.createElement(mod.JobView, { detail: view }));
  const failed = (hasPatch: boolean) => detail({ state: JobState.FAILED }, { runs: [run({ id: "run_1", state: RunState.FAILED, hasPatch, startedAt: now, endedAt: now })] });
  expect(page(failed(true))).toMatch(/<button[^>]*>.*Download the change as a patch<\/button>/);
  expect(page(failed(true))).toMatch(/Apply it with <code[^>]*>git am<\/code>/);
  expect(page(failed(false)), "a run with no patch offers none").not.toMatch(/data-attempt-patch/);
  expect(page(failed(true)), "the patch is no link to a REST route").not.toMatch(/href="\/api\/v1\/runs/);

  const saved: { download: string; href: string; connected: boolean }[] = [];
  const objectURL = URL.createObjectURL;
  const revokeObjectURL = URL.revokeObjectURL;
  const blobs: Blob[] = [];
  URL.createObjectURL = (blob: Blob) => { blobs.push(blob); return "blob:patch"; };
  URL.revokeObjectURL = () => {};
  dom.window.HTMLAnchorElement.prototype.click = function click(this: HTMLAnchorElement) { saved.push({ download: this.download, href: this.href, connected: this.isConnected }); };
  context.onTestFinished(() => { URL.createObjectURL = objectURL; URL.revokeObjectURL = revokeObjectURL; });

  await render(React.createElement(mod.JobView, { detail: failed(true) }));
  expect(server.of("GetRunPatch").length, "nothing is fetched until it is asked for").toBe(0);
  await click(button("[data-attempt-patch]", "Download the change as a patch"));
  await wait(() => saved.length);
  expect(server.of("GetRunPatch").map(call => [call.method, call.request])).toStrictEqual([["GET", { runId: "run_1" }]]);
  expect(saved, "it is saved under the name the control plane gave it").toStrictEqual([{ download: "jidoka-t_1-run_1.patch", href: "blob:patch", connected: true }]);
  expect(await blobs[0].text(), "with the patch's bytes").toBe(text);
  expect(document.querySelector("a[download]"), "the temporary link is removed").toBe(null);

  missing = true;
  await click(button("[data-attempt-patch]", "Download the change as a patch"));
  await wait(() => document.querySelector("[data-attempt-patch] [role=alert]"));
  expect(query("[data-attempt-patch] [role=alert]").textContent).toBe("run run_1 has no patch");
  expect(saved.length, "a failed download saves nothing").toBe(1);
});

test("JobView displays copyable job ID with Copied feedback, execCommand fallback, and unavailable clipboard handling", { timeout: 30000 }, async context => {
  const server = serve();
  const { dom, mod, render } = await mount(context, { fetch: server.fetch, url: "http://localhost/#/jobs/t_copy123" });

  const copied: string[] = [];
  Object.defineProperty(dom.window.navigator, "clipboard", {
    configurable: true,
    value: { writeText: async (text: string) => { copied.push(text); } },
  });

  const view = detail({ id: "t_copy123", title: "Ship copy button", state: JobState.DONE }, { runs: [] });

  // Render as viewer too to verify read-only users still get the copy control.
  await render(React.createElement(mod.JobView, { detail: view, role: api.UserRole.VIEWER }));

  const idValue = document.querySelector("[data-job-head] [data-job-id] code");
  expect(idValue?.textContent).toBe("t_copy123");
  const copyBtn = query('[data-job-head] button[aria-label="Copy job ID t_copy123"]');
  expect(copyBtn, "expected accessible copy job ID button in job header").toBeTruthy();
  const status = () => query('[data-job-head] [data-slot="copy-status"][role="status"]').textContent;
  expect(status()).toBe("");

  const origSetTimeout = dom.window.setTimeout;
  const scheduled: (() => void)[] = [];
  dom.window.setTimeout = (fn, delay) => {
    if (delay === 1500 && typeof fn === "function") { scheduled.push(() => fn()); return 999; }
    return origSetTimeout(fn, delay);
  };
  try {
    // 1. Primary Clipboard API path copies raw ID, shows Copied feedback, and resets after timeout.
    await act(async () => copyBtn.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
    expect(copied).toStrictEqual(["t_copy123"]);
    expect(copyBtn.getAttribute("aria-label")).toBe("Copied");
    expect(status(), "a screen reader hears that it copied").toBe("Copied");
    expect(scheduled.length, "copied state must schedule a reset timer").toBe(1);
    await act(async () => scheduled[0]());
    expect(copyBtn.getAttribute("aria-label")).toBe("Copy job ID t_copy123");
    expect(status()).toBe("");

    // 2. Fallback to document.execCommand("copy") when navigator.clipboard is unavailable.
    Object.defineProperty(dom.window.navigator, "clipboard", { configurable: true, value: undefined });
    let execCount = 0;
    let execCopiedText = "";
    dom.window.document.execCommand = cmd => {
      if (cmd === "copy") {
        execCount += 1;
        execCopiedText = dom.window.document.querySelector<HTMLTextAreaElement>("textarea[readonly]")?.value || "";
        return true;
      }
      return false;
    };
    const withID = (id: string) => detail({ id, title: "Ship copy button", state: JobState.DONE }, { runs: [] });
    await render(React.createElement(mod.JobView, { detail: withID("t_fallback9"), role: api.UserRole.ADMIN }));
    const fallbackBtn = query('[data-job-head] button[aria-label="Copy job ID t_fallback9"]');
    expect(fallbackBtn, "switching job ID resets copy button state").toBeTruthy();
    await act(async () => fallbackBtn.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
    expect(execCount, "should fall back to document.execCommand('copy')").toBe(1);
    expect(execCopiedText).toBe("t_fallback9");
    expect(fallbackBtn.getAttribute("aria-label")).toBe("Copied");

    // 3. When clipboard is completely unavailable, fails gracefully with an alert and no crash.
    dom.window.document.execCommand = () => false;
    await render(React.createElement(mod.JobView, { detail: withID("t_nocopy"), role: api.UserRole.ADMIN }));
    const failBtn = query('[data-job-head] button[aria-label="Copy job ID t_nocopy"]');
    expect(failBtn).toBeTruthy();
    await act(async () => failBtn.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
    expect(failBtn.getAttribute("aria-label")).toBe("Couldn’t copy");
    expect(status()).toBe("Couldn’t copy");
  } finally {
    dom.window.setTimeout = origSetTimeout;
  }
});

test("JobView displays Base branch only when baseBranch is set", { timeout: 30000 }, async () => {
  const { JobView } = await loadPage();
  const page = (view: api.GetJobResponse) => renderToStaticMarkup(React.createElement(JobView, { detail: view }));

  const withoutBase = page(detail({ state: JobState.DONE }, { runs: [] }));
  expect(withoutBase).not.toMatch(/<dt[^>]*>Base branch<\/dt>/);

  const withBase = page(detail({ state: JobState.DONE, baseBranch: "release/1.2" }, { runs: [] }));
  expect(withBase).toMatch(/<dt[^>]*>Base branch<\/dt><dd[^>]*><code[^>]*>release\/1\.2<\/code><\/dd>/);
});

test("a failed attempt opens its failing step on its last lines, and a 200 kB log says it was trimmed", { timeout: 30000 }, async context => {
  const line = `${"x".repeat(1023)}\n`;
  const events = [
    stepStarted("checkout", now), processOutput("Cloned owner/repo\n"),
    stepStarted("test", now), ...Array.from({ length: 200 }, () => processOutput(line)), processOutput("--- FAIL: TestRetry\n"),
  ];
  const server = serve(eventsOf({ run_1: events }));
  const { mod, render, wait } = await mount(context, { fetch: server.fetch });
  const view = detail({ state: JobState.FAILED }, {
    steps: pipelineOf("checkout", "test", "publish"),
    runs: [run({ id: "run_1", state: RunState.FAILED, runner: "vm-1", startedAt: now, endedAt: now, steps: [
      ok(StepState.SUCCEEDED, "checkout", 2000),
      ok(StepState.FAILED, "test", 9000, { error: "exit status 1" }),
      ok(StepState.SKIPPED, "publish"),
    ] })],
  });
  await render(React.createElement(mod.JobView, { detail: view }));
  await wait(() => document.querySelector("[data-log]"));

  const failing = query('li[data-step="test"]');
  expect(failing.getAttribute("data-state")).toBe("failed");
  expect(query("button", failing).getAttribute("aria-expanded"), "the failing step is open without a click").toBe("true");
  expect(query("[data-step-note]", failing).textContent).toMatch(/exit status 1/);
  const log = query("[data-log]", failing);
  expect(log.textContent.endsWith("--- FAIL: TestRetry\n"), "its last lines are in the log").toBeTruthy();
  expect(log.textContent.length).toBe(64 * 1024);
  expect(log.className, "logs set in the mono token").toMatch(/font-mono/);
  expect(query("[data-log-trimmed]", failing).textContent).toMatch(/Showing the last 64 kB of output/);
  expect(document.querySelectorAll("[data-log]").length, "the steps that passed stay closed").toBe(1);
  expect(query('li[data-step="checkout"] button').getAttribute("aria-expanded")).toBe("false");
  expect(query<HTMLButtonElement>('li[data-step="publish"] button').disabled, "a skipped step has nothing to open").toBe(true);
  expect(query('[data-pipeline] li[data-state="failed"] [data-pipeline-node]').className, "the pipeline marks where the line stopped").toMatch(/border-\(--status-stopped\)/);
});

test("every job and step state reads as its andon state, word and icon", { timeout: 30000 }, async () => {
  const { jobAndon, stepAndon } = await (await import("@/job/states"));
  const jobStates: JobStateName[] = ["failed", "needs_you", "waiting", "running", "waiting_for_ci", "queued", "done", "cancelled"];
  const jobs = Object.fromEntries(jobStates.map(state => [state, (({ state: andon, label }) => [andon, label])(jobAndon(state))]));
  expect(jobs).toStrictEqual({
    failed: ["stopped", "Failed"],
    needs_you: ["attention", "Needs you"],
    waiting: ["attention", "Needs approval"],
    running: ["running", "Running"],
    waiting_for_ci: ["running", "Waiting for CI"],
    queued: ["queued", "Queued"],
    done: ["done", "Done"],
    cancelled: ["cancelled", "Cancelled"],
  });
  const merged = jobAndon("done", job({ pullRequest: { state: PullRequestState.MERGED } }));
  expect(merged.label).toBe("Merged");
  // A forwardRef component keeps its name on render, which LucideIcon does not declare.
  const icon = merged.icon as (LucideIcon & { render?: { displayName?: string } }) | undefined;
  expect(icon?.displayName || icon?.render?.displayName).toBe("GitMerge");
  const stepStates: StepStateName[] = ["failed", "timed_out", "denied", "waiting", "held", "running", "pending", "succeeded", "approved", "skipped", "cancelled", "unknown"];
  const steps = Object.fromEntries(stepStates.map(state => [state, stepAndon(state).state]));
  expect(steps).toStrictEqual({ failed: "stopped", timed_out: "stopped", denied: "stopped", waiting: "attention", held: "attention", running: "running", pending: "queued", succeeded: "done", approved: "done", skipped: "cancelled", cancelled: "cancelled", unknown: "cancelled" });
});

test("a job with no attempt yet says so, and shows the pipeline it will run", { timeout: 30000 }, async () => {
  const { JobView } = await loadPage();
  const html = renderToStaticMarkup(React.createElement(JobView, { detail: detail({ state: JobState.RUNNING }, { runs: [], steps: pipelineOf("checkout", "implement") }) }));
  expect(html).toMatch(/data-slot="empty-state"/);
  expect(html).toMatch(/>No attempt yet<\/h2>/);
  expect(html).toMatch(/Waiting for a runner/);
  expect(html).toMatch(/aria-label="Planned pipeline"/);
  expect(html, "a screen with data shows no figure").not.toMatch(/data-slot="figure"/);
  expect(html, "a planned step has nothing to open").toMatch(/<button[^>]*data-pipeline-node="true"[^>]*disabled=""[^>]*aria-label="checkout: Pending"/);
});

// The token layer is styles.css. A job screen that writes its own colour or
// length has stepped outside it, as the primitives may not either.
test("the job screen draws from the tokens: no colour literal, no px or rem, nothing off the grid", async () => {
  const { readdir, readFile } = await import("node:fs/promises");
  const folder = new URL("./job/", srcDir);
  const banned = [
    [/#[0-9a-f]{3,8}\b/i, "a hex colour"],
    [/\b(?:rgba?|hsla?|oklch|oklab|lab|lch|color-mix)\(/, "a colour function"],
    [/\d(?:px|rem|em)\b/, "a px, rem or em length"],
    [/[\w:]-\d+\.5\b/, "a half step off the 4px grid"],
    [/\bstyle=\{/, "an inline style"],
    [/className="(?:[^"]*\s)?(?:text-(?:success|warning|danger|info|muted-foreground|faint)|pill|panel|label|prose|page|back-link|page-note|page-warning)(?=[\s"])/, "a legacy class"],
  ];
  for (const name of (await readdir(folder)).filter(file => /\.[jt]sx?$/.test(file))) {
    const code = (await readFile(new URL(name, folder), "utf8")).replace(/\/\/.*$/gm, "").replace(/\/\*[\s\S]*?\*\//g, "");
    for (const [pattern, what] of banned) expect(code, `job/${name} has ${what}`).not.toMatch(pattern);
    expect(code, `job/${name} imports a legacy component`).not.toMatch(/components\/legacy\//);
  }
});
