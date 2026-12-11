import { expect, onTestFinished, test, vi } from "vitest";
import React, { act } from "react";
import type { LucideIcon } from "lucide-react";
import * as jobPage from "@/job/page";
import { JobPage, JobView, formatCountdown, resumableStep } from "@/job/page";
import { jobAndon, stepAndon } from "@/job/states";
import type { JobStateName } from "@/jobs";
import type { StepStateName } from "@/step-log";
import { connectFailure, mockApi } from "./test-api";
import { active, buttonNamed, click, eventually, found, markup, press, query, queryAll, render, setValue, signedOut, staticHtml, visit } from "./test-dom";
import { scanned } from "./test-files";
import { JobService, RunService, JobState, RunState, StepState, StepKind, GateDecision, HistoryKind, PullRequestState, MergeDecision, MergeRisk, UserRole, job, run, step, historyEntry, figures, child, pipelineStep, getJob, runEvents, stepStarted, processOutput, at, utf8, type ChildJobSchema, type Friendly, type GetJobResponse, type PullRequestSchema, type RunEvent, type StepResult, type StepResultSchema } from "./test-fixtures";

const now = new Date().toISOString();
const baseJob = { id: "j_1", title: "Fix the toasts", repository: "owner/repo", pipeline: "default", createdAt: now, updatedAt: now };

// detail is a GetJob reply: the job, and what the call sends about it.
const detail = (jobInit: Parameters<typeof job>[0] = {}, rest: Parameters<typeof getJob>[0] = {}) => getJob({ job: job({ ...baseJob, ...jobInit }), ...rest });
const pipelineOf = (...names: string[]) => names.map(name => pipelineStep({ name }));
const entry = (id: number, kind: HistoryKind, body: string, author = "jidoka", createdAt = now) => historyEntry({ id: BigInt(id), kind, author, body, createdAt });
const ok = (state: StepState, name: string, duration?: number, extra: Friendly<typeof StepResultSchema> = {}) => step({ name, state, duration, ...extra });
const pullRequest = (number: number, init: Friendly<typeof PullRequestSchema> = {}) => ({ number, url: `https://github.com/owner/repo/pull/${number}`, state: PullRequestState.OPEN, stateChangedAt: now, ...init });

const staticView = (view: GetJobResponse, role?: UserRole) => staticHtml(React.createElement(JobView, { detail: view, role }));

// jobApi is the control plane for the job page, where a run's events are empty
// unless the test gives them, by run ID.
const jobApi = (events: Record<string, RunEvent[]> = {}) => mockApi().on(RunService.method.listRunEvents, ({ runId }) => runEvents({ events: events[runId] ?? [] }));

test("a failed job says why at the top, and a result's links can be clicked", async () => {

  const failed = staticView(detail({ state: JobState.FAILED }, {
    history: [entry(1, HistoryKind.REQUEST, "Fix it", "alice"), entry(2, HistoryKind.MESSAGE, "Jidoka could not get a GitHub token from the GitHub App: not installed.")],
    runs: [run({ id: "run_1", state: RunState.FAILED, startedAt: now, endedAt: now })],
  }));
  const panel = /<section data-job-failure[^>]*>(.*?)<\/section>/.exec(failed);
  expect(panel, failed).toBeTruthy();
  expect(panel?.[1]).toMatch(/could not get a GitHub token from the GitHub App: not installed\.</);
  expect(failed.indexOf("data-job-failure") < failed.indexOf("Attempt 1"), "the reason comes before the attempts").toBeTruthy();
  expect(failed, "a run with no steps draws no empty pipeline").not.toMatch(/data-pipeline/);

  const reported = staticView(detail({ state: JobState.FAILED }, {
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

  const done = staticView(detail({ state: JobState.DONE }, {
    runs: [run({ id: "run_1", state: RunState.SUCCEEDED, startedAt: now, endedAt: now, report: { summary: "Merged: https://github.com/owner/repo/pull/642" } })],
  }));
  expect(done).toMatch(/Merged: <a data-slot="text-link" href="https:\/\/github.com\/owner\/repo\/pull\/642" target="_blank" rel="noreferrer"[^>]*>https:\/\/github.com\/owner\/repo\/pull\/642<svg/);
  expect(done, "a job that passed shows no failure").not.toMatch(/data-job-failure/);
});

test("a failed read of a run's events says so, and Retry reads it again, as no timer does", async () => {
  vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
  onTestFinished(() => { vi.useRealTimers(); });
  let failing = true;
  const api = mockApi().on(RunService.method.listRunEvents, () => failing ? connectFailure("internal", "the control plane is struggling") : runEvents({ events: [] }));
  const view = detail({ state: JobState.FAILED }, { runs: [run({ id: "run_1", state: RunState.FAILED, startedAt: now, endedAt: now })] });
  await render(React.createElement(JobView, { detail: view }));
  await eventually(() => expect(query("[data-attempt] [data-slot=error-banner]").textContent).toMatch(/the control plane is struggling/));
  await act(async () => { await vi.advanceTimersByTimeAsync(60_000); });
  expect(api.calls(RunService.method.listRunEvents), "nothing asks again on a timer").toHaveLength(1);

  failing = false;
  await click(buttonNamed("Retry", query("[data-attempt] [data-slot=error-banner]")));
  await eventually(() => expect(document.querySelector("[data-attempt] [data-slot=error-banner]")).toBe(null));
  expect(api.calls(RunService.method.listRunEvents).map(call => call.wire), "it asks from the start again").toStrictEqual([{ runId: "run_1" }, { runId: "run_1" }]);
});

test("a run that failed before any step started says no steps ran", async () => {
  const api = jobApi();
  const fetched = vi.spyOn(globalThis, "fetch");
  const view = detail({ state: JobState.FAILED }, { runs: [run({ id: "run_1", state: RunState.FAILED, startedAt: now, endedAt: now })] });
  await render(React.createElement(JobView, { detail: view }));
  await eventually(() => expect(document.body.textContent).toContain("No steps ran."));
  expect(api.calls(RunService.method.listRunEvents).map(call => call.wire), "it asks for the run's events from the start, once").toStrictEqual([{ runId: "run_1" }]);
  expect(fetched, "and for nothing else").toHaveBeenCalledTimes(1);
  expect(query("[data-attempt]").textContent).toMatch(/No steps ran\./);
  expect(document.body.textContent).not.toMatch(/Loading steps/);
});

test("pr_ready stands out as Needs you, shows Run again and Cancel, and active jobs offer Cancel only", async () => {
  const mergeSteps = [ok(StepState.SUCCEEDED, "merge-gate", 12000), ok(StepState.SUCCEEDED, "merge", 1000)];
  const succeeded = (steps: StepResult[]) => run({ id: "run_1", state: RunState.SUCCEEDED, startedAt: now, endedAt: now, steps });

  const queued = staticView(detail({ state: JobState.QUEUED }, { runs: [run({ id: "run_1", state: RunState.QUEUED })] }));
  expect(queued).toMatch(/>Cancel job<\/button>/);
  expect(queued).not.toMatch(/>Run again<\/button>/);
  expect(queued).not.toMatch(/>Delete job<\/button>/);

  const running = staticView(detail({ state: JobState.RUNNING }, { runs: [run({ id: "run_1", state: RunState.RUNNING, startedAt: now })] }));
  expect(running).toMatch(/>Cancel job<\/button>/);
  expect(running).not.toMatch(/>Run again<\/button>/);
  expect(running).not.toMatch(/>Delete job<\/button>/);

  const needsYouDetail = detail({ state: JobState.PR_READY, pullRequest: pullRequest(12) }, {
    steps: pipelineOf("merge-gate", "merge"),
    runs: [run({ id: "run_1", state: RunState.SUCCEEDED, startedAt: now, endedAt: now, report: { summary: "Left open: merge gate requires human review." }, steps: mergeSteps })],
  });
  const needsYou = staticView(needsYouDetail, UserRole.ADMIN);
  expect(needsYou).toMatch(/data-slot="status-badge"[^>]*data-andon="attention"[^>]*><svg[^>]*lucide-hand[^>]*>.*?<\/svg>Needs you<\/span>/);
  expect(needsYou).toMatch(/data-state="held"[^>]*>.*merge.*Held/);
  expect(needsYou).toMatch(/<dt[^>]*>Pull request<\/dt><dd[^>]*><a data-slot="badge" href="https:\/\/github.com\/owner\/repo\/pull\/12"[^>]*aria-label="Pull request #12, open">.*?<\/a><span[^>]*><time/);
  expect(needsYou).toMatch(/>Run again<\/button>/);
  expect(needsYou).toMatch(/>Cancel job<\/button>/);
  expect(needsYou).toMatch(/>Delete job<\/button>/);

  const needsYouMember = staticView(needsYouDetail, UserRole.MEMBER);
  expect(needsYouMember).toMatch(/>Run again<\/button>/);
  expect(needsYouMember).toMatch(/>Cancel job<\/button>/);
  expect(needsYouMember).not.toMatch(/>Delete job<\/button>/);

  const needsYouViewer = staticView(needsYouDetail, UserRole.VIEWER);
  expect(needsYouViewer).not.toMatch(/>Run again<\/button>/);
  expect(needsYouViewer).not.toMatch(/>Cancel job<\/button>/);
  expect(needsYouViewer).not.toMatch(/>Delete job<\/button>/);

  const heldByMergeGate = staticView(detail({
    state: JobState.PR_READY,
    pullRequest: pullRequest(13),
    mergeGate: { decision: MergeDecision.HUMAN_REVIEW, risk: MergeRisk.HIGH, reason: "merge gate requires human review" },
  }, { steps: pipelineOf("merge-gate", "merge"), runs: [succeeded(mergeSteps)] }));
  expect(heldByMergeGate).toMatch(/data-slot="status-badge"[^>]*data-andon="attention"[^>]*><svg[^>]*lucide-hand[^>]*>.*?<\/svg>Needs you<\/span>/);
  expect(heldByMergeGate).toMatch(/data-state="held"[^>]*>.*merge.*Held/);
  expect(heldByMergeGate).toMatch(/>Run again<\/button>/);
  expect(heldByMergeGate).toMatch(/>Cancel job<\/button>/);
  expect(heldByMergeGate).toMatch(/>Delete job<\/button>/);

  const waitingForCI = staticView(detail({ state: JobState.PR_READY, pullRequest: pullRequest(14, { waitsForChecks: true }) }, { steps: pipelineOf("merge-gate", "merge"), runs: [succeeded(mergeSteps)] }));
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
    const asAdmin = staticView(endedDetail, UserRole.ADMIN);
    expect(asAdmin, `${name} admin shows Run again`).toMatch(/>Run again<\/button>/);
    expect(asAdmin, `${name} admin hides Cancel`).not.toMatch(/>Cancel job<\/button>/);
    expect(asAdmin, `${name} admin shows Delete`).toMatch(/>Delete job<\/button>/);

    const asMember = staticView(endedDetail, UserRole.MEMBER);
    expect(asMember, `${name} member shows Run again`).toMatch(/>Run again<\/button>/);
    expect(asMember, `${name} member hides Cancel`).not.toMatch(/>Cancel job<\/button>/);
    expect(asMember, `${name} member hides Delete`).not.toMatch(/>Delete job<\/button>/);

    const asViewer = staticView(endedDetail, UserRole.VIEWER);
    expect(asViewer, `${name} viewer hides Run again`).not.toMatch(/>Run again<\/button>/);
    expect(asViewer, `${name} viewer hides Cancel`).not.toMatch(/>Cancel job<\/button>/);
    expect(asViewer, `${name} viewer hides Delete`).not.toMatch(/>Delete job<\/button>/);
  }

  const done = staticView(detail({ state: JobState.DONE }, { steps: pipelineOf("merge"), runs: [succeeded([ok(StepState.SUCCEEDED, "merge", 1000)])] }));
  expect(done).toMatch(/data-slot="status-badge"[^>]*data-andon="done"[^>]*><svg[^>]*lucide-check[^>]*>.*?<\/svg>Done<\/span>/);
  expect(done).not.toMatch(/data-state="held"/);
});

test("Cancel job asks in place, Escape backs out, and confirming cancels the job through CancelJob and refreshes, or shows an error", async () => {
  let failCancel = false;
  const view = detail({ state: JobState.RUNNING }, { runs: [run({ id: "run_1", state: RunState.RUNNING, startedAt: now })] });
  const api = jobApi()
    .on(JobService.method.getJob, () => view)
    .on(JobService.method.cancelJob, () => failCancel ? connectFailure("failed_precondition", "job has already ended") : {});
  await render(React.createElement(JobPage, { jobID: "j_1" }));
  await eventually(() => query("[data-job-actions]"));
  // The page reads the job again after a change: the number of reads since it first loaded.
  const refreshes = () => api.calls(JobService.method.getJob).length - 1;

  const questionSelector = '[data-job-actions] [role="group"][aria-label="Cancel this job?"]';
  const question = () => document.querySelector(questionSelector);
  const cancelButton = () => buttonNamed("Cancel job", query("[data-job-actions]"));
  const cancels = () => api.calls(JobService.method.cancelJob);

  expect(cancelButton(), "expected a Cancel job button").toBeTruthy();
  await click(cancelButton());
  expect(question(), "Cancel job asks in place first").toBeTruthy();
  expect(query(questionSelector).textContent).toMatch(/Its runner stops the work/);
  expect(active().textContent, "focus moves to the way back").toBe("Keep");
  expect(cancels().length, "nothing is cancelled before the confirmation").toBe(0);

  await press(query(questionSelector), "Escape");
  expect(question(), "Escape backs out").toBe(null);
  expect(active(), "focus returns to Cancel job").toBe(cancelButton());
  expect(cancels().length).toBe(0);

  await click(cancelButton());
  await click(buttonNamed("Cancel job", query('[role="group"]')));
  expect(cancels().map(call => [call.http, call.wire])).toStrictEqual([["POST", { jobId: "j_1" }]]);
  await eventually(() => expect(refreshes(), "the job is read again").toBe(1));

  failCancel = true;
  await click(cancelButton());
  await click(buttonNamed("Cancel job", query('[role="group"]')));
  expect(query('[data-job-actions] [role="alert"]').textContent, "the server's words, without the code in front").toMatch(/^job has already ended$/);
  expect(question(), "a failed cancel puts the button back").toBe(null);
  expect(active(), "and focus with it").toBe(cancelButton());
  expect(refreshes(), "a failed cancel changes nothing, so the job is not read again").toBe(1);
});

test("JobPage reads the job when its stream names a change, and never on a timer", async () => {
  // The page's timers of the old poll are held, not run, until the test advances the clock.
  vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
  onTestFinished(() => { vi.useRealTimers(); });
  const replies = [
    detail({ state: JobState.RUNNING }, { runs: [run({ id: "run_1", state: RunState.RUNNING, startedAt: now })] }),
    detail({ state: JobState.DONE, pullRequest: pullRequest(12, { state: PullRequestState.MERGED }) }, { runs: [run({ id: "run_1", state: RunState.SUCCEEDED, startedAt: now, endedAt: now })] }),
    detail({ state: JobState.RUNNING }, { runs: [run({ id: "run_1", state: RunState.SUCCEEDED, startedAt: now, endedAt: now }), run({ id: "run_2", state: RunState.QUEUED })] }),
  ];
  let next = 0;
  const api = jobApi()
    .on(JobService.method.getJob, () => replies[Math.min(next++, replies.length - 1)])
    .on(JobService.method.rerunJob, () => ({}));
  await render(React.createElement(JobPage, { jobID: "j_1" }));
  const loads = () => api.calls(JobService.method.getJob).map(call => call.wire);
  const badge = () => query("[data-job-actions] [data-slot=status-badge]").textContent;
  await eventually(() => expect(badge()).toMatch(/Running/));
  await eventually(() => expect(api.streams(JobService.method.watchJob)).toHaveLength(1));

  expect(loads(), "the page asks for the job by its ID").toStrictEqual([{ jobId: "j_1" }]);
  expect(api.calls(JobService.method.getJob)[0].http, "reading a job is a GET").toBe("GET");
  expect(api.calls(JobService.method.watchJob).map(call => call.wire), "and watches it, from now, by its ID").toStrictEqual([{ jobId: "j_1" }]);

  // A running job is not asked for on a timer, however long it takes.
  await act(async () => { await vi.advanceTimersByTimeAsync(10 * 60_000); });
  expect(loads().length, "nothing asks for a running job on a timer").toBe(1);

  // Its stream says an event was written, and the page shows what the job says now.
  api.streams(JobService.method.watchJob)[0].push({ seq: 2n, event: { seq: 2n, type: "job.completed" } });
  await eventually(() => expect(badge()).toMatch(/Merged/));
  expect(loads().length).toBe(2);

  // Clicking Run again reads the job at once, with the stream as quiet as before.
  await click(buttonNamed("Run again", query("[data-job-actions]")));
  expect(api.calls(JobService.method.rerunJob).map(call => call.wire)).toStrictEqual([{ jobId: "j_1" }]);
  expect(loads().length).toBe(3);
  expect(badge()).toMatch(/Running/);
});

test("JobPage aborts the read of a job it leaves, and says what went wrong with a read that failed", async () => {
  let failing = true;
  const api = jobApi().on(JobService.method.getJob, () => failing ? connectFailure("not_found", "job not found") : detail({ state: JobState.DONE }));
  await render(React.createElement(JobPage, { jobID: "j_gone" }));
  await eventually(() => query("[data-slot=error-banner]"));
  expect(query("[data-slot=error-banner]").textContent).toMatch(/job not found/);
  expect(query("[data-slot=error-banner]").textContent, "the code is not part of what a person reads").not.toMatch(/\[not_found\]/);
  expect(api.calls(JobService.method.getJob)[0].signal, "the read can be aborted").toBeTruthy();
  failing = false;
  await render(React.createElement(JobPage, { key: "j_1", jobID: "j_1" }));
  await eventually(() => query("[data-job-head]"));
  expect(document.querySelector("[data-job-head]"), "the page shows the job it was given").toBeTruthy();
  expect(api.calls(JobService.method.getJob)[0].signal?.aborted, "leaving a job aborts its read").toBe(true);
});

test("JobView shows the Merge gate panel for low, medium, and high verdicts and omits it when absent", async () => {
  const page = (overrides: Parameters<typeof job>[0]) => staticView(
    detail({ state: JobState.PR_READY, pullRequest: pullRequest(42), ...overrides }, { runs: [run({ id: "run_1", state: RunState.SUCCEEDED, startedAt: now, endedAt: now })] }),
  );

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

test("failed jobs past checkout with a checkpoint show Retry from <step> alongside Run again", async () => {
  const planned = pipelineOf("checkout", "implement", "review", "publish");

  const failedAtReview = staticView(detail({ state: JobState.FAILED }, {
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
  const failedAtCheckout = staticView(detail({ state: JobState.FAILED }, {
    steps: planned,
    runs: [run({ id: "run_1", state: RunState.FAILED, failedStep: "checkout", hasCheckpoint: true, startedAt: now, endedAt: now })],
  }));
  expect(failedAtCheckout).not.toMatch(/Retry from/);
  expect(failedAtCheckout).toMatch(/>Run again<\/button>/);

  const noCheckpoint = staticView(detail({ state: JobState.FAILED }, {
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

test("clicking Retry from <step> asks RerunJob from that step and refreshes", async () => {
  const view = detail({ state: JobState.FAILED }, {
    steps: pipelineOf("checkout", "implement", "review"),
    runs: [run({ id: "run_1", state: RunState.FAILED, failedStep: "review", hasCheckpoint: true, startedAt: now, endedAt: now })],
  });
  const api = jobApi().on(JobService.method.getJob, () => view).on(JobService.method.rerunJob, () => ({}));
  await render(React.createElement(JobPage, { jobID: "j_1" }));
  await eventually(() => query("[data-job-actions]"));
  const refreshes = () => api.calls(JobService.method.getJob).length - 1;

  const retryButton = buttonNamed("Retry from review", query("[data-job-actions]"));
  expect(retryButton, "expected Retry from review button").toBeTruthy();
  await click(retryButton);
  expect(api.calls(JobService.method.rerunJob).map(call => [call.http, call.wire])).toStrictEqual([["POST", { jobId: "j_1", fromStep: "review" }]]);
  await eventually(() => expect(refreshes(), "the job is read again").toBe(1));

  const fullButton = buttonNamed("Run again", query("[data-job-actions]"));
  expect(fullButton, "expected Run again button").toBeTruthy();
  await click(fullButton);
  expect(api.calls(JobService.method.rerunJob)[1].wire, "Run again names no step").toStrictEqual({ jobId: "j_1" });
  await eventually(() => expect(refreshes()).toBe(2));
});

test("JobView displays non-empty job inputs under job facts and omits empty ones", async () => {
  const page = (inputs?: Record<string, string>) => staticView(
    detail({ state: JobState.DONE, inputs }, { runs: [run({ id: "run_1", state: RunState.SUCCEEDED, startedAt: now, endedAt: now })] }),
  );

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

test("admin Delete job asks in place, then calls DeleteJob and navigates to #/jobs, or shows an error", async () => {
  let failDelete = false;
  const api = jobApi().on(JobService.method.deleteJob, () => failDelete ? connectFailure("failed_precondition", "the job is still running") : {});
  const view = detail({ state: JobState.PR_READY, pullRequest: pullRequest(12) }, { runs: [run({ id: "run_1", state: RunState.SUCCEEDED, startedAt: now, endedAt: now })] });
  visit("#/jobs/j_1");
  await render(React.createElement(JobView, { detail: view, role: UserRole.ADMIN }));

  const question = '[data-job-actions] [role="group"][aria-label="Delete this job?"]';
  const deleteButton = () => queryAll("[data-job-actions] > button").find(element => element.textContent?.trim() === "Delete job");
  const confirmButton = () => queryAll(`${question} button`).find(element => element.textContent?.trim() === "Delete job");
  const cancelConfirmButton = () => queryAll(`${question} button`).find(element => element.textContent?.trim() === "Keep");

  expect(deleteButton(), "expected Delete button for admin on needs_you job").toBeTruthy();
  expect(confirmButton(), "confirmation is hidden until Delete is clicked").toBe(undefined);

  // Step 1: clicking Delete opens inline confirmation without deleting yet.
  await click(found(deleteButton(), "Delete job button"));
  expect(confirmButton(), "expected the Delete job confirmation").toBeTruthy();
  expect(cancelConfirmButton(), "expected Keep to back out").toBeTruthy();
  expect(query(question).textContent).toMatch(/Its attempts, logs and history go for good/);
  expect(api.calls(JobService.method.deleteJob).length).toBe(0);

  // Dismissing confirmation hides Confirm delete without deleting.
  await click(found(cancelConfirmButton(), "Keep button"));
  expect(deleteButton(), "expected Delete button back after Cancel").toBeTruthy();
  expect(confirmButton()).toBe(undefined);
  expect(api.calls(JobService.method.deleteJob).length).toBe(0);

  // A failed delete shows alert and keeps the user on the job page.
  failDelete = true;
  await click(found(deleteButton(), "Delete job button"));
  await click(found(confirmButton(), "Delete job confirmation"));
  expect(query('[data-job-actions] [role="alert"]').textContent).toMatch(/the job is still running/);
  expect(window.location.hash).toBe("#/jobs/j_1");

  // Confirmed delete succeeds and navigates back to #/jobs.
  failDelete = false;
  await click(found(deleteButton(), "Delete job button"));
  await click(found(confirmButton(), "Delete job confirmation"));
  expect(api.calls(JobService.method.deleteJob).map(call => [call.http, call.wire])).toStrictEqual([["POST", { jobId: "j_1" }], ["POST", { jobId: "j_1" }]]);
  expect(window.location.hash).toBe("#/jobs");
});

test("waiting job renders Gate panel with escaped <pre> details, timing, waiting pipeline step, totals, and viewer hiding", async () => {

  const baseNow = Date.parse("2026-11-28T12:00:00Z");
  expect(formatCountdown(at("2026-11-28T12:00:45Z"), baseNow)).toBe("45s");
  expect(formatCountdown(at("2026-11-28T12:05:30Z"), baseNow)).toBe("5m 30s");
  expect(formatCountdown(at("2026-11-28T14:15:00Z"), baseNow)).toBe("2h 15m");
  expect(formatCountdown(at("2026-11-30T15:00:00Z"), baseNow)).toBe("2d 3h");
  expect(formatCountdown(at("2026-11-28T11:59:59Z"), baseNow)).toBe("Timed out");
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
        ok(StepState.SUCCEEDED, "spec", 120000, { tokens: 42000n, costUsd: 0.35, contextTokens: 6100n }),
        ok(StepState.WAITING, "approve-spec", undefined, { kind: StepKind.GATE }),
        ok(StepState.SKIPPED, "implement"),
      ],
    })],
  });

  const asAdmin = staticView(view, UserRole.ADMIN);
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
  // The attempt says what Jidoka put into its agents' context, as an estimate.
  expect(asAdmin).toMatch(/<span data-attempt-context="true"[^>]*title="What Jidoka gives each agent before its task:[^"]*Estimated at 4 bytes a token\."[^>]*>~6\.1k context tokens<\/span>/);

  // Member sees Approve/Deny controls; viewer hides Approve/Deny controls and reason input.
  const asMember = staticView(view, UserRole.MEMBER);
  expect(asMember).toMatch(/>Approve<\/button>/);
  expect(asMember).toMatch(/>Deny<\/button>/);

  const asViewer = staticView(view, UserRole.VIEWER);
  expect(asViewer, "viewer still sees gate message and details").toMatch(/<section data-gate="true"/);
  expect(asViewer).toMatch(/Build this spec\?/);
  expect(asViewer, "viewer must not see Approve").not.toMatch(/>Approve<\/button>/);
  expect(asViewer, "viewer must not see Deny").not.toMatch(/>Deny<\/button>/);
  expect(asViewer, "viewer must not see reason input").not.toMatch(/aria-label="Reason"/);
  expect(asViewer, "viewer must not see Cancel").not.toMatch(/>Cancel job<\/button>/);
});

test("GatePanel submits Approve and Deny with optional reason and refreshes, or shows error", async () => {
  let failNext = false;
  const decide = () => failNext ? connectFailure("failed_precondition", "job is not waiting at a gate") : {};
  const view = detail({ state: JobState.WAITING, gate: { step: "approve-prod", message: "Promote to production?", details: "All smoke tests passed.", waitingSince: now } }, {
    runs: [run({ id: "run_1", state: RunState.WAITING, startedAt: now, endedAt: now, steps: [ok(StepState.WAITING, "approve-prod", undefined, { kind: StepKind.GATE })] })],
  });
  const api = jobApi().on(JobService.method.getJob, () => view).on(JobService.method.approveGate, decide).on(JobService.method.denyGate, decide);
  await render(React.createElement(JobPage, { jobID: "j_1", role: UserRole.MEMBER }));
  await eventually(() => query("[data-gate]"));
  const refreshes = () => api.calls(JobService.method.getJob).length - 1;

  const reasonInput = () => query<HTMLInputElement>('[data-gate] input[aria-label="Reason"]');
  const approveButton = () => buttonNamed("Approve", query("[data-gate]"));
  const denyButton = () => buttonNamed("Deny", query("[data-gate]"));
  const approvals = () => api.calls(JobService.method.approveGate);

  // Approve with a reason sends it and refreshes.
  await setValue(reasonInput(), "Looks good, ship it");
  await click(approveButton());
  expect(approvals().map(call => [call.http, call.wire])).toStrictEqual([["POST", { jobId: "j_1", reason: "Looks good, ship it" }]]);
  await eventually(() => expect(refreshes(), "the job is read again").toBe(1));
  expect(reasonInput().value, "reason clears after successful decision").toBe("");

  // Deny with a reason sends it and refreshes.
  await setValue(reasonInput(), "Hold until after freeze");
  await click(denyButton());
  expect(api.calls(JobService.method.denyGate).map(call => [call.http, call.wire])).toStrictEqual([["POST", { jobId: "j_1", reason: "Hold until after freeze" }]]);
  await eventually(() => expect(refreshes()).toBe(2));

  // Approve without a reason sends none.
  await click(approveButton());
  expect(approvals()[1].wire).toStrictEqual({ jobId: "j_1" });
  await eventually(() => expect(refreshes()).toBe(3));

  // Conflict error renders alert inside Gate panel.
  failNext = true;
  await click(denyButton());
  expect(query('[data-gate] [role="alert"]').textContent).toMatch(/^job is not waiting at a gate$/);
  expect(refreshes(), "a refused decision changes nothing, so the job is not read again").toBe(3);
});

test("JobView renders parent job link and inline chained pipeline cards below the parent pipeline", async () => {
  const stamp = new Date().toISOString();
  const title = "Ship billing v2";

  const parentDetail = getJob({
    job: job({ id: "j_parent", title, repository: "owner/repo", pipeline: "feature", state: JobState.DONE, source: "linear", createdBy: "alice", createdAt: stamp, updatedAt: stamp }),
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
        id: "j_child_1",
        pipeline: "gpu-tests",
        state: JobState.RUNNING,
        title,
        runner: "vm-gpu-1",
        triggerOrigin: "run-gpu",
        steps: [{ name: "checkout", state: StepState.SUCCEEDED, duration: 3000 }, { name: "benchmark", state: StepState.RUNNING }],
      }),
      child({
        id: "j_child_2",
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
        id: "j_child_3",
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
  const parentHTML = staticView(parentDetail);
  expect(parentHTML).toMatch(/<dt[^>]*>Pipeline<\/dt><dd[^>]*><code[^>]*>feature<\/code><\/dd>/);
  expect(parentHTML).not.toMatch(/Parent job/);
  expect(parentHTML).toMatch(/<section data-slot="panel" aria-labelledby="[^"]+" class="[^"]*" data-chained="true">[\s\S]*?<h2 id="[^"]+"[^>]*>Chained pipelines<\/h2>/);
  expect(parentHTML.indexOf("Attempt 1") < parentHTML.indexOf("data-chained="), "chained pipelines appear connected below the parent pipeline").toBeTruthy();
  expect(parentHTML).toMatch(/href="#\/jobs\/j_child_1"/);
  expect(parentHTML).toMatch(/data-chained-pipeline="true">gpu-tests<\/span>/);
  expect(parentHTML).toMatch(/data-chained-job="j_child_1".*?data-andon="running"><svg[^>]*animate-spin-running[^>]*>.*?<\/svg>Running<\/span>/);
  expect(parentHTML).toMatch(/From <code[^>]*>run-gpu<\/code>/);
  expect(parentHTML).toMatch(/On vm-gpu-1/);
  expect(parentHTML).toMatch(/aria-label="gpu-tests pipeline"/);
  expect(parentHTML).toMatch(/data-pipeline-name="true"[^>]*>benchmark<\/span><\/span><span data-pipeline-meta="true"[^>]*>Running<\/span>/);

  expect(parentHTML).toMatch(/href="#\/jobs\/j_child_2"/);
  expect(parentHTML).toMatch(/data-chained-pipeline="true">deploy<\/span>/);
  expect(parentHTML).toMatch(/On merge/);
  expect(parentHTML).toMatch(/data-chained-job="j_child_2".*?data-andon="attention"><svg[^>]*lucide-hand[^>]*>.*?<\/svg>Needs approval<\/span>/);
  expect(parentHTML).toMatch(/Waiting at <code[^>]*>approve-prod<\/code>: Promote to production\?/);
  expect(parentHTML).toMatch(/>Review gate<\/a>/);
  expect(parentHTML, "no em or en dashes in copy").not.toMatch(/[—–]/);

  expect(parentHTML).toMatch(/href="#\/jobs\/j_child_3"/);
  expect(parentHTML).toMatch(/All 42 smoke checks passed\./);

  // Child job shows Parent job link and Trigger source, and omits chained pipelines when it has no children.
  const childHTML = staticView(
    getJob({ job: job({ id: "j_child_1", title, repository: "owner/repo", pipeline: "deploy", state: JobState.RUNNING, source: "trigger", parentId: "j_parent", createdBy: "trigger", createdAt: stamp, updatedAt: stamp }) }),
  );
  expect(childHTML).toMatch(/<dt[^>]*>Parent job<\/dt><dd[^>]*><a data-slot="text-link" href="#\/jobs\/j_parent"[^>]*>j_parent<\/a><\/dd>/);
  expect(childHTML).toMatch(/data-source="trigger".*?<span>Trigger<\/span>/);
  expect(childHTML).not.toMatch(/data-chained=/);
});

test("gate-resumed runs render as one unified pipeline with pre-gate logs, resolved gate, and collapsed restore", async () => {
  const api = jobApi({
    run_1: [
      stepStarted("checkout", "2026-11-29T10:00:00Z"), processOutput("Cloned origin/main\n"),
      stepStarted("spec", "2026-11-29T10:00:04Z"), processOutput("Wrote design spec\n"),
    ],
    run_2: [
      stepStarted("checkout", "2026-11-29T10:20:00Z"), processOutput("Switched to a new branch 'jidoka/j_1'\n", "stderr"),
      stepStarted("implement", "2026-11-29T10:20:02Z"), processOutput("Implemented feature\n"),
    ],
  });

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

  await render(React.createElement(JobView, { detail: view }));
  await eventually(() => query("[data-restore] summary"));
  expect(api.calls(RunService.method.listRunEvents).map(call => call.request.runId).sort(), "every run of the attempt has its events read").toStrictEqual(["run_1", "run_2"]);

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

  await click(query("button[aria-expanded]", stepRows[1]));
  expect(query("[data-log]", stepRows[1]).textContent).toMatch(/Wrote design spec/);

  // Behind-the-scenes workspace restore is tucked into a collapsed <details> under the approved gate.
  const restore = query<HTMLDetailsElement>("details[data-restore]", stepRows[2]);
  expect(restore, "expected collapsed workspace-restore detail under approved gate").toBeTruthy();
  expect(restore.open, "successful workspace restore must stay collapsed by default").toBe(false);
  expect(query("summary", restore).textContent).toMatch(/Workspace restored on vm-2/);
  await click(query("summary", restore));
  expect(restore.open).toBe(true);
  expect(query("[data-log]", restore).textContent).toMatch(/Switched to a new branch/);
  expect(document.querySelector("[data-restore]")).toBeTruthy();
});

test("the bytes of a run's events are the text of its steps, decoded whole across events", async () => {
  const bytes = utf8("grüße ▸ Read go.mod\n");
  jobApi({
    run_1: [
      stepStarted("test", now),
      processOutput(bytes.slice(0, 3)), // splits the ü
      processOutput(bytes.slice(3)),
      processOutput("a line on stderr\n", "stderr"),
    ],
  });
  const view = detail({ state: JobState.FAILED }, {
    steps: pipelineOf("test"),
    runs: [run({ id: "run_1", state: RunState.FAILED, startedAt: now, endedAt: now, steps: [ok(StepState.FAILED, "test", 1000, { error: "exit status 1" })] })],
  });
  await render(React.createElement(JobView, { detail: view }));
  await eventually(() => query("[data-log]"));
  expect(query('li[data-step="test"] [data-log]').textContent).toBe("grüße ▸ Read go.mod\na line on stderr\n");
});

test("failed workspace restore auto-expands, denied/timed-out gates resolve cleanly, and genuine retries stay separate", async () => {
  const planned = pipelineOf("checkout", "spec", "approve-spec", "implement");
  const waitingRun = (steps: StepResult[]) => run({ id: "run_1", state: RunState.WAITING, runner: "vm-1", startedAt: now, endedAt: now, steps });

  // 1. Failed workspace restore auto-expands <details class="step-restore" open>.
  const restoreFailed = staticView(detail({ state: JobState.FAILED, gate: { decision: GateDecision.APPROVED, decidedBy: "alice" } }, {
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
  const denied = staticView(detail({ state: JobState.CANCELLED, gate: { decision: GateDecision.DENIED, decidedBy: "carol", reason: "Hold off" } }, {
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
  const timedOut = staticView(detail({ state: JobState.CANCELLED, gate: { decision: GateDecision.TIMED_OUT } }, {
    steps: planned,
    runs: [waitingRun([ok(StepState.SUCCEEDED, "checkout", 3000), ok(StepState.WAITING, "approve-spec", undefined, { kind: StepKind.GATE })])],
  }));
  expect(timedOut).toMatch(/<li data-step="approve-spec" data-state="timed_out"[^>]*>.*Timed out/);
  expect(timedOut).not.toMatch(/waiting on vm-1/);

  // 4. Genuine retry after failure (checkpoint retry) keeps Attempt 2 and Attempt 1 separate.
  const retryAfterFail = staticView(detail({ state: JobState.DONE }, {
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
  const manualRerun = staticView(detail({ state: JobState.RUNNING }, {
    steps: planned,
    runs: [
      run({ id: "run_1", state: RunState.SUCCEEDED, runner: "vm-1", startedAt: now, endedAt: now }),
      run({ id: "run_2", state: RunState.RUNNING, runner: "vm-2", startedAt: now }),
    ],
  }));
  expect(manualRerun).toMatch(/<h2 id="attempt-2"[^>]*>Attempt 2<\/h2>/);
  expect(manualRerun).toMatch(/<h2 id="attempt-1"[^>]*>Attempt 1<\/h2>/);
});

test("a merge gate run shows in the attempt that opened its pull request, its checkout of the head under publish", async () => {
  const head = "abc1234def5678901234567890abcdef12345678";
  const planned = pipelineOf("checkout", "implement", "publish", "merge-gate", "merge");
  const opened = run({
    id: "run_1",
    state: RunState.SUCCEEDED,
    runner: "vm-1",
    startedAt: now,
    endedAt: now,
    steps: [ok(StepState.SUCCEEDED, "checkout", 4000), ok(StepState.SUCCEEDED, "implement", 40000), ok(StepState.SUCCEEDED, "publish", 3000)],
  });
  const mergeGateRun = (init: Parameters<typeof run>[0]) => run({ id: "run_2", runner: "vm-2", headSha: head, startedAt: now, ...init });
  const page = (state: JobState, gateRun: ReturnType<typeof run>) => detail({ state }, { steps: planned, runs: [opened, gateRun] });

  // While it checks out the head, the one attempt says so.
  jobApi({ run_2: [stepStarted("checkout", now), processOutput("HEAD is now at abc1234\n")] });
  await render(React.createElement(JobView, { detail: page(JobState.RUNNING, mergeGateRun({ state: RunState.RUNNING })) }));
  await eventually(() => query('li[data-step="publish"] [data-restore]'));
  expect(queryAll("section[data-attempt] h2").map(h2 => h2.textContent)).toStrictEqual(["Attempt 1"]);
  expect(query("[data-attempt-status]").textContent).toBe("Running on vm-2");
  expect(query("[data-attempt-now]").textContent).toBe("checkoutChecking out abc1234");
  expect(query('li[data-step="publish"] [data-restore] summary').textContent).toMatch(/Merge gate run checking out abc1234 on vm-2/);
  expect(query('li[data-step="publish"] [data-restore] code').getAttribute("title"), "the whole head is a hover away").toBe(head);

  // Once it has merged, the attempt lists the steps of both runs in order.
  const merged = markup(React.createElement(JobView, { detail: page(JobState.DONE, mergeGateRun({
    state: RunState.SUCCEEDED,
    endedAt: now,
    steps: [ok(StepState.SUCCEEDED, "checkout", 2000), ok(StepState.SUCCEEDED, "merge-gate", 20000), ok(StepState.SUCCEEDED, "merge", 1000)],
  })) }));
  expect(queryAll("section[data-attempt] h2", merged).map(h2 => h2.textContent)).toStrictEqual(["Attempt 1"]);
  expect(queryAll("ol[data-steps] > li[data-step]", merged).map(li => [li.dataset.step, li.dataset.state])).toStrictEqual([
      ["checkout", "succeeded"],
      ["implement", "succeeded"],
      ["publish", "succeeded"],
      ["merge-gate", "succeeded"],
      ["merge", "succeeded"],
    ]);
  expect(query('li[data-step="publish"] [data-restore]', merged).textContent).toMatch(/^Merge gate run checked out abc1234 on vm-2/);

  // A checkout that failed opens on its error.
  const failed = markup(React.createElement(JobView, { detail: page(JobState.FAILED, mergeGateRun({
    state: RunState.FAILED,
    endedAt: now,
    steps: [ok(StepState.FAILED, "checkout", 1000, { error: "fatal: reference is not a tree" }), ok(StepState.SKIPPED, "merge-gate"), ok(StepState.SKIPPED, "merge")],
  })) }));
  const restore = query<HTMLDetailsElement>('li[data-step="publish"] details[data-restore]', failed);
  expect(restore.open).toBe(true);
  expect(query("summary", restore).textContent).toMatch(/Merge gate run could not check out abc1234 on vm-2.*fatal: reference is not a tree/);
});

test("JobPage handles SignedOutError in useRunsEvents, RunAgain, and CancelJob and drops unused useRunEvents", async () => {
  let mode = "events-401";
  const unauthorized = () => connectFailure("unauthenticated", "unauthorized");
  const api = mockApi()
    .on(RunService.method.listRunEvents, () => mode === "events-401" ? unauthorized() : runEvents())
    .on(JobService.method.rerunJob, unauthorized)
    .on(JobService.method.cancelJob, unauthorized)
    .on(RunService.method.getRunPatch, unauthorized);
  expect("useRunEvents" in jobPage, "unused useRunEvents helper should be removed").toBe(false);

  // 1. 401 while polling run events signs out and does not render a stale error banner.
  const activeDetail = detail({ state: JobState.RUNNING }, { runs: [run({ id: "run_live", state: RunState.RUNNING, runner: "vm-1", startedAt: now })] });
  await render(React.createElement(JobView, { detail: activeDetail }));
  await eventually(() => expect(signedOut).toHaveBeenCalled());
  expect(signedOut, "useRunsEvents must sign out on 401").toHaveBeenCalledTimes(1);
  expect(document.querySelector("[data-attempt] [data-slot=error-banner]"), "401 should sign out cleanly instead of showing a run error banner").toBe(null);
  expect(api.calls(RunService.method.listRunEvents).length).toBe(1);

  // 2. 401 on CancelJob signs out.
  mode = "ok-events";
  await render(React.createElement(JobView, { key: "cancel-401", detail: activeDetail }));
  const cancelBtn = buttonNamed("Cancel job");
  expect(cancelBtn).toBeTruthy();
  await click(cancelBtn);
  await click(buttonNamed("Cancel job", query('[role="group"]')));
  await eventually(() => expect(signedOut).toHaveBeenCalledTimes(2));
  expect(signedOut, "CancelJob must sign out on 401").toHaveBeenCalledTimes(2);
  expect(document.querySelector("[data-job-actions] [role=alert]"), "and shows no error").toBe(null);

  // 3. 401 on RunAgain signs out.
  const finishedDetail = detail({ state: JobState.FAILED }, { runs: [run({ id: "run_done", state: RunState.FAILED, runner: "vm-1", startedAt: now, endedAt: now })] });
  await render(React.createElement(JobView, { key: "rerun-401", detail: finishedDetail }));
  const rerunBtn = buttonNamed("Run again");
  expect(rerunBtn).toBeTruthy();
  await click(rerunBtn);
  await eventually(() => expect(signedOut).toHaveBeenCalledTimes(3));
  expect(signedOut, "RunAgain must sign out on 401").toHaveBeenCalledTimes(3);

  // 4. 401 on the patch download signs out.
  const patchDetail = detail({ state: JobState.FAILED }, { runs: [run({ id: "run_patch", state: RunState.FAILED, hasPatch: true, startedAt: now, endedAt: now })] });
  await render(React.createElement(JobView, { key: "patch-401", detail: patchDetail }));
  await click(buttonNamed("Download the change as a patch", query("[data-attempt-patch]")));
  await eventually(() => expect(signedOut).toHaveBeenCalledTimes(4));
  expect(signedOut, "the patch download must sign out on 401").toHaveBeenCalledTimes(4);
});

test("the patch of a run that could not push is saved as a file from GetRunPatch, and a failure says why", async () => {
  const text = "From 1a2b3c Mon Sep 17 00:00:00 2001\nSubject: [PATCH] Use Postgres\n";
  let missing = false;
  const api = jobApi().on(RunService.method.getRunPatch, () => missing
    ? connectFailure("not_found", "run run_1 has no patch")
    : { patch: utf8(text), fileName: "jidoka-j_1-run_1.patch" });

  const failed = (hasPatch: boolean) => detail({ state: JobState.FAILED }, { runs: [run({ id: "run_1", state: RunState.FAILED, hasPatch, startedAt: now, endedAt: now })] });
  expect(staticView(failed(true))).toMatch(/<button[^>]*>.*Download the change as a patch<\/button>/);
  expect(staticView(failed(true))).toMatch(/Apply it with <code[^>]*>git am<\/code>/);
  expect(staticView(failed(false)), "a run with no patch offers none").not.toMatch(/data-attempt-patch/);
  expect(staticView(failed(true)), "the patch is no link to a REST route").not.toMatch(/href="\/api\/v1\/runs/);

  const saved: { download: string; href: string; connected: boolean }[] = [];
  const blobs: Blob[] = [];
  vi.spyOn(URL, "createObjectURL").mockImplementation(blob => { blobs.push(blob as Blob); return "blob:patch"; });
  vi.spyOn(URL, "revokeObjectURL").mockImplementation(() => {});
  vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) { saved.push({ download: this.download, href: this.href, connected: this.isConnected }); });

  await render(React.createElement(JobView, { detail: failed(true) }));
  expect(api.calls(RunService.method.getRunPatch).length, "nothing is fetched until it is asked for").toBe(0);
  const download = () => buttonNamed("Download the change as a patch", query("[data-attempt-patch]"));
  await click(download());
  await eventually(() => expect(saved.length).toBeGreaterThan(0));
  expect(api.calls(RunService.method.getRunPatch).map(call => [call.http, call.wire])).toStrictEqual([["GET", { runId: "run_1" }]]);
  expect(saved, "it is saved under the name the control plane gave it").toStrictEqual([{ download: "jidoka-j_1-run_1.patch", href: "blob:patch", connected: true }]);
  expect(await blobs[0].text(), "with the patch's bytes").toBe(text);
  expect(document.querySelector("a[download]"), "the temporary link is removed").toBe(null);

  missing = true;
  await click(download());
  await eventually(() => query("[data-attempt-patch] [role=alert]"));
  expect(query("[data-attempt-patch] [role=alert]").textContent).toBe("run run_1 has no patch");
  expect(saved.length, "a failed download saves nothing").toBe(1);
});

test("JobView displays copyable job ID with Copied feedback, execCommand fallback, and unavailable clipboard handling", async () => {
  const copied: string[] = [];
  Object.defineProperty(navigator, "clipboard", {
    configurable: true,
    value: { writeText: async (text: string) => { copied.push(text); } },
  });
  onTestFinished(() => { Reflect.deleteProperty(navigator, "clipboard"); });

  const view = detail({ id: "j_copy123", title: "Ship copy button", state: JobState.DONE }, { runs: [] });

  // Render as viewer too to verify read-only users still get the copy control.
  await render(React.createElement(JobView, { detail: view, role: UserRole.VIEWER }));

  const idValue = document.querySelector("[data-job-head] [data-job-id] code");
  expect(idValue?.textContent).toBe("j_copy123");
  const copyBtn = query('[data-job-head] button[aria-label="Copy job ID j_copy123"]');
  expect(copyBtn, "expected accessible copy job ID button in job header").toBeTruthy();
  const status = () => query('[data-job-head] [data-slot="copy-status"][role="status"]').textContent;
  expect(status()).toBe("");

  const realSetTimeout = globalThis.setTimeout;
  const scheduled: (() => void)[] = [];
  vi.spyOn(globalThis, "setTimeout").mockImplementation((handler, delay) => {
    if (delay !== 1500) return realSetTimeout(handler, delay);
    scheduled.push(handler);
    return realSetTimeout(() => {}, 0);
  });

  // 1. Primary Clipboard API path copies raw ID, shows Copied feedback, and resets after timeout.
  await click(copyBtn);
  expect(copied).toStrictEqual(["j_copy123"]);
  expect(copyBtn.getAttribute("aria-label")).toBe("Copied");
  expect(status(), "a screen reader hears that it copied").toBe("Copied");
  expect(scheduled.length, "copied state must schedule a reset timer").toBe(1);
  await act(async () => scheduled[0]());
  expect(copyBtn.getAttribute("aria-label")).toBe("Copy job ID j_copy123");
  expect(status()).toBe("");

  // 2. Fallback to document.execCommand("copy") when navigator.clipboard is unavailable.
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: undefined });
  let execCount = 0;
  let execCopiedText = "";
  document.execCommand = cmd => {
    if (cmd === "copy") {
      execCount += 1;
      execCopiedText = document.querySelector<HTMLTextAreaElement>("textarea[readonly]")?.value || "";
      return true;
    }
    return false;
  };
  onTestFinished(() => { Reflect.deleteProperty(document, "execCommand"); });
  const withID = (id: string) => detail({ id, title: "Ship copy button", state: JobState.DONE }, { runs: [] });
  await render(React.createElement(JobView, { detail: withID("j_fallback9"), role: UserRole.ADMIN }));
  const fallbackBtn = query('[data-job-head] button[aria-label="Copy job ID j_fallback9"]');
  expect(fallbackBtn, "switching job ID resets copy button state").toBeTruthy();
  await click(fallbackBtn);
  expect(execCount, "should fall back to document.execCommand('copy')").toBe(1);
  expect(execCopiedText).toBe("j_fallback9");
  expect(fallbackBtn.getAttribute("aria-label")).toBe("Copied");

  // 3. When clipboard is completely unavailable, fails gracefully with an alert and no crash.
  document.execCommand = () => false;
  await render(React.createElement(JobView, { detail: withID("j_nocopy"), role: UserRole.ADMIN }));
  const failBtn = query('[data-job-head] button[aria-label="Copy job ID j_nocopy"]');
  expect(failBtn).toBeTruthy();
  await click(failBtn);
  expect(failBtn.getAttribute("aria-label")).toBe("Couldn’t copy");
  expect(status()).toBe("Couldn’t copy");
});

test("JobView displays Base branch only when baseBranch is set", async () => {

  const withoutBase = staticView(detail({ state: JobState.DONE }, { runs: [] }));
  expect(withoutBase).not.toMatch(/<dt[^>]*>Base branch<\/dt>/);

  const withBase = staticView(detail({ state: JobState.DONE, baseBranch: "release/1.2" }, { runs: [] }));
  expect(withBase).toMatch(/<dt[^>]*>Base branch<\/dt><dd[^>]*><code[^>]*>release\/1\.2<\/code><\/dd>/);
});

test("a failed attempt opens its failing step on its last lines, and a 200 kB log says it was trimmed", async () => {
  const line = `${"x".repeat(1023)}\n`;
  const events = [
    stepStarted("checkout", now), processOutput("Cloned owner/repo\n"),
    stepStarted("test", now), ...Array.from({ length: 200 }, () => processOutput(line)), processOutput("--- FAIL: TestRetry\n"),
  ];
  jobApi({ run_1: events });
  const view = detail({ state: JobState.FAILED }, {
    steps: pipelineOf("checkout", "test", "publish"),
    runs: [run({ id: "run_1", state: RunState.FAILED, runner: "vm-1", startedAt: now, endedAt: now, steps: [
      ok(StepState.SUCCEEDED, "checkout", 2000),
      ok(StepState.FAILED, "test", 9000, { error: "exit status 1" }),
      ok(StepState.SKIPPED, "publish"),
    ] })],
  });
  await render(React.createElement(JobView, { detail: view }));
  await eventually(() => query("[data-log]"));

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
  expect(query<HTMLElement>('[data-pipeline] li[data-state="failed"] [data-slot=step-lamp]').dataset.andon, "and lights that step's lamp in the stopped colour").toBe("stopped");
});

test("every job and step state reads as its andon state, word and icon", async () => {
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

test("a job with no attempt yet says so, and shows the pipeline it will run", async () => {
  const html = staticView(detail({ state: JobState.RUNNING }, { runs: [], steps: pipelineOf("checkout", "implement") }));
  expect(html).toMatch(/data-slot="empty-state"/);
  expect(html).toMatch(/>No attempt yet<\/h2>/);
  expect(html).toMatch(/Waiting for a runner/);
  expect(html).toMatch(/aria-label="Planned pipeline"/);
  expect(html, "a screen with data shows no figure").not.toMatch(/data-slot="figure"/);
  expect(html, "a planned step has nothing to open").toMatch(/<button[^>]*data-pipeline-node="true"[^>]*disabled=""[^>]*aria-label="checkout: Pending"/);
  expect(html, "a planned step's lamp is dark").toMatch(/data-slot="step-lamp" data-andon="queued" data-lit="false"/);
});

test("a queued job held back by its project's cap says it waits for a place, as normal work and not a warning", async () => {
  jobApi();
  const queued = run({ id: "run_1", state: RunState.QUEUED });
  const page = (waitingForProjectCap: number) => detail({ state: JobState.QUEUED, waitingForProjectCap }, { runs: [queued] });

  await render(React.createElement(JobView, { detail: page(2) }));
  expect(query("[data-attempt-status]").textContent).toBe("Waiting for a place: owner/repo runs at most 2 jobs at once");
  expect(document.querySelector('[data-slot="banner"], [data-slot="notice"]'), "a full project is no problem to fix").toBe(null);

  await render(React.createElement(JobView, { detail: page(0) }));
  expect(query("[data-attempt-status]").textContent, "a job its cap does not hold back waits for a runner").toBe("Waiting for a runner");

  const fresh = staticView(detail({ state: JobState.QUEUED, waitingForProjectCap: 1 }, { runs: [] }));
  expect(fresh).toMatch(/<p>Waiting for a place: owner\/repo runs at most 1 job at once\. The first attempt shows here once a runner takes the job\.<\/p>/);
});

// The token layer is styles.css. A job screen that writes its own colour or
// length has stepped outside it, as the primitives may not either.
test("the job screen draws from the tokens: no colour literal, no px or rem, nothing off the grid", () => {
  const sources = scanned(import.meta.glob<string>("./job/*.{js,jsx,ts,tsx}", { query: "?raw", import: "default", eager: true }), "./job/", "./job/page.tsx");
  const banned = [
    [/#[0-9a-f]{3,8}\b/i, "a hex colour"],
    [/\b(?:rgba?|hsla?|oklch|oklab|lab|lch|color-mix)\(/, "a colour function"],
    [/\d(?:px|rem|em)\b/, "a px, rem or em length"],
    [/[\w:]-\d+\.5\b/, "a half step off the 4px grid"],
    [/\bstyle=\{/, "an inline style"],
    [/className="(?:[^"]*\s)?(?:text-(?:success|warning|danger|info|muted-foreground|faint)|pill|panel|label|prose|page|back-link|page-note|page-warning)(?=[\s"])/, "a legacy class"],
  ];
  for (const [path, source] of sources) {
    const name = path.slice("./".length);
    const code = source.replace(/\/\/.*$/gm, "").replace(/\/\*[\s\S]*?\*\//g, "");
    for (const [pattern, what] of banned) expect(code, `${name} has ${what}`).not.toMatch(pattern);
    expect(code, `${name} imports a legacy component`).not.toMatch(/components\/legacy\//);
  }
});
