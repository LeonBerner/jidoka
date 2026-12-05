import assert from "node:assert/strict";
import test from "node:test";
import React, { act } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { JSDOM } from "jsdom";
import { testVite } from "./test-vite.js";
import { connectFailure, connectReply, connectRequest, contract } from "./test-fixtures.js";

const api = await contract();
const { JobState, RunState, StepState, StepKind, GateDecision, HistoryKind, PullRequestState, MergeDecision, MergeRisk } = api;
const { job, run, step, historyEntry, figures, child, pipelineStep, getJob, runEvents, stepStarted, processOutput, runPatch, reply } = api;

const now = new Date().toISOString();
const baseJob = { id: "t_1", title: "Fix the toasts", repository: "owner/repo", pipeline: "default", createdAt: now, updatedAt: now };

// detail is a GetJob reply: the job, and what the call sends about it.
const detail = (jobInit = {}, rest = {}) => getJob({ job: job({ ...baseJob, ...jobInit }), ...rest });
const pipelineOf = (...names) => names.map(name => pipelineStep({ name }));
const entry = (id, kind, body, author = "jidoka", createdAt = now) => historyEntry({ id: BigInt(id), kind, author, body, createdAt });
const ok = (state, name, duration, extra = {}) => step({ name, state, duration, ...extra });
const pullRequest = (number, init = {}) => ({ number, url: `https://github.com/owner/repo/pull/${number}`, state: PullRequestState.OPEN, stateChangedAt: now, ...init });

async function loadPage() {
  const server = await testVite();
  return server.ssrLoadModule("/src/job/page.tsx");
}

const staticPage = async () => {
  const { JobView } = await loadPage();
  return (detail, role = api.UserRole.ADMIN) => renderToStaticMarkup(React.createElement(JobView, { detail, role }));
};

// serve answers the Connect calls the job page makes, and keeps each one: its
// method, its message as protobuf JSON, and the signal it can be aborted by. A
// run's events are empty unless the test says. handle returns a Response for a
// procedure it knows.
function serve(handle = () => undefined) {
  const calls = [];
  const fetch = async (url, init = {}) => {
    const procedure = /\/api\/jidoka\.v1\.\w+\/(\w+)/.exec(String(url))?.[1];
    const call = { procedure, url: String(url), method: init.method ?? "GET", request: connectRequest(url, init), signal: init.signal };
    calls.push(call);
    return handle(call) ?? (procedure === "ListRunEvents" ? reply(api.ListRunEventsResponseSchema, runEvents()) : connectFailure("internal", `unexpected ${url}`));
  };
  return { fetch, calls, of: procedure => calls.filter(call => call.procedure === procedure) };
}

// mount puts the page in a browser of its own, where fetch is the test's.
async function mount(context, { fetch, url = "http://localhost/#/jobs/t_1" }) {
  const dom = new JSDOM('<div id="root"></div>', { url });
  const previous = new Map();
  for (const name of ["window", "document", "navigator", "HTMLElement", "MouseEvent", "KeyboardEvent", "Event", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }
  globalThis.fetch = fetch;
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;
  const server = await testVite();
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(document.getElementById("root"));
  context.after(async () => {
    await act(async () => root.unmount());
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else delete globalThis[name];
    }
  });
  const mod = await server.ssrLoadModule("/src/job/page.tsx");
  return {
    dom,
    mod,
    render: element => act(async () => root.render(element)),
    click: element => act(async () => element.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }))),
    // wait lets the page's own timers and requests run until it has what it waits for.
    wait: async until => { for (let i = 0; i < 50 && !until(); i++) await act(() => new Promise(resolve => setTimeout(resolve, 20))); },
  };
}

const button = (scope, name) => [...document.querySelectorAll(`${scope} button`)].find(element => element.textContent.trim() === name);

test("a failed job says why at the top, and a result's links can be clicked", { timeout: 30000 }, async () => {
  const page = await staticPage();

  const failed = page(detail({ state: JobState.FAILED }, {
    history: [entry(1, HistoryKind.REQUEST, "Fix it", "alice"), entry(2, HistoryKind.MESSAGE, "Jidoka could not get a GitHub token from the GitHub App: not installed.")],
    runs: [run({ id: "run_1", state: RunState.FAILED, startedAt: now, endedAt: now })],
  }));
  const panel = /<section data-job-failure[^>]*>(.*?)<\/section>/.exec(failed);
  assert.ok(panel, failed);
  assert.match(panel[1], /could not get a GitHub token from the GitHub App: not installed\.</);
  assert.ok(failed.indexOf("data-job-failure") < failed.indexOf("Attempt 1"), "the reason comes before the attempts");
  assert.doesNotMatch(failed, /data-pipeline/, "a run with no steps draws no empty pipeline");

  const reported = page(detail({ state: JobState.FAILED }, {
    history: [entry(1, HistoryKind.MESSAGE, "The tests would not pass.")],
    runs: [
      run({ id: "run_1", state: RunState.SUCCEEDED, startedAt: now, endedAt: now, report: { summary: "An older result." } }),
      run({ id: "run_2", state: RunState.FAILED, startedAt: now, endedAt: now, report: { summary: "The tests would not pass." } }),
    ],
  }));
  assert.match(reported, /data-job-failure/, reported);
  assert.equal(reported.split("The tests would not pass.").length - 1, 2, "the reason shows once in the panel and once in History");
  assert.doesNotMatch(reported, /data-job-result/, "a failed job shows no Result beside its reason");
  assert.doesNotMatch(reported, /An older result\./, "an earlier attempt's result does not show under the reason");

  const done = page(detail({ state: JobState.DONE }, {
    runs: [run({ id: "run_1", state: RunState.SUCCEEDED, startedAt: now, endedAt: now, report: { summary: "Merged: https://github.com/owner/repo/pull/642" } })],
  }));
  assert.match(done, /Merged: <a data-slot="text-link" href="https:\/\/github.com\/owner\/repo\/pull\/642" target="_blank" rel="noreferrer"[^>]*>https:\/\/github.com\/owner\/repo\/pull\/642<svg/);
  assert.doesNotMatch(done, /data-job-failure/, "a job that passed shows no failure");
});

test("a run that failed before any step started says no steps ran", { timeout: 30000 }, async context => {
  const server = serve();
  const { mod, render, wait } = await mount(context, { fetch: server.fetch });
  const view = detail({ state: JobState.FAILED }, { runs: [run({ id: "run_1", state: RunState.FAILED, startedAt: now, endedAt: now })] });
  await render(React.createElement(mod.JobView, { detail: view }));
  await wait(() => document.body.textContent.includes("No steps ran."));
  assert.deepEqual(server.calls.map(call => [call.procedure, call.request]), [["ListRunEvents", { runId: "run_1" }]], "it asks for the run's events from the start, once");
  assert.match(document.querySelector("[data-attempt]").textContent, /No steps ran\./);
  assert.doesNotMatch(document.body.textContent, /Loading steps/);
});

test("pr_ready stands out as Needs you, shows Run again and Cancel, and active jobs offer Cancel only", { timeout: 30000 }, async () => {
  const page = await staticPage();
  const mergeSteps = [ok(StepState.SUCCEEDED, "merge-gate", 12000), ok(StepState.SUCCEEDED, "merge", 1000)];
  const succeeded = steps => run({ id: "run_1", state: RunState.SUCCEEDED, startedAt: now, endedAt: now, steps });

  const queued = page(detail({ state: JobState.QUEUED }, { runs: [run({ id: "run_1", state: RunState.QUEUED })] }));
  assert.match(queued, />Cancel job<\/button>/);
  assert.doesNotMatch(queued, />Run again<\/button>/);
  assert.doesNotMatch(queued, />Delete job<\/button>/);

  const running = page(detail({ state: JobState.RUNNING }, { runs: [run({ id: "run_1", state: RunState.RUNNING, startedAt: now })] }));
  assert.match(running, />Cancel job<\/button>/);
  assert.doesNotMatch(running, />Run again<\/button>/);
  assert.doesNotMatch(running, />Delete job<\/button>/);

  const needsYouDetail = detail({ state: JobState.PR_READY, pullRequest: pullRequest(12) }, {
    steps: pipelineOf("merge-gate", "merge"),
    runs: [run({ id: "run_1", state: RunState.SUCCEEDED, startedAt: now, endedAt: now, report: { summary: "Left open: merge gate requires human review." }, steps: mergeSteps })],
  });
  const needsYou = page(needsYouDetail, api.UserRole.ADMIN);
  assert.match(needsYou, /data-slot="status-badge"[^>]*data-andon="attention"[^>]*><svg[^>]*lucide-hand[^>]*>.*?<\/svg>Needs you<\/span>/);
  assert.match(needsYou, /data-state="held"[^>]*>.*merge.*Held/);
  assert.match(needsYou, /<dt[^>]*>Pull request<\/dt><dd[^>]*><a data-slot="badge" href="https:\/\/github.com\/owner\/repo\/pull\/12"[^>]*aria-label="Pull request #12, open">.*?<\/a><span[^>]*><time/);
  assert.match(needsYou, />Run again<\/button>/);
  assert.match(needsYou, />Cancel job<\/button>/);
  assert.match(needsYou, />Delete job<\/button>/);

  const needsYouMember = page(needsYouDetail, api.UserRole.MEMBER);
  assert.match(needsYouMember, />Run again<\/button>/);
  assert.match(needsYouMember, />Cancel job<\/button>/);
  assert.doesNotMatch(needsYouMember, />Delete job<\/button>/);

  const needsYouViewer = page(needsYouDetail, api.UserRole.VIEWER);
  assert.doesNotMatch(needsYouViewer, />Run again<\/button>/);
  assert.doesNotMatch(needsYouViewer, />Cancel job<\/button>/);
  assert.doesNotMatch(needsYouViewer, />Delete job<\/button>/);

  const heldByMergeGate = page(detail({
    state: JobState.PR_READY,
    pullRequest: pullRequest(13),
    mergeGate: { decision: MergeDecision.HUMAN_REVIEW, risk: MergeRisk.HIGH, reason: "merge gate requires human review" },
  }, { steps: pipelineOf("merge-gate", "merge"), runs: [succeeded(mergeSteps)] }));
  assert.match(heldByMergeGate, /data-slot="status-badge"[^>]*data-andon="attention"[^>]*><svg[^>]*lucide-hand[^>]*>.*?<\/svg>Needs you<\/span>/);
  assert.match(heldByMergeGate, /data-state="held"[^>]*>.*merge.*Held/);
  assert.match(heldByMergeGate, />Run again<\/button>/);
  assert.match(heldByMergeGate, />Cancel job<\/button>/);
  assert.match(heldByMergeGate, />Delete job<\/button>/);

  const waitingForCI = page(detail({ state: JobState.PR_READY, pullRequest: pullRequest(14, { waitsForChecks: true }) }, { steps: pipelineOf("merge-gate", "merge"), runs: [succeeded(mergeSteps)] }));
  assert.match(waitingForCI, /data-slot="status-badge"[^>]*data-andon="running"[^>]*><svg[^>]*animate-spin-running[^>]*>.*?<\/svg>Waiting for CI<\/span>/);
  assert.doesNotMatch(waitingForCI, /data-state="held"/, "auto-merging PR waiting on CI must not mark merge Held");
  assert.doesNotMatch(waitingForCI, /Needs you/);
  assert.match(waitingForCI, />Cancel job<\/button>/);
  assert.doesNotMatch(waitingForCI, />Run again<\/button>/);
  assert.doesNotMatch(waitingForCI, />Delete job<\/button>/);

  const ended = { done: [JobState.DONE, RunState.SUCCEEDED], failed: [JobState.FAILED, RunState.FAILED], cancelled: [JobState.CANCELLED, RunState.CANCELLED] };
  for (const [name, [jobState, runState]] of Object.entries(ended)) {
    const endedDetail = detail({ state: jobState }, {
      steps: pipelineOf("merge"),
      runs: [run({ id: "run_1", state: runState, startedAt: now, endedAt: now, steps: [ok(StepState.SUCCEEDED, "merge", 1000)] })],
    });
    const asAdmin = page(endedDetail, api.UserRole.ADMIN);
    assert.match(asAdmin, />Run again<\/button>/, `${name} admin shows Run again`);
    assert.doesNotMatch(asAdmin, />Cancel job<\/button>/, `${name} admin hides Cancel`);
    assert.match(asAdmin, />Delete job<\/button>/, `${name} admin shows Delete`);

    const asMember = page(endedDetail, api.UserRole.MEMBER);
    assert.match(asMember, />Run again<\/button>/, `${name} member shows Run again`);
    assert.doesNotMatch(asMember, />Cancel job<\/button>/, `${name} member hides Cancel`);
    assert.doesNotMatch(asMember, />Delete job<\/button>/, `${name} member hides Delete`);

    const asViewer = page(endedDetail, api.UserRole.VIEWER);
    assert.doesNotMatch(asViewer, />Run again<\/button>/, `${name} viewer hides Run again`);
    assert.doesNotMatch(asViewer, />Cancel job<\/button>/, `${name} viewer hides Cancel`);
    assert.doesNotMatch(asViewer, />Delete job<\/button>/, `${name} viewer hides Delete`);
  }

  const done = page(detail({ state: JobState.DONE }, { steps: pipelineOf("merge"), runs: [succeeded([ok(StepState.SUCCEEDED, "merge", 1000)])] }));
  assert.match(done, /data-slot="status-badge"[^>]*data-andon="done"[^>]*><svg[^>]*lucide-check[^>]*>.*?<\/svg>Done<\/span>/);
  assert.doesNotMatch(done, /data-state="held"/);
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

  const question = () => document.querySelector('[data-job-actions] [role="group"][aria-label="Cancel this job?"]');

  assert.ok(button("[data-job-actions]", "Cancel job"), "expected a Cancel job button");
  await click(button("[data-job-actions]", "Cancel job"));
  assert.ok(question(), "Cancel job asks in place first");
  assert.match(question().textContent, /Its runner stops the work/);
  assert.equal(document.activeElement?.textContent, "Keep", "focus moves to the way back");
  assert.equal(server.of("CancelJob").length, 0, "nothing is cancelled before the confirmation");

  await act(async () => question().dispatchEvent(new dom.window.KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
  assert.equal(question(), null, "Escape backs out");
  assert.equal(document.activeElement, button("[data-job-actions]", "Cancel job"), "focus returns to Cancel job");
  assert.equal(server.of("CancelJob").length, 0);

  await click(button("[data-job-actions]", "Cancel job"));
  await click(button('[role="group"]', "Cancel job"));
  assert.deepEqual(server.of("CancelJob").map(call => [call.method, call.request]), [["POST", { jobId: "t_1" }]]);
  assert.equal(refreshed, 1);

  failCancel = true;
  await click(button("[data-job-actions]", "Cancel job"));
  await click(button('[role="group"]', "Cancel job"));
  assert.match(document.querySelector('[data-job-actions] [role="alert"]').textContent, /^job has already ended$/, "the server's words, without the code in front");
  assert.equal(question(), null, "a failed cancel puts the button back");
  assert.equal(document.activeElement, button("[data-job-actions]", "Cancel job"), "and focus with it");
  assert.equal(refreshed, 1);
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

  assert.deepEqual(loads(), [{ jobId: "t_1" }], "the page asks for the job by its ID");
  assert.equal(server.of("GetJob")[0].method, "GET", "reading a job is a GET");
  const pollTimers = () => [...scheduled.entries()].filter(([, entry]) => entry.delay === 2000);
  assert.ok(pollTimers().length >= 1, "active job should schedule a 2s poll timer");

  // Fire scheduled 2s timers; the job transitions to a terminal done+merged state.
  for (const [id, entry] of pollTimers()) {
    scheduled.delete(id);
    await act(async () => { await entry.fn(); });
  }
  assert.equal(loads().length, 2);
  assert.equal(pollTimers().length, 0, "terminal job must stop scheduling 2s poll timers");

  // Clicking Run again restarts polling.
  const rerunButton = [...document.querySelectorAll("[data-job-actions] button")].find(element => element.textContent.includes("Run again"));
  assert.ok(rerunButton, "expected Run again button on terminal job");
  await click(rerunButton);
  assert.deepEqual(server.of("RerunJob").map(call => call.request), [{ jobId: "t_1" }]);
  assert.equal(loads().length, 3);
  assert.ok(pollTimers().length >= 1, "clicking Run again must restart 2s polling");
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
  assert.match(document.querySelector("[data-slot=error-banner]").textContent, /job not found/);
  assert.doesNotMatch(document.querySelector("[data-slot=error-banner]").textContent, /\[not_found\]/, "the code is not part of what a person reads");
  assert.ok(server.of("GetJob")[0].signal, "the read can be aborted");
  failing = false;
  await render(React.createElement(mod.JobPage, { key: "t_1", jobID: "t_1" }));
  await wait(() => document.querySelector("[data-job-head]"));
  assert.ok(document.querySelector("[data-job-head]"), "the page shows the job it was given");
  assert.equal(server.of("GetJob")[0].signal.aborted, true, "leaving a job aborts its read");
});

test("pollJob stops only on terminal states with no active run and no open or waiting pull request", { timeout: 30000 }, async () => {
  const { pollJob } = await loadPage();
  const ended = (state, extra = {}) => detail({ state, ...extra }, { runs: [run({ id: "run_1", state: { [JobState.DONE]: RunState.SUCCEEDED, [JobState.FAILED]: RunState.FAILED, [JobState.CANCELLED]: RunState.CANCELLED }[state], endedAt: now })] });

  assert.equal(pollJob(null), true);
  assert.equal(pollJob(detail({ state: JobState.RUNNING })), true);
  assert.equal(pollJob(detail({ state: JobState.WAITING, gate: { step: "approve-spec", message: "Build this spec?" } }, { runs: [run({ id: "run_1", state: RunState.WAITING, endedAt: now })] })), true);
  assert.equal(pollJob(detail({ state: JobState.PR_READY, pullRequest: pullRequest(1) })), true);
  assert.equal(pollJob(detail({ state: JobState.PR_READY, pullRequest: pullRequest(1, { waitsForChecks: true }) })), true);
  assert.equal(pollJob(ended(JobState.DONE)), false);
  assert.equal(pollJob(ended(JobState.DONE, { pullRequest: pullRequest(1, { state: PullRequestState.MERGED }) })), false);
  assert.equal(pollJob(ended(JobState.FAILED)), false);
  assert.equal(pollJob(ended(JobState.CANCELLED)), false);
  assert.equal(pollJob(detail({ state: JobState.CANCELLED }, { runs: [run({ id: "run_1", state: RunState.CANCELLED })] })), true);
  assert.equal(pollJob(detail({ state: JobState.CANCELLED }, { runs: [run({ id: "run_1", state: RunState.RUNNING })] })), true);
  assert.equal(pollJob(ended(JobState.FAILED, { pullRequest: pullRequest(1) })), true);
  assert.equal(pollJob(ended(JobState.DONE, { pullRequest: pullRequest(1, { state: PullRequestState.MERGED, waitsForChecks: true }) })), true);
});

test("JobView shows the Merge gate panel for low, medium, and high verdicts and omits it when absent", { timeout: 30000 }, async () => {
  const { JobView } = await loadPage();
  const page = overrides => renderToStaticMarkup(React.createElement(JobView, {
    detail: detail({ state: JobState.PR_READY, pullRequest: pullRequest(42), ...overrides }, { runs: [run({ id: "run_1", state: RunState.SUCCEEDED, startedAt: now, endedAt: now })] }),
  }));

  const approvedLow = page({
    state: JobState.DONE,
    pullRequest: pullRequest(42, { state: PullRequestState.MERGED }),
    mergeGate: { decision: MergeDecision.APPROVE, risk: MergeRisk.LOW, reason: "Low-risk UI copy fix covered by unit tests." },
  });
  assert.match(approvedLow, /<section data-slot="panel" aria-labelledby="[^"]+" class="[^"]*" data-merge-gate="true" data-decision="approve" data-risk="low">/);
  assert.match(approvedLow, /<h2 id="[^"]+" class="[^"]*">Merge gate<\/h2>/);
  assert.match(approvedLow, /data-andon="done" data-merge-decision="true"><svg[^>]*lucide-shield-check[^>]*>.*?<\/svg>Approved<\/span>/);
  assert.match(approvedLow, /data-slot="badge" class="[^"]*\brisk-badge" data-risk="low"[^>]*>Low<\/span>/);
  assert.match(approvedLow, /Low-risk UI copy fix covered by unit tests\./);
  assert.ok(approvedLow.indexOf("data-merge-gate") < approvedLow.indexOf("Attempt 1"), "merge gate panel sits before attempts");

  const mediumRisk = page({ mergeGate: { decision: MergeDecision.APPROVE, risk: MergeRisk.MEDIUM, reason: "Changes API response schema." } });
  assert.match(mediumRisk, /data-merge-gate="true" data-decision="approve" data-risk="medium"/);
  assert.match(mediumRisk, /<\/svg>Approved<\/span>/);
  assert.match(mediumRisk, /data-slot="badge" class="[^"]*\brisk-badge" data-risk="medium"[^>]*>Medium<\/span>/);
  assert.match(mediumRisk, /Changes API response schema\./);

  const highRisk = page({ mergeGate: { decision: MergeDecision.HUMAN_REVIEW, risk: MergeRisk.HIGH, reason: "Alters authentication token handling and session cookies." } });
  assert.match(highRisk, /data-merge-gate="true" data-decision="human_review" data-risk="high"/);
  assert.match(highRisk, /data-andon="attention" data-merge-decision="true"><svg[^>]*lucide-shield-alert[^>]*>.*?<\/svg>Human review<\/span>/);
  assert.match(highRisk, /<span data-slot="status-badge"[^>]*\brisk-badge" data-andon="attention" data-risk="high"[^>]*><svg[^>]*lucide-hand[^>]*>.*?<\/svg>High<\/span>/);
  assert.match(highRisk, /Alters authentication token handling and session cookies\./);

  const reasonOnly = page({ mergeGate: { reason: "Held for manual verification." } });
  assert.match(reasonOnly, /data-merge-gate="true"/);
  assert.match(reasonOnly, /Held for manual verification\./);
  assert.doesNotMatch(reasonOnly, /\brisk-badge\b/);
  assert.doesNotMatch(reasonOnly, /data-merge-decision/);

  const absent = page({});
  assert.doesNotMatch(absent, /data-merge-gate/, "panel is omitted when no merge-gate fields exist");
  assert.doesNotMatch(absent, /\brisk-badge\b/);
});

test("failed jobs past checkout with a checkpoint show Retry from <step> alongside Run again", { timeout: 30000 }, async () => {
  const { JobView, resumableStep } = await loadPage();
  const page = view => renderToStaticMarkup(React.createElement(JobView, { detail: view }));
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
  assert.match(failedAtReview, />Retry from review<\/button>/);
  assert.match(failedAtReview, />Run again<\/button>/);

  // Checkout failure or missing checkpoint must not show Retry from <step>.
  const failedAtCheckout = page(detail({ state: JobState.FAILED }, {
    steps: planned,
    runs: [run({ id: "run_1", state: RunState.FAILED, failedStep: "checkout", hasCheckpoint: true, startedAt: now, endedAt: now })],
  }));
  assert.doesNotMatch(failedAtCheckout, /Retry from/);
  assert.match(failedAtCheckout, />Run again<\/button>/);

  const noCheckpoint = page(detail({ state: JobState.FAILED }, {
    steps: planned,
    runs: [run({ id: "run_1", state: RunState.FAILED, failedStep: "review", hasCheckpoint: false, startedAt: now, endedAt: now })],
  }));
  assert.doesNotMatch(noCheckpoint, /Retry from/);
  assert.match(noCheckpoint, />Run again<\/button>/);

  // Non-failed jobs never offer Retry from <step>.
  assert.equal(resumableStep("done", run({ failedStep: "review", hasCheckpoint: true }), planned), "");
  assert.equal(resumableStep("failed", run({ failedStep: "publish", hasCheckpoint: true }), planned), "publish");
  const unnamed = run({ hasCheckpoint: true, steps: [ok(StepState.SUCCEEDED, "checkout"), ok(StepState.SUCCEEDED, "implement"), ok(StepState.TIMED_OUT, "review")] });
  assert.equal(resumableStep("failed", unnamed, []), "review", "with no failed step named, the first that failed or timed out is the one");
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

  const retryButton = [...document.querySelectorAll("[data-job-actions] button")].find(element => element.textContent.includes("Retry from review"));
  assert.ok(retryButton, "expected Retry from review button");
  await click(retryButton);
  assert.deepEqual(server.of("RerunJob").map(call => [call.method, call.request]), [["POST", { jobId: "t_1", fromStep: "review" }]]);
  assert.equal(refreshed, 1);

  const fullButton = [...document.querySelectorAll("[data-job-actions] button")].find(element => element.textContent.includes("Run again"));
  assert.ok(fullButton, "expected Run again button");
  await click(fullButton);
  assert.deepEqual(server.of("RerunJob")[1].request, { jobId: "t_1" }, "Run again names no step");
  assert.equal(refreshed, 2);
});

test("JobView displays non-empty job inputs under job facts and omits empty ones", { timeout: 30000 }, async () => {
  const { JobView } = await loadPage();
  const page = inputs => renderToStaticMarkup(React.createElement(JobView, {
    detail: detail({ state: JobState.DONE, inputs }, { runs: [run({ id: "run_1", state: RunState.SUCCEEDED, startedAt: now, endedAt: now })] }),
  }));

  const withInputs = page({ region: "us-east-1", environment: "staging", notes: "", repo: "owner/repo" });
  assert.match(withInputs, /<dt[^>]*>Inputs<\/dt>/);
  assert.match(withInputs, /<code[^>]*>environment<\/code><span>staging<\/span>/);
  assert.match(withInputs, /<code[^>]*>region<\/code><span>us-east-1<\/span>/);
  assert.doesNotMatch(withInputs, /<code[^>]*>notes<\/code>/, "empty input value is omitted");
  assert.doesNotMatch(withInputs, /<code[^>]*>repo<\/code>/, "built-in repo is omitted from Inputs");

  const onlyEmpty = page({ notes: "" });
  assert.doesNotMatch(onlyEmpty, /<dt[^>]*>Inputs<\/dt>/);

  const absent = page(undefined);
  assert.doesNotMatch(absent, /<dt[^>]*>Inputs<\/dt>/);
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
  const deleteButton = () => [...document.querySelectorAll("[data-job-actions] > button")].find(element => element.textContent.trim() === "Delete job");
  const confirmButton = () => [...document.querySelectorAll(`${question} button`)].find(element => element.textContent.trim() === "Delete job");
  const cancelConfirmButton = () => [...document.querySelectorAll(`${question} button`)].find(element => element.textContent.trim() === "Keep");

  assert.ok(deleteButton(), "expected Delete button for admin on needs_you job");
  assert.equal(confirmButton(), undefined, "confirmation is hidden until Delete is clicked");

  // Step 1: clicking Delete opens inline confirmation without deleting yet.
  await click(deleteButton());
  assert.ok(confirmButton(), "expected the Delete job confirmation");
  assert.ok(cancelConfirmButton(), "expected Keep to back out");
  assert.match(document.querySelector(question).textContent, /Its attempts, logs and history go for good/);
  assert.equal(server.of("DeleteJob").length, 0);

  // Dismissing confirmation hides Confirm delete without deleting.
  await click(cancelConfirmButton());
  assert.ok(deleteButton(), "expected Delete button back after Cancel");
  assert.equal(confirmButton(), undefined);
  assert.equal(server.of("DeleteJob").length, 0);

  // A failed delete shows alert and keeps the user on the job page.
  failDelete = true;
  await click(deleteButton());
  await click(confirmButton());
  assert.match(document.querySelector('[data-job-actions] [role="alert"]').textContent, /the job is still running/);
  assert.equal(window.location.hash, "#/jobs/t_1");

  // Confirmed delete succeeds and navigates back to #/jobs.
  failDelete = false;
  await click(deleteButton());
  await click(confirmButton());
  assert.deepEqual(server.of("DeleteJob").map(call => [call.method, call.request]), [["POST", { jobId: "t_1" }], ["POST", { jobId: "t_1" }]]);
  assert.equal(window.location.hash, "#/jobs");
});

test("waiting job renders Gate panel with escaped <pre> details, timing, waiting pipeline step, totals, and viewer hiding", { timeout: 30000 }, async () => {
  const { JobView, formatCountdown } = await loadPage();
  const page = (view, role = api.UserRole.ADMIN) => renderToStaticMarkup(React.createElement(JobView, { detail: view, role }));

  const baseNow = Date.parse("2026-11-28T12:00:00Z");
  assert.equal(formatCountdown(api.at("2026-11-28T12:00:45Z"), baseNow), "45s");
  assert.equal(formatCountdown(api.at("2026-11-28T12:05:30Z"), baseNow), "5m 30s");
  assert.equal(formatCountdown(api.at("2026-11-28T14:15:00Z"), baseNow), "2h 15m");
  assert.equal(formatCountdown(api.at("2026-11-30T15:00:00Z"), baseNow), "2d 3h");
  assert.equal(formatCountdown(api.at("2026-11-28T11:59:59Z"), baseNow), "Timed out");
  assert.equal(formatCountdown(undefined, baseNow), "");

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
  assert.match(asAdmin, /data-slot="status-badge"[^>]*data-andon="attention"><svg[^>]*lucide-hand[^>]*>.*?<\/svg>Needs approval<\/span>/);
  assert.match(asAdmin, /<section data-gate="true" aria-labelledby="job-gate" class="[^"]*border-\(--status-attention\)/, "the gate is edged in the attention colour");
  assert.match(asAdmin, /<h2 id="job-gate"[^>]*>Gate<\/h2>/);
  assert.match(asAdmin, /<code data-slot="code" class="[^"]*" data-gate-step="true">approve-spec<\/code>/);
  assert.match(asAdmin, /Build this spec\?/);
  assert.match(asAdmin, /<pre data-slot="code-block" class="[^"]*" data-gate-details="true" tabindex="0" aria-label="Gate details"># Spec\n&lt;script&gt;alert\(&#x27;xss&#x27;\)&lt;\/script&gt;&lt;img src=x onerror=alert\(1\)&gt;<\/pre>/);
  assert.doesNotMatch(asAdmin, /<script>/, "gate details must never render raw HTML");
  assert.match(asAdmin, /Paused <time dateTime=/);
  assert.match(asAdmin, /Times out in <time dateTime=/);
  assert.match(asAdmin, />Approve<\/button>/);
  assert.match(asAdmin, />Deny<\/button>/);
  assert.match(asAdmin, /aria-label="Reason"/);
  assert.match(asAdmin, />Cancel job<\/button>/);
  assert.doesNotMatch(asAdmin, />Run again<\/button>/);
  assert.doesNotMatch(asAdmin, />Delete job<\/button>/);
  assert.ok(asAdmin.indexOf("data-gate=") < asAdmin.indexOf("Attempt 1"), "Gate panel appears before attempts");
  assert.ok(asAdmin.indexOf("data-gate=") < asAdmin.indexOf("data-job-facts"), "the gate comes straight under the title, before the facts");
  assert.ok(asAdmin.indexOf("data-job-head") < asAdmin.indexOf("data-gate="));

  // Waiting step shows cleanly in both Pipeline and Step list with "Waiting" (not "0s").
  assert.match(asAdmin, /<li data-state="waiting"[^>]*>.*?data-pipeline-name="true"[^>]*>approve-spec<\/span><\/span><span data-pipeline-meta="true"[^>]*>Waiting<\/span>/);
  assert.match(asAdmin, /<li data-step="approve-spec" data-state="waiting"[^>]*>.*?data-step-time="true"[^>]*>Waiting<\/span>/);

  // Combined elapsed time and spend from the job's figures appear in job facts.
  assert.match(asAdmin, /<dt[^>]*>Run time<\/dt><dd[^>]*><span[^>]*>2m 5s<\/span><\/dd>/);
  assert.match(asAdmin, /<dt[^>]*>Spend<\/dt><dd[^>]*><span>42k tokens · \$0\.35<\/span><\/dd>/);

  // Member sees Approve/Deny controls; viewer hides Approve/Deny controls and reason input.
  const asMember = page(view, api.UserRole.MEMBER);
  assert.match(asMember, />Approve<\/button>/);
  assert.match(asMember, />Deny<\/button>/);

  const asViewer = page(view, api.UserRole.VIEWER);
  assert.match(asViewer, /<section data-gate="true"/, "viewer still sees gate message and details");
  assert.match(asViewer, /Build this spec\?/);
  assert.doesNotMatch(asViewer, />Approve<\/button>/, "viewer must not see Approve");
  assert.doesNotMatch(asViewer, />Deny<\/button>/, "viewer must not see Deny");
  assert.doesNotMatch(asViewer, /aria-label="Reason"/, "viewer must not see reason input");
  assert.doesNotMatch(asViewer, />Cancel job<\/button>/, "viewer must not see Cancel");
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

  const reasonInput = () => document.querySelector('[data-gate] input[aria-label="Reason"]');
  const approveButton = () => button("[data-gate]", "Approve");
  const denyButton = () => button("[data-gate]", "Deny");
  const setReason = async value => {
    const input = reasonInput();
    const setter = Object.getOwnPropertyDescriptor(dom.window.HTMLInputElement.prototype, "value").set;
    await act(async () => {
      setter.call(input, value);
      input.dispatchEvent(new dom.window.Event("input", { bubbles: true }));
    });
  };

  // Approve with a reason sends it and refreshes.
  await setReason("Looks good, ship it");
  await click(approveButton());
  assert.deepEqual(server.of("ApproveGate").map(call => [call.method, call.request]), [["POST", { jobId: "t_1", reason: "Looks good, ship it" }]]);
  assert.equal(refreshed, 1);
  assert.equal(reasonInput().value, "", "reason clears after successful decision");

  // Deny with a reason sends it and refreshes.
  await setReason("Hold until after freeze");
  await click(denyButton());
  assert.deepEqual(server.of("DenyGate").map(call => [call.method, call.request]), [["POST", { jobId: "t_1", reason: "Hold until after freeze" }]]);
  assert.equal(refreshed, 2);

  // Approve without a reason sends none.
  await click(approveButton());
  assert.deepEqual(server.of("ApproveGate")[1].request, { jobId: "t_1" });
  assert.equal(refreshed, 3);

  // Conflict error renders alert inside Gate panel.
  failNext = true;
  await click(denyButton());
  assert.match(document.querySelector('[data-gate] [role="alert"]').textContent, /^job is not waiting at a gate$/);
  assert.equal(refreshed, 3);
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
  assert.match(parentHTML, /<dt[^>]*>Pipeline<\/dt><dd[^>]*><code[^>]*>feature<\/code><\/dd>/);
  assert.doesNotMatch(parentHTML, /Parent job/);
  assert.match(parentHTML, /<section data-slot="panel" aria-labelledby="[^"]+" class="[^"]*" data-chained="true">[\s\S]*?<h2 id="[^"]+"[^>]*>Chained pipelines<\/h2>/);
  assert.ok(parentHTML.indexOf("Attempt 1") < parentHTML.indexOf("data-chained="), "chained pipelines appear connected below the parent pipeline");
  assert.match(parentHTML, /href="#\/jobs\/t_child_1"/);
  assert.match(parentHTML, /data-chained-pipeline="true">gpu-tests<\/span>/);
  assert.match(parentHTML, /data-chained-job="t_child_1".*?data-andon="running"><svg[^>]*animate-spin-running[^>]*>.*?<\/svg>Running<\/span>/);
  assert.match(parentHTML, /From <code[^>]*>run-gpu<\/code>/);
  assert.match(parentHTML, /On vm-gpu-1/);
  assert.match(parentHTML, /aria-label="gpu-tests pipeline"/);
  assert.match(parentHTML, /data-pipeline-name="true"[^>]*>benchmark<\/span><\/span><span data-pipeline-meta="true"[^>]*>Running<\/span>/);

  assert.match(parentHTML, /href="#\/jobs\/t_child_2"/);
  assert.match(parentHTML, /data-chained-pipeline="true">deploy<\/span>/);
  assert.match(parentHTML, /On merge/);
  assert.match(parentHTML, /data-chained-job="t_child_2".*?data-andon="attention"><svg[^>]*lucide-hand[^>]*>.*?<\/svg>Needs approval<\/span>/);
  assert.match(parentHTML, /Waiting at <code[^>]*>approve-prod<\/code>: Promote to production\?/);
  assert.match(parentHTML, />Review gate<\/a>/);
  assert.doesNotMatch(parentHTML, /[—–]/, "no em or en dashes in copy");

  assert.match(parentHTML, /href="#\/jobs\/t_child_3"/);
  assert.match(parentHTML, /All 42 smoke checks passed\./);

  // pollJob keeps polling while any direct child is active (queued, running, waiting, waiting for checks)
  // and stops once all direct children finish (done, failed, cancelled, needs you).
  const withChild = init => getJob({ job: parentDetail.job, runs: parentDetail.runs, children: [child({ id: "t_c", pipeline: "deploy", title: "Child", ...init })] });
  const active = { queued: { state: JobState.QUEUED }, running: { state: JobState.RUNNING }, waiting: { state: JobState.WAITING }, waiting_for_ci: { state: JobState.PR_READY, waitsForChecks: true } };
  for (const [name, init] of Object.entries(active)) assert.equal(pollJob(withChild(init)), true, `pollJob must keep polling while child is ${name}`);
  const finished = { done: JobState.DONE, failed: JobState.FAILED, cancelled: JobState.CANCELLED, needs_you: JobState.PR_READY };
  for (const [name, state] of Object.entries(finished)) assert.equal(pollJob(withChild({ state })), false, `pollJob must stop when parent and child are finished (${name})`);

  // Child job shows Parent job link and Trigger source, and omits chained pipelines when it has no children.
  const childHTML = renderToStaticMarkup(React.createElement(JobView, {
    detail: getJob({ job: job({ id: "t_child_1", title, repository: "owner/repo", pipeline: "deploy", state: JobState.RUNNING, source: "trigger", parentId: "t_parent", createdBy: "trigger", createdAt: stamp, updatedAt: stamp }) }),
  }));
  assert.match(childHTML, /<dt[^>]*>Parent job<\/dt><dd[^>]*><a data-slot="text-link" href="#\/jobs\/t_parent"[^>]*>t_parent<\/a><\/dd>/);
  assert.match(childHTML, /data-source="trigger".*?<span>Trigger<\/span>/);
  assert.doesNotMatch(childHTML, /data-chained=/);
});

// eventsOf answers ListRunEvents from a table of each run's events.
const eventsOf = table => ({ procedure, request }) => procedure === "ListRunEvents" ? reply(api.ListRunEventsResponseSchema, runEvents({ events: table[request.runId] ?? [] })) : undefined;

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
  assert.deepEqual(server.of("ListRunEvents").map(call => call.request.runId).sort(), ["run_1", "run_2"], "every run of the attempt has its events read");

  // Only one Attempt 1 section exists; no Attempt 2 and no stale Waiting status.
  const runSections = [...document.querySelectorAll("section[data-attempt]")];
  assert.equal(runSections.length, 1, "gate-resumed runs must stitch into one logical execution");
  assert.equal(runSections[0].querySelector("header h2").textContent, "Attempt 1");
  assert.match(runSections[0].querySelector("header").textContent, /Succeeded on vm-2/);
  assert.doesNotMatch(runSections[0].textContent, /Attempt 2|waiting on vm-1|Resumed/);

  // Pipeline and step rows show green pre-gate steps, Approved gate with approver/reason, and post-gate step.
  const stepRows = [...document.querySelectorAll("ol[data-steps] > li[data-step]")];
  assert.deepEqual(
    stepRows.map(li => [li.querySelector("[data-step-name]").textContent, li.getAttribute("data-state"), li.querySelector("[data-step-time]").textContent]),
    [
      ["checkout", "succeeded", "4s"],
      ["spec", "succeeded", "30s"],
      ["approve-spec", "approved", "Approved"],
      ["implement", "succeeded", "40s"],
    ],
  );
  assert.equal(stepRows[2].querySelector("[data-step-note]").textContent, "by alice: Looks solid");

  // Pre-gate checkout and spec are collapsed initially and expand to show pre-gate logs (never resumed checkout).
  const checkoutBtn = stepRows[0].querySelector("button[aria-expanded]");
  assert.equal(checkoutBtn.getAttribute("aria-expanded"), "false");
  await click(checkoutBtn);
  assert.match(stepRows[0].querySelector("[data-log]").textContent, /Cloned origin\/main/);

  await click(stepRows[1].querySelector("button[aria-expanded]"));
  assert.match(stepRows[1].querySelector("[data-log]").textContent, /Wrote design spec/);

  // Behind-the-scenes workspace restore is tucked into a collapsed <details> under the approved gate.
  const restore = stepRows[2].querySelector("details[data-restore]");
  assert.ok(restore, "expected collapsed workspace-restore detail under approved gate");
  assert.equal(restore.open, false, "successful workspace restore must stay collapsed by default");
  assert.match(restore.querySelector("summary").textContent, /Workspace restored on vm-2/);
  await click(restore.querySelector("summary"));
  assert.equal(restore.open, true);
  assert.match(restore.querySelector("[data-log]").textContent, /Switched to a new branch/);
  assert.ok(dom.window.document.querySelector("[data-restore]"));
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
  assert.equal(document.querySelector('li[data-step="test"] [data-log]').textContent, "grüße ▸ Read go.mod\na line on stderr\n");
});

test("failed workspace restore auto-expands, denied/timed-out gates resolve cleanly, and genuine retries stay separate", { timeout: 30000 }, async () => {
  const { JobView } = await loadPage();
  const page = view => renderToStaticMarkup(React.createElement(JobView, { detail: view }));
  const planned = pipelineOf("checkout", "spec", "approve-spec", "implement");
  const waitingRun = steps => run({ id: "run_1", state: RunState.WAITING, runner: "vm-1", startedAt: now, endedAt: now, steps });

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
  assert.doesNotMatch(restoreFailed, /Attempt 2/);
  assert.match(restoreFailed, /<details data-slot="disclosure" open="" class="[^"]*" data-restore="true" data-state="failed">/);
  assert.match(restoreFailed, /Workspace restore failed on vm-2/);
  assert.match(restoreFailed, /git fetch exited 128/);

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
  assert.match(denied, /<li data-step="approve-spec" data-state="denied"[^>]*>.*by carol: Hold off.*Denied/);
  assert.doesNotMatch(denied, /waiting on vm-1/);

  // 3. Timed-out gate renders Timed out (not stale Waiting).
  const timedOut = page(detail({ state: JobState.CANCELLED, gate: { decision: GateDecision.TIMED_OUT } }, {
    steps: planned,
    runs: [waitingRun([ok(StepState.SUCCEEDED, "checkout", 3000), ok(StepState.WAITING, "approve-spec", undefined, { kind: StepKind.GATE })])],
  }));
  assert.match(timedOut, /<li data-step="approve-spec" data-state="timed_out"[^>]*>.*Timed out/);
  assert.doesNotMatch(timedOut, /waiting on vm-1/);

  // 4. Genuine retry after failure (checkpoint retry) keeps Attempt 2 and Attempt 1 separate.
  const retryAfterFail = page(detail({ state: JobState.DONE }, {
    steps: planned,
    runs: [
      run({ id: "run_1", state: RunState.FAILED, runner: "vm-1", failedStep: "implement", startedAt: now, endedAt: now }),
      run({ id: "run_2", state: RunState.SUCCEEDED, runner: "vm-2", resumeFromStep: "implement", startedAt: now, endedAt: now }),
    ],
  }));
  assert.match(retryAfterFail, /<h2 id="attempt-2"[^>]*>Attempt 2<\/h2>/);
  assert.match(retryAfterFail, /Resumed from <code[^>]*>implement<\/code>/);
  assert.match(retryAfterFail, /<h2 id="attempt-1"[^>]*>Attempt 1<\/h2>/);

  // 5. Manual rerun / PR Steward requeue keeps Attempt 2 and Attempt 1 separate.
  const manualRerun = page(detail({ state: JobState.RUNNING }, {
    steps: planned,
    runs: [
      run({ id: "run_1", state: RunState.SUCCEEDED, runner: "vm-1", startedAt: now, endedAt: now }),
      run({ id: "run_2", state: RunState.RUNNING, runner: "vm-2", startedAt: now }),
    ],
  }));
  assert.match(manualRerun, /<h2 id="attempt-2"[^>]*>Attempt 2<\/h2>/);
  assert.match(manualRerun, /<h2 id="attempt-1"[^>]*>Attempt 1<\/h2>/);
});

test("JobPage handles SignedOutError in useRunsEvents, RunAgain, and CancelJob and drops unused useRunEvents", { timeout: 30000 }, async context => {
  let mode = "events-401";
  const server = serve(({ procedure }) => {
    if (procedure === "ListRunEvents") return mode === "events-401" ? connectFailure("unauthenticated", "unauthorized") : undefined;
    if (procedure === "RerunJob" || procedure === "CancelJob" || procedure === "GetRunPatch") return connectFailure("unauthenticated", "unauthorized");
    return undefined;
  });
  const { mod, render, click, wait } = await mount(context, { fetch: server.fetch });
  assert.equal("useRunEvents" in mod, false, "unused useRunEvents helper should be removed");
  const { JobView } = mod;

  // 1. 401 while polling run events calls onSignedOut and does not render a stale error banner.
  let signedOutCalls = 0;
  const onSignedOut = () => { signedOutCalls += 1; };
  const activeDetail = detail({ state: JobState.RUNNING }, { runs: [run({ id: "run_live", state: RunState.RUNNING, runner: "vm-1", startedAt: now })] });
  await render(React.createElement(JobView, { detail: activeDetail, onSignedOut }));
  await wait(() => signedOutCalls >= 1);
  assert.equal(signedOutCalls, 1, "useRunsEvents must invoke onSignedOut on 401");
  assert.equal(document.querySelector("[data-attempt] [data-slot=error-banner]"), null, "401 should sign out cleanly instead of showing a run error banner");
  assert.equal(server.of("ListRunEvents").length, 1);

  // 2. 401 on CancelJob calls onSignedOut.
  mode = "ok-events";
  await render(React.createElement(JobView, { key: "cancel-401", detail: activeDetail, onSignedOut }));
  const cancelBtn = [...document.querySelectorAll("button")].find(element => element.textContent.trim() === "Cancel job");
  assert.ok(cancelBtn);
  await click(cancelBtn);
  await click(button('[role="group"]', "Cancel job"));
  await wait(() => signedOutCalls >= 2);
  assert.equal(signedOutCalls, 2, "CancelJob must invoke onSignedOut on 401");
  assert.equal(document.querySelector("[data-job-actions] [role=alert]"), null, "and shows no error");

  // 3. 401 on RunAgain calls onSignedOut.
  const finishedDetail = detail({ state: JobState.FAILED }, { runs: [run({ id: "run_done", state: RunState.FAILED, runner: "vm-1", startedAt: now, endedAt: now })] });
  await render(React.createElement(JobView, { key: "rerun-401", detail: finishedDetail, onSignedOut }));
  const rerunBtn = [...document.querySelectorAll("button")].find(element => element.textContent.trim() === "Run again");
  assert.ok(rerunBtn);
  await click(rerunBtn);
  await wait(() => signedOutCalls >= 3);
  assert.equal(signedOutCalls, 3, "RunAgain must invoke onSignedOut on 401");

  // 4. 401 on the patch download calls onSignedOut.
  const patchDetail = detail({ state: JobState.FAILED }, { runs: [run({ id: "run_patch", state: RunState.FAILED, hasPatch: true, startedAt: now, endedAt: now })] });
  await render(React.createElement(JobView, { key: "patch-401", detail: patchDetail, onSignedOut }));
  await click(button("[data-attempt-patch]", "Download the change as a patch"));
  await wait(() => signedOutCalls >= 4);
  assert.equal(signedOutCalls, 4, "the patch download must invoke onSignedOut on 401");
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

  const page = view => renderToStaticMarkup(React.createElement(mod.JobView, { detail: view }));
  const failed = hasPatch => detail({ state: JobState.FAILED }, { runs: [run({ id: "run_1", state: RunState.FAILED, hasPatch, startedAt: now, endedAt: now })] });
  assert.match(page(failed(true)), /<button[^>]*>.*Download the change as a patch<\/button>/);
  assert.match(page(failed(true)), /Apply it with <code[^>]*>git am<\/code>/);
  assert.doesNotMatch(page(failed(false)), /data-attempt-patch/, "a run with no patch offers none");
  assert.doesNotMatch(page(failed(true)), /href="\/api\/v1\/runs/, "the patch is no link to a REST route");

  const saved = [];
  const objectURL = URL.createObjectURL;
  const revokeObjectURL = URL.revokeObjectURL;
  const blobs = [];
  URL.createObjectURL = blob => { blobs.push(blob); return "blob:patch"; };
  URL.revokeObjectURL = () => {};
  dom.window.HTMLAnchorElement.prototype.click = function click() { saved.push({ download: this.download, href: this.href, connected: this.isConnected }); };
  context.after(() => { URL.createObjectURL = objectURL; URL.revokeObjectURL = revokeObjectURL; });

  await render(React.createElement(mod.JobView, { detail: failed(true) }));
  assert.equal(server.of("GetRunPatch").length, 0, "nothing is fetched until it is asked for");
  await click(button("[data-attempt-patch]", "Download the change as a patch"));
  await wait(() => saved.length);
  assert.deepEqual(server.of("GetRunPatch").map(call => [call.method, call.request]), [["GET", { runId: "run_1" }]]);
  assert.deepEqual(saved, [{ download: "jidoka-t_1-run_1.patch", href: "blob:patch", connected: true }], "it is saved under the name the control plane gave it");
  assert.equal(await blobs[0].text(), text, "with the patch's bytes");
  assert.equal(document.querySelector("a[download]"), null, "the temporary link is removed");

  missing = true;
  await click(button("[data-attempt-patch]", "Download the change as a patch"));
  await wait(() => document.querySelector("[data-attempt-patch] [role=alert]"));
  assert.equal(document.querySelector("[data-attempt-patch] [role=alert]").textContent, "run run_1 has no patch");
  assert.equal(saved.length, 1, "a failed download saves nothing");
});

test("JobView displays copyable job ID with Copied feedback, execCommand fallback, and unavailable clipboard handling", { timeout: 30000 }, async context => {
  const server = serve();
  const { dom, mod, render } = await mount(context, { fetch: server.fetch, url: "http://localhost/#/jobs/t_copy123" });

  const copied = [];
  Object.defineProperty(dom.window.navigator, "clipboard", {
    configurable: true,
    value: { writeText: async text => { copied.push(text); } },
  });

  const view = detail({ id: "t_copy123", title: "Ship copy button", state: JobState.DONE }, { runs: [] });

  // Render as viewer too to verify read-only users still get the copy control.
  await render(React.createElement(mod.JobView, { detail: view, role: api.UserRole.VIEWER }));

  const idValue = document.querySelector("[data-job-head] [data-job-id] code");
  assert.equal(idValue?.textContent, "t_copy123");
  const copyBtn = document.querySelector('[data-job-head] button[aria-label="Copy job ID t_copy123"]');
  assert.ok(copyBtn, "expected accessible copy job ID button in job header");
  const status = () => document.querySelector('[data-job-head] [data-slot="copy-status"][role="status"]').textContent;
  assert.equal(status(), "");

  const origSetTimeout = dom.window.setTimeout;
  const scheduled = [];
  dom.window.setTimeout = (fn, delay) => {
    if (delay === 1500) { scheduled.push(fn); return 999; }
    return origSetTimeout(fn, delay);
  };
  try {
    // 1. Primary Clipboard API path copies raw ID, shows Copied feedback, and resets after timeout.
    await act(async () => copyBtn.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
    assert.deepEqual(copied, ["t_copy123"]);
    assert.equal(copyBtn.getAttribute("aria-label"), "Copied");
    assert.equal(status(), "Copied", "a screen reader hears that it copied");
    assert.equal(scheduled.length, 1, "copied state must schedule a reset timer");
    await act(async () => scheduled[0]());
    assert.equal(copyBtn.getAttribute("aria-label"), "Copy job ID t_copy123");
    assert.equal(status(), "");

    // 2. Fallback to document.execCommand("copy") when navigator.clipboard is unavailable.
    Object.defineProperty(dom.window.navigator, "clipboard", { configurable: true, value: undefined });
    let execCount = 0;
    let execCopiedText = "";
    dom.window.document.execCommand = cmd => {
      if (cmd === "copy") {
        execCount += 1;
        execCopiedText = dom.window.document.querySelector("textarea[readonly]")?.value || "";
        return true;
      }
      return false;
    };
    const withID = id => detail({ id, title: "Ship copy button", state: JobState.DONE }, { runs: [] });
    await render(React.createElement(mod.JobView, { detail: withID("t_fallback9"), role: api.UserRole.ADMIN }));
    const fallbackBtn = document.querySelector('[data-job-head] button[aria-label="Copy job ID t_fallback9"]');
    assert.ok(fallbackBtn, "switching job ID resets copy button state");
    await act(async () => fallbackBtn.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
    assert.equal(execCount, 1, "should fall back to document.execCommand('copy')");
    assert.equal(execCopiedText, "t_fallback9");
    assert.equal(fallbackBtn.getAttribute("aria-label"), "Copied");

    // 3. When clipboard is completely unavailable, fails gracefully with an alert and no crash.
    dom.window.document.execCommand = () => false;
    await render(React.createElement(mod.JobView, { detail: withID("t_nocopy"), role: api.UserRole.ADMIN }));
    const failBtn = document.querySelector('[data-job-head] button[aria-label="Copy job ID t_nocopy"]');
    assert.ok(failBtn);
    await act(async () => failBtn.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
    assert.equal(failBtn.getAttribute("aria-label"), "Couldn’t copy");
    assert.equal(status(), "Couldn’t copy");
  } finally {
    dom.window.setTimeout = origSetTimeout;
  }
});

test("JobView displays Base branch only when baseBranch is set", { timeout: 30000 }, async () => {
  const { JobView } = await loadPage();
  const page = view => renderToStaticMarkup(React.createElement(JobView, { detail: view }));

  const withoutBase = page(detail({ state: JobState.DONE }, { runs: [] }));
  assert.doesNotMatch(withoutBase, /<dt[^>]*>Base branch<\/dt>/);

  const withBase = page(detail({ state: JobState.DONE, baseBranch: "release/1.2" }, { runs: [] }));
  assert.match(withBase, /<dt[^>]*>Base branch<\/dt><dd[^>]*><code[^>]*>release\/1\.2<\/code><\/dd>/);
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

  const failing = document.querySelector('li[data-step="test"]');
  assert.equal(failing.getAttribute("data-state"), "failed");
  assert.equal(failing.querySelector("button").getAttribute("aria-expanded"), "true", "the failing step is open without a click");
  assert.match(failing.querySelector("[data-step-note]").textContent, /exit status 1/);
  const log = failing.querySelector("[data-log]");
  assert.ok(log.textContent.endsWith("--- FAIL: TestRetry\n"), "its last lines are in the log");
  assert.equal(log.textContent.length, 64 * 1024);
  assert.match(log.className, /font-mono/, "logs set in the mono token");
  assert.match(failing.querySelector("[data-log-trimmed]").textContent, /Showing the last 64 kB of output/);
  assert.equal(document.querySelectorAll("[data-log]").length, 1, "the steps that passed stay closed");
  assert.equal(document.querySelector('li[data-step="checkout"] button').getAttribute("aria-expanded"), "false");
  assert.equal(document.querySelector('li[data-step="publish"] button').disabled, true, "a skipped step has nothing to open");
  assert.match(document.querySelector('[data-pipeline] li[data-state="failed"] [data-pipeline-node]').className, /border-\(--status-stopped\)/, "the pipeline marks where the line stopped");
});

test("every job and step state reads as its andon state, word and icon", { timeout: 30000 }, async () => {
  const server = await testVite();
  const { jobAndon, stepAndon } = await server.ssrLoadModule("/src/job/states.ts");
  const jobs = Object.fromEntries(["failed", "needs_you", "waiting", "running", "waiting_for_ci", "queued", "done", "cancelled"].map(state => [state, (({ state: andon, label }) => [andon, label])(jobAndon(state))]));
  assert.deepEqual(jobs, {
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
  assert.equal(merged.label, "Merged");
  assert.equal(merged.icon.displayName || merged.icon.render?.displayName, "GitMerge");
  const steps = Object.fromEntries(["failed", "timed_out", "denied", "waiting", "held", "running", "pending", "succeeded", "approved", "skipped", "cancelled", "unknown"].map(state => [state, stepAndon(state).state]));
  assert.deepEqual(steps, { failed: "stopped", timed_out: "stopped", denied: "stopped", waiting: "attention", held: "attention", running: "running", pending: "queued", succeeded: "done", approved: "done", skipped: "cancelled", cancelled: "cancelled", unknown: "cancelled" });
});

test("a job with no attempt yet says so, and shows the pipeline it will run", { timeout: 30000 }, async () => {
  const { JobView } = await loadPage();
  const html = renderToStaticMarkup(React.createElement(JobView, { detail: detail({ state: JobState.RUNNING }, { runs: [], steps: pipelineOf("checkout", "implement") }) }));
  assert.match(html, /data-slot="empty-state"/);
  assert.match(html, />No attempt yet<\/h2>/);
  assert.match(html, /Waiting for a runner/);
  assert.match(html, /aria-label="Planned pipeline"/);
  assert.doesNotMatch(html, /data-slot="figure"/, "a screen with data shows no figure");
  assert.match(html, /<button[^>]*data-pipeline-node="true"[^>]*disabled=""[^>]*aria-label="checkout: Pending"/, "a planned step has nothing to open");
});

// The token layer is styles.css. A job screen that writes its own colour or
// length has stepped outside it, as the primitives may not either.
test("the job screen draws from the tokens: no colour literal, no px or rem, nothing off the grid", async () => {
  const { readdir, readFile } = await import("node:fs/promises");
  const folder = new URL("./job/", import.meta.url);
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
    for (const [pattern, what] of banned) assert.doesNotMatch(code, pattern, `job/${name} has ${what}`);
    assert.doesNotMatch(code, /components\/legacy\//, `job/${name} imports a legacy component`);
  }
});
