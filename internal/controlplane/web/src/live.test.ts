// How a change reaches the screen with no polling: the app's two streams to the
// control plane, what each says, and what the app does when one breaks. Each is
// tried in the whole app or on the job page, against the streams mockApi opens.
import { expect, onTestFinished, test, vi } from "vitest";
import React, { act } from "react";
import { JobPage } from "@/job/page";
import { connectFailure, listJobsFrom, mockApi } from "./test-api";
import { eventually, navigate, openApp, query, queryAll, render, signedOut, unmount } from "./test-dom";
import * as c from "./test-fixtures";

const { IdentityService, InsightsService, JobService, RunnerService, RunService, SetupService, JobState, JobListView, RunState } = c;
const now = new Date().toISOString();

// The install the app opens on: someone signed in, an empty fleet, and the jobs
// the test keeps in `jobs`, which a test changes as the control plane would.
function install(jobs: c.Job[], details: Record<string, c.GetJobResponse> = {}) {
  return mockApi()
    .on(IdentityService.method.getAuthStatus, () => c.authStatus())
    .on(IdentityService.method.getMe, () => c.me())
    .on(SetupService.method.getSetup, () => c.getSetup())
    .on(RunnerService.method.listRunners, () => ({ runners: [], queue: { waiting: 0 } }))
    .on(RunService.method.listRunEvents, () => c.runEvents())
    .on(InsightsService.method.getStats, () => ({}))
    .on(JobService.method.listJobs, (request, call) => listJobsFrom(jobs)(request, call))
    .on(JobService.method.getJob, ({ jobId }) => details[jobId] ?? c.getJob({ job: jobs.find(job => job.id === jobId) }));
}
type Api = ReturnType<typeof install>;

const job = (id: string, title: string, state: c.JobState, extra: c.Friendly<typeof c.JobSchema> = {}) =>
  c.job({ id, title, state, repository: "owner/repo", pipeline: "coding", createdAt: now, updatedAt: now, ...extra });

const listed = (api: Api) => api.calls(JobService.method.listJobs).filter(call => call.request.view === JobListView.BOARD);
const group = (name: string) => queryAll(`[data-job-group="${name}"] [data-job-row]`).map(row => `${row.dataset.state} ${query("[data-job-title]", row).textContent}`);
const watchJobs = (api: Api) => api.streams(JobService.method.watchJobs);
const watchJob = (api: Api) => api.streams(JobService.method.watchJob);

// quiet is the time it takes for everything the app was told to have been read.
const quiet = () => new Promise(resolve => setTimeout(resolve, 400));

test("a change to a job reaches the jobs list in a second, with no poll, and the row shows its new state", async () => {
  const jobs = [job("j_1", "Center the toasts", JobState.RUNNING)];
  const api = install(jobs);
  await openApp("#/jobs");
  await eventually(() => expect(group("on_the_line")).toHaveLength(1));
  await eventually(() => expect(watchJobs(api)).toHaveLength(1));
  expect(api.calls(JobService.method.watchJobs).map(call => call.wire), "the app watches every job").toStrictEqual([{}]);
  expect(group("finished")).toHaveLength(0);

  jobs[0] = job("j_1", "Center the toasts", JobState.DONE);
  const asked = Date.now();
  watchJobs(api)[0].push({ jobId: "j_1" });
  await eventually(() => expect(group("finished")).toHaveLength(1));
  expect(group("finished")[0]).toContain("Center the toasts");
  expect(group("on_the_line"), "and it left the group it was in").toHaveLength(0);
  expect(Date.now() - asked, "in under a second").toBeLessThan(1000);
});

test("the first message of a stream reads again what the stream covers", async () => {
  const jobs = [job("j_1", "Center the toasts", JobState.QUEUED)];
  const api = install(jobs);
  await openApp("#/jobs");
  await eventually(() => expect(group("on_the_line")).toStrictEqual(["queued Center the toasts"]));
  await eventually(() => expect(watchJobs(api)).toHaveLength(1));
  const reads = () => listed(api).length;
  const before = reads();

  // The job started between the list's read and the stream's first message.
  jobs[0] = job("j_1", "Center the toasts", JobState.RUNNING);
  watchJobs(api)[0].push({});
  await eventually(() => expect(group("on_the_line")).toStrictEqual(["running Center the toasts"]));
  expect(reads(), "the list was read once more").toBe(before + 1);
});

test("a burst of changes to one job, heard on both streams, is read once", async () => {
  const parent = job("j_parent", "Ship billing", JobState.RUNNING);
  const api = install([parent], { j_parent: c.getJob({ job: parent, children: [c.child({ id: "j_child", title: "Smoke test", state: JobState.RUNNING })] }) });
  await openApp("#/jobs/j_parent");
  await eventually(() => expect(query("h1").textContent).toBe("Ship billing"));
  await eventually(() => { expect(watchJobs(api)).toHaveLength(1); expect(watchJob(api)).toHaveLength(1); });
  await quiet();
  const reads = () => api.calls(JobService.method.getJob).length;
  const before = reads();

  // The job's own stream and the app's both say so, three times.
  for (let i = 1n; i <= 3n; i++) {
    watchJobs(api)[0].push({ jobId: "j_parent" });
    watchJob(api)[0].push({ seq: i, event: { seq: i, type: "job.updated" } });
  }
  await eventually(() => expect(reads()).toBeGreaterThan(before));
  await quiet();
  expect(reads(), "one read of the job answers all six").toBe(before + 1);
});

test("a change to a child or a parent reads the job that mentions it, and no other", async () => {
  const parent = job("j_parent", "Ship billing", JobState.RUNNING);
  const child = job("j_child", "Smoke test", JobState.RUNNING, { parentId: "j_parent" });
  const api = install([parent, child], {
    j_parent: c.getJob({ job: parent, children: [c.child({ id: "j_child", title: "Smoke test", state: JobState.RUNNING })] }),
    j_child: c.getJob({ job: child }),
  });
  await openApp("#/jobs/j_parent");
  await eventually(() => expect(query("h1").textContent).toBe("Ship billing"));
  await eventually(() => expect(watchJobs(api)).toHaveLength(1));
  await quiet();
  const reads = (jobId: string) => api.calls(JobService.method.getJob).filter(call => call.request.jobId === jobId).length;
  const before = reads("j_parent");

  watchJobs(api)[0].push({ jobId: "j_child" });
  await eventually(() => expect(reads("j_parent"), "the parent shows its child's state").toBe(before + 1));

  // A job the page does not mention is not read, however often it changes.
  watchJobs(api)[0].push({ jobId: "j_elsewhere" });
  await quiet();
  expect(reads("j_parent")).toBe(before + 1);
  expect(reads("j_elsewhere")).toBe(0);
});

test("a run named by the job's stream reads that run's events from the cursor the page holds", async () => {
  const running = job("j_1", "Center the toasts", JobState.RUNNING);
  const sent: c.RunEvent[] = [c.processOutput("one\n"), c.processOutput("two\n")];
  const api = install([running], { j_1: c.getJob({ job: running, runs: [c.run({ id: "run_1", state: RunState.RUNNING, startedAt: now })] }) })
    .on(RunService.method.listRunEvents, ({ afterCursor }) => c.runEvents({ events: sent.slice(Number(afterCursor)), nextCursor: BigInt(sent.length) }));
  await render(React.createElement(JobPage, { jobID: "j_1" }));
  await eventually(() => expect(api.calls(RunService.method.listRunEvents)).toHaveLength(1));
  await eventually(() => expect(watchJob(api)).toHaveLength(1));
  const asked = () => api.calls(RunService.method.listRunEvents).map(call => call.wire);
  expect(asked()).toStrictEqual([{ runId: "run_1" }]);

  sent.push(c.processOutput("three\n"));
  watchJob(api)[0].push({ seq: 1n, runId: "run_1" });
  await eventually(() => expect(asked()).toHaveLength(2));
  expect(asked()[1], "it asks only for what follows the last event it has").toStrictEqual({ runId: "run_1", afterCursor: "2" });
  expect(api.calls(JobService.method.getJob), "output moves no job, so the job is not read again").toHaveLength(1);
});

test("with nothing on the streams, time makes no read of a job, a run or the stats", async () => {
  vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
  onTestFinished(() => { vi.useRealTimers(); });
  const running = job("j_1", "Center the toasts", JobState.RUNNING);
  const api = install([running], { j_1: c.getJob({ job: running, runs: [c.run({ id: "run_1", state: RunState.RUNNING, startedAt: now })] }) });
  await openApp("#/jobs/j_1");
  await eventually(() => expect(api.calls(RunService.method.listRunEvents)).toHaveLength(1));
  await navigate("#/insights");
  await eventually(() => expect(api.calls(InsightsService.method.getStats).map(call => call.request.days)).toStrictEqual([30, 60]));
  await navigate("#/jobs");
  await eventually(() => expect(listed(api)).toHaveLength(1));
  await navigate("#/jobs/j_1");
  await eventually(() => expect(watchJob(api).length).toBeGreaterThan(0));
  await quiet();
  const counts = () => [api.calls(JobService.method.listJobs).length, api.calls(JobService.method.getJob).length, api.calls(RunService.method.listRunEvents).length, api.calls(InsightsService.method.getStats).length];
  const before = counts();

  // Far past the longest interval the screens used to poll at, 15 seconds.
  await act(async () => { await vi.advanceTimersByTimeAsync(10 * 60_000); });
  expect(counts()).toStrictEqual(before);
});

test("a heartbeat, which keeps a quiet stream open behind a proxy, reads nothing", async () => {
  const running = job("j_1", "Center the toasts", JobState.RUNNING);
  const api = install([running], { j_1: c.getJob({ job: running, runs: [c.run({ id: "run_1", state: RunState.RUNNING, startedAt: now })] }) });
  await openApp("#/jobs/j_1");
  await eventually(() => expect(api.calls(RunService.method.listRunEvents)).toHaveLength(1));
  await eventually(() => { expect(watchJobs(api)).toHaveLength(1); expect(watchJob(api)).toHaveLength(1); });
  await quiet();
  const counts = () => [api.calls(JobService.method.listJobs).length, api.calls(JobService.method.getJob).length, api.calls(RunService.method.listRunEvents).length, api.calls(InsightsService.method.getStats).length];
  const before = counts();

  watchJobs(api)[0].push({ heartbeat: true });
  watchJob(api)[0].push({ seq: 0n, heartbeat: true });
  await quiet();
  expect(counts()).toStrictEqual(before);
  expect(watchJobs(api)[0].open && watchJob(api)[0].open, "and both streams stay open").toBe(true);
});

test("after a stream breaks, the job's stream opens again from the last event it carried, with a growing pause", async () => {
  vi.useFakeTimers();
  onTestFinished(() => { vi.useRealTimers(); });
  const running = job("j_1", "Center the toasts", JobState.RUNNING);
  const api = install([running]);
  const pass = (millis: number) => act(async () => { await vi.advanceTimersByTimeAsync(millis); });
  const opened = () => api.calls(JobService.method.watchJob).map(call => call.wire);
  await render(React.createElement(JobPage, { jobID: "j_1" }));
  await pass(0);
  expect(opened(), "the first stream asks for nothing before now").toStrictEqual([{ jobId: "j_1" }]);

  // It starts after event 5, and carries 6 and 7.
  const [first] = watchJob(api);
  first.push({ seq: 5n });
  first.push({ seq: 6n, event: { seq: 6n, type: "job.updated" } });
  first.push({ seq: 7n, event: { seq: 7n, type: "job.updated" } });
  await pass(0);
  first.fail("unavailable", "the proxy closed the stream");
  await pass(999);
  expect(opened(), "the pause is a second").toHaveLength(1);
  await pass(1);
  expect(opened(), "then it carries on from the last event, so none is missed or seen twice").toStrictEqual([{ jobId: "j_1" }, { jobId: "j_1", sinceSeq: "7" }]);

  // A stream that fails before it says anything waits twice as long, and again, up to half a minute.
  const waits: number[] = [];
  for (let attempt = 1; attempt <= 7; attempt++) {
    watchJob(api).at(-1)?.fail("unavailable", "still down");
    await pass(0);
    const count = opened().length;
    let waited = 0;
    while (opened().length === count && waited < 60_000) {
      await pass(500);
      waited += 500;
    }
    waits.push(waited);
  }
  expect(waits, "the pause doubles, and stops at half a minute").toStrictEqual([2000, 4000, 8000, 16_000, 30_000, 30_000, 30_000]);
  expect(opened().every(wire => wire.sinceSeq === undefined || wire.sinceSeq === "7"), "every try starts after the same event").toBe(true);

  // A message that comes through ends the run of failures, and the pause starts over.
  watchJob(api).at(-1)?.push({ seq: 7n });
  await pass(0);
  watchJob(api).at(-1)?.end();
  await pass(1000);
  expect(watchJob(api).at(-1)?.open, "a stream that ended cleanly opens again after a second").toBe(true);
  expect(opened().at(-1)).toStrictEqual({ jobId: "j_1", sinceSeq: "7" });
});

test("a hidden tab closes the streams, and showing it opens them again", async () => {
  let hidden = false;
  Object.defineProperty(document, "hidden", { configurable: true, get: () => hidden });
  onTestFinished(() => { Reflect.deleteProperty(document, "hidden"); });
  const setHidden = (value: boolean) => act(async () => {
    hidden = value;
    document.dispatchEvent(new Event("visibilitychange"));
  });
  const running = job("j_1", "Center the toasts", JobState.RUNNING);
  const api = install([running]);
  await openApp("#/jobs/j_1");
  await eventually(() => { expect(watchJobs(api)).toHaveLength(1); expect(watchJob(api)).toHaveLength(1); });
  expect(watchJobs(api)[0].open && watchJob(api)[0].open).toBe(true);

  await setHidden(true);
  expect(watchJobs(api)[0].open, "the app's stream is closed").toBe(false);
  expect(watchJob(api)[0].open, "and so is the job's").toBe(false);
  await quiet();
  expect(api.calls(JobService.method.watchJobs), "nothing opens a stream while the tab is hidden").toHaveLength(1);

  await setHidden(false);
  await eventually(() => { expect(watchJobs(api)).toHaveLength(2); expect(watchJob(api)).toHaveLength(2); });
  expect(watchJobs(api)[1].open && watchJob(api)[1].open).toBe(true);
});

test("a tab opened hidden opens no stream until it shows", async () => {
  let hidden = true;
  Object.defineProperty(document, "hidden", { configurable: true, get: () => hidden });
  onTestFinished(() => { Reflect.deleteProperty(document, "hidden"); });
  const api = install([job("j_1", "Center the toasts", JobState.RUNNING)]);
  await openApp("#/jobs");
  await eventually(() => expect(group("on_the_line")).toHaveLength(1));
  await quiet();
  expect(api.calls(JobService.method.watchJobs)).toHaveLength(0);

  await act(async () => {
    hidden = false;
    document.dispatchEvent(new Event("visibilitychange"));
  });
  await eventually(() => expect(watchJobs(api)).toHaveLength(1));
});

test("leaving the job page closes its stream", async () => {
  const api = install([job("j_1", "Center the toasts", JobState.RUNNING)]);
  await render(React.createElement(JobPage, { jobID: "j_1" }));
  await eventually(() => expect(watchJob(api)).toHaveLength(1));
  await unmount();
  expect(watchJob(api)[0].open).toBe(false);
});

test("a stream refused for lack of a sign-in signs the person out and is not opened again", async () => {
  vi.useFakeTimers();
  onTestFinished(() => { vi.useRealTimers(); });
  const api = install([job("j_1", "Center the toasts", JobState.RUNNING)])
    .refuse(JobService.method.watchJob, () => connectFailure("unauthenticated", "sign in"));
  await render(React.createElement(JobPage, { jobID: "j_1" }));
  await act(async () => { await vi.advanceTimersByTimeAsync(0); });
  await act(async () => { await vi.advanceTimersByTimeAsync(5 * 60_000); });
  expect(signedOut, "the sign-in screen is shown once").toHaveBeenCalledTimes(1);
  expect(api.calls(JobService.method.watchJob), "and the stream is not tried again").toHaveLength(1);
});

test("a stream that failed for a reason that will not change is not opened again", async () => {
  vi.useFakeTimers();
  onTestFinished(() => { vi.useRealTimers(); });
  const api = install([job("j_1", "Center the toasts", JobState.RUNNING)]);
  await render(React.createElement(JobPage, { jobID: "j_1" }));
  await act(async () => { await vi.advanceTimersByTimeAsync(0); });
  watchJob(api)[0].fail("not_found", "job j_1 not found");
  await act(async () => { await vi.advanceTimersByTimeAsync(5 * 60_000); });
  expect(api.calls(JobService.method.watchJob)).toHaveLength(1);
  expect(signedOut).not.toHaveBeenCalled();
});
