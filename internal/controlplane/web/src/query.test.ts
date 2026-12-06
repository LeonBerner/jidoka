// What the screens share through the query client: an answer one screen loaded
// is shown by the next at once and asked again behind it, a write refreshes
// every screen that shows what it changed, and an answer that was true before a
// newer one never replaces it. Each is tried in the whole app, against the
// control plane mockApi stands in for.
import { expect, test, vi } from "vitest";
import React, { act } from "react";
import { JobPage } from "@/job/page";
import { connectFailure, listJobsFrom, mockApi } from "./test-api";
import { buttonNamed, click, deferred, eventually, navigate, openApp, query, queryAll, render } from "./test-dom";
import * as c from "./test-fixtures";

const { IdentityService, JobService, RunnerService, RunService, SetupService, JobState, JobListView } = c;
const now = new Date().toISOString();

// The install the app opens on: someone signed in, an empty fleet, and the
// runs that jobs have, which never have events.
function install() {
  return mockApi()
    .on(IdentityService.method.getAuthStatus, () => c.authStatus())
    .on(IdentityService.method.getMe, () => c.me())
    .on(SetupService.method.getSetup, () => c.getSetup())
    .on(RunnerService.method.listRunners, () => ({ runners: [], queue: { waiting: 0 } }))
    .on(RunService.method.listRunEvents, () => c.runEvents());
}

const board = (api: ReturnType<typeof install>) => api.calls(JobService.method.listJobs).filter(call => call.request.view === JobListView.BOARD);
const cards = () => queryAll("[data-job-card]").map(card => card.textContent);

test("Jobs, a job and back shows the Jobs from the cache at once, and asks for them again behind it", async () => {
  let title = "Center the toasts";
  const reopened = deferred<void>();
  let hold = false;
  const api = install()
    .on(JobService.method.listJobs, async (request, call) => {
      if (hold) await reopened.promise;
      return listJobsFrom([c.job({ id: "j_1", title, state: JobState.RUNNING, repository: "owner/repo", pipeline: "coding", createdAt: now, updatedAt: now })])(request, call);
    })
    .on(JobService.method.getJob, () => c.getJob({ job: c.job({ id: "j_1", title, state: JobState.RUNNING, repository: "owner/repo", pipeline: "coding", createdAt: now, updatedAt: now }), runs: [c.run({ id: "run_1", state: c.RunState.RUNNING, startedAt: now })] }));
  await openApp("#/jobs");
  await eventually(() => expect(cards()).toHaveLength(1));
  expect(cards()[0]).toContain("Center the toasts");
  expect(board(api), "the board is asked for once").toHaveLength(1);

  // Open the job. Jobs leaves the screen, but not the cache.
  await click(query('a[href="#/jobs/j_1"]'));
  await eventually(() => expect(query("h1").textContent).toBe("Center the toasts"));

  // The title changes while Jobs is not on screen, and Jobs is asked for again slowly.
  title = "Center the toasts, and the banners";
  hold = true;
  await navigate("#/jobs");

  // The last answer is there at once, marked as refreshing, and nothing blank came between.
  expect(cards(), "the cached board shows before the new one has arrived").toHaveLength(1);
  expect(cards()[0], "with the title it had").not.toContain("and the banners");
  expect(document.querySelector("[data-jobs-skeleton]"), "no skeleton for what is already known").toBe(null);
  expect(query('[role="status"][aria-label="Refreshing Jobs"]').textContent).toBe("Refreshing");
  await eventually(() => expect(board(api), "and the board is asked for again").toHaveLength(2));

  // The new answer replaces it when it comes.
  await act(async () => reopened.resolve());
  await eventually(() => expect(cards()[0]).toMatch(/and the banners/));
  expect(document.querySelector('[aria-label="Refreshing Jobs"]')).toBe(null);
});

test("approving a gate updates the job page, the inbox count and the inbox, and every Jobs board it was on, without a reload", async () => {
  let state = JobState.WAITING;
  const gate = { step: "approve-prod", message: "Promote to production?", waitingSince: now };
  const gateJob = () => c.job({ id: "j_gate", title: "Promote the release", state, repository: "owner/repo", pipeline: "coding", createdBy: "alice", createdAt: now, updatedAt: now, ...(state === JobState.WAITING ? { gate } : {}) });
  const api = install()
    .on(JobService.method.listJobs, (request, call) => listJobsFrom([gateJob()])(request, call))
    .on(JobService.method.getJob, () => c.getJob({ job: gateJob(), runs: [c.run({ id: "run_1", state: state === JobState.WAITING ? c.RunState.WAITING : c.RunState.RUNNING, startedAt: now })] }))
    .on(JobService.method.approveGate, () => { state = JobState.RUNNING; return {}; });
  const inboxCount = () => document.querySelector('nav[aria-label="Primary"] [data-inbox-count]')?.textContent ?? "";
  const column = (name: string) => queryAll(`[aria-labelledby="board-${name}"] [data-job-card]`).length;

  // The Jobs board sees the gate waiting, and the inbox counts it.
  await openApp("#/jobs");
  await eventually(() => expect(cards()).toHaveLength(1));
  await eventually(() => expect(inboxCount()).toBe("1"));
  expect(column("running"), "the job is not running yet").toBe(0);

  // Open the job, and decide its gate there.
  await click(query('a[href="#/jobs/j_gate"]'));
  await eventually(() => expect(query("[data-gate]")));
  const reads = (method: Parameters<typeof api.calls>[0]) => api.calls(method).length;
  const jobReads = reads(JobService.method.getJob);
  const listReads = reads(JobService.method.listJobs);
  await click(buttonNamed("Approve", query("[data-gate]")));

  // Nothing waited for a poll: the job page, and the inbox the shell keeps, read the job again.
  await eventually(() => expect(document.querySelector("[data-gate]"), "the job page no longer asks").toBe(null));
  expect(query("[data-job-actions] [data-slot=status-badge]").textContent).toMatch(/Running/);
  await eventually(() => expect(inboxCount(), "the nav counts nothing waiting").toBe(""));
  expect(reads(JobService.method.getJob), "the job was read again once, by the write").toBe(jobReads + 1);
  expect(reads(JobService.method.listJobs), "and the inbox list with it").toBeGreaterThan(listReads);
  expect(api.writes()).toStrictEqual([["JobService/ApproveGate", { jobId: "j_gate" }]]);

  // The inbox shows the answer the shell already holds, and the board it was on reads it as running.
  await navigate("#/inbox");
  expect(query("h1").textContent).toBe("Inbox");
  expect(document.body.textContent).toMatch(/Nothing waits on you/);
  expect(document.querySelector("[data-inbox-gate]")).toBe(null);
  await navigate("#/jobs");
  await eventually(() => expect(column("running")).toBe(1));
  expect(column("review")).toBe(0);
});

// changed has the job's stream say that one more event was written, and waits
// for the page to ask for the job again.
async function changed(api: ReturnType<typeof install>) {
  const watching = () => api.streams(JobService.method.watchJob);
  await eventually(() => expect(watching()).toHaveLength(1));
  const before = api.calls(JobService.method.getJob).length;
  watching()[0].push({ seq: 1n, event: { seq: 1n, type: "job.changed" } });
  await eventually(() => expect(api.calls(JobService.method.getJob)).toHaveLength(before + 1));
}

test("an older answer cannot replace a newer one", async () => {
  const waiting = c.getJob({ job: c.job({ id: "j_1", title: "Promote the release", state: JobState.WAITING, gate: { step: "approve-prod", waitingSince: now }, createdAt: now, updatedAt: now }), runs: [c.run({ id: "run_1", state: c.RunState.WAITING, startedAt: now })] });
  const running = c.getJob({ job: c.job({ id: "j_1", title: "Promote the release", state: JobState.RUNNING, createdAt: now, updatedAt: now }), runs: [c.run({ id: "run_1", state: c.RunState.RUNNING, startedAt: now })] });
  const slow = deferred<c.GetJobResponse>();
  let reads = 0;
  let approved = false;
  const api = mockApi()
    .on(RunService.method.listRunEvents, () => c.runEvents())
    .on(JobService.method.approveGate, () => { approved = true; return {}; })
    .on(JobService.method.getJob, () => {
      reads += 1;
      if (reads === 2) return slow.promise;
      return approved ? running : waiting;
    });
  await render(React.createElement(JobPage, { jobID: "j_1" }));
  await eventually(() => query("[data-gate]"));

  // The job's stream says it changed, the page asks again, and the control plane is slow to answer: it still says waiting.
  await changed(api);
  expect(reads).toBe(2);

  // The gate is approved meanwhile, and the answer to that ask, the newer one, says running.
  await click(buttonNamed("Approve", query("[data-gate]")));
  await eventually(() => expect(query("[data-job-actions] [data-slot=status-badge]").textContent).toMatch(/Running/));

  // The slow answer arrives last and is true no longer. It does not put the gate back.
  await act(async () => slow.resolve(waiting));
  expect(document.querySelector("[data-gate]"), "the old answer does not bring the gate back").toBe(null);
  expect(query("[data-job-actions] [data-slot=status-badge]").textContent).toMatch(/Running/);
});

test("a read that failed shows its error, and an older answer arriving later does not hide it", async () => {
  const view = c.getJob({ job: c.job({ id: "j_1", title: "Promote the release", state: JobState.RUNNING, createdAt: now, updatedAt: now }), runs: [c.run({ id: "run_1", state: c.RunState.RUNNING, startedAt: now })] });
  const slow = deferred<c.GetJobResponse>();
  let reads = 0;
  const api = mockApi()
    .on(RunService.method.listRunEvents, () => c.runEvents())
    .on(JobService.method.cancelJob, () => ({}))
    .on(JobService.method.getJob, () => {
      reads += 1;
      if (reads === 1) return view;
      if (reads === 2) return slow.promise;
      return connectFailure("internal", "the control plane is struggling");
    });
  await render(React.createElement(JobPage, { jobID: "j_1" }));
  await eventually(() => query("[data-job-actions]"));
  await changed(api);
  expect(reads).toBe(2);

  // A change overtakes the slow read, and its read fails.
  await click(buttonNamed("Cancel job", query("[data-job-actions]")));
  await click(buttonNamed("Cancel job", query('[role="group"]')));
  await eventually(() => expect(query("[data-slot=error-banner]").textContent).toMatch(/the control plane is struggling/));

  // The slow read, which is older, then succeeds. The newer failure stays on screen.
  await act(async () => slow.resolve(view));
  expect(query("[data-slot=error-banner]").textContent).toMatch(/the control plane is struggling/);
});
