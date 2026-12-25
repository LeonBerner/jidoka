import { expect, onTestFinished, test } from "vitest";
import React, { act } from "react";
import { JobsPage } from "./jobs-page";
import * as c from "@/testing/fixtures";
import { connectFailure, listJobsFrom, mockApi } from "@/testing/api";
import { buttonNamed, click, drawFigures, eventually, found, press, query, queryAll, render, setValue, unmount, visit, staticHtml } from "@/testing/dom";

const { JobService, SetupService, JobState, JobListView, PullRequestState, MergeRisk, StepState, RunState, UserRole } = c;
const now = Date.now();
const at = (minutesAgo: number) => new Date(now - minutesAgo * 60_000).toISOString();
const job = (id: string, title: string, state: c.JobState, fields: Parameters<typeof c.job>[0] = {}) =>
  c.job({ id, title, state, repository: "acme/api", pipeline: "default", source: "web", createdBy: "alice", createdAt: at(30), updatedAt: at(30), ...fields });

const jobs = [
  job("j_gate", "Promote the release", JobState.WAITING, { gate: { step: "approve", waitingSince: at(40) }, source: "api", createdBy: "deploy-bot" }),
  job("j_review", "Review the schema change", JobState.PR_READY, { repository: "acme/web", source: "linear", pullRequest: { number: 7, state: PullRequestState.OPEN, url: "https://github.com/acme/web/pull/7" }, mergeGate: { risk: MergeRisk.HIGH }, updatedAt: at(20) }),
  job("j_failed", "Fix the flaky retry test", JobState.FAILED, { updatedAt: at(10) }),
  job("j_running", "Center the toasts", JobState.RUNNING, { createdAt: at(15) }),
  job("j_queued", "Upgrade the toolchain", JobState.QUEUED, { repository: "acme/web", createdBy: "bob" }),
  job("j_done", "Rename the settings route", JobState.DONE, { source: "schedule", createdBy: "weekly", pullRequest: { number: 5, state: PullRequestState.MERGED, url: "https://github.com/acme/api/pull/5" }, updatedAt: at(60) }),
  job("j_cancelled", "Drop the old tables", JobState.CANCELLED, { updatedAt: at(90) }),
];

const pipeline = ["checkout", "implement", "review"].map(name => c.pipelineStep({ name }));
const details: Record<string, c.GetJobResponse> = {
  j_running: c.getJob({ job: jobs[3], steps: pipeline, runs: [c.run({ id: "run_1", state: RunState.RUNNING, runner: "build-01" })] }),
  j_failed: c.getJob({ job: jobs[2], steps: pipeline, runs: [c.run({ id: "run_2", state: RunState.FAILED, runner: "build-02", steps: [{ name: "checkout" }, { name: "implement", state: StepState.FAILED }] })] }),
};

function serve(list: c.Job[] = jobs) {
  return mockApi()
    .on(JobService.method.listJobs, listJobsFrom(list))
    .on(SetupService.method.listRepositories, () => c.listRepositories([...new Set(list.map(item => item.repository))]))
    .on(JobService.method.getJob, ({ jobId }) => details[jobId] ?? c.getJob({ job: list.find(item => item.id === jobId), steps: pipeline }));
}

const runners = [c.runner({ name: "build-01", jobs: [{ jobId: "j_running", step: "implement", stepStartedAt: at(3), action: "Run go test ./..." }] })];
const page = (props: Partial<React.ComponentProps<typeof JobsPage>> = {}) => React.createElement(JobsPage, { runners, me: c.me({ tokenName: "alice" }), ...props });

const rows = () => queryAll("[data-job-row]").map(row => row.dataset.jobRow);
const selectedRow = () => query("[data-job-row][data-selected]").dataset.jobRow;
const tab = (label: string) => found(queryAll('[aria-label="Views"] button').find(button => button.firstChild?.textContent === label), `tab ${label}`);
const count = (label: string) => query('[data-slot="segmented-count"]', tab(label)).textContent;
const chip = (label: string) => query<HTMLSelectElement>(`[aria-label="Filters"] select[aria-label="${label}"]`);
const preview = () => query("[data-job-preview]");
const link = (id: string) => query<HTMLAnchorElement>(`[data-job-row="${id}"] a[data-job-title]`);

const pick = (id: string) => act(async () => link(id).dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true, detail: 1, button: 0 })));

async function showJobs(props: Partial<React.ComponentProps<typeof JobsPage>> = {}) {
  await render(page(props));
  await eventually(() => expect(rows().length).toBeGreaterThan(0));
}

test("the list asks once for every job that has not ended and the latest that have, and shows them in groups", async () => {
  const api = serve();
  await showJobs();
  expect(api.calls(JobService.method.listJobs).map(call => call.request.view)).toStrictEqual([JobListView.BOARD]);
  expect(api.calls(JobService.method.listJobs)[0].request.doneLimit).toBe(50);
  expect(queryAll("[data-job-group] h2").map(heading => heading.textContent)).toStrictEqual(["Needs a person2", "Failed1", "On the line2", "Finished2"]);
  expect(rows()).toStrictEqual(["j_gate", "j_review", "j_failed", "j_running", "j_queued", "j_done", "j_cancelled"]);

  const review = query('[data-job-row="j_review"]');
  expect(query("a[data-job-title]", review).getAttribute("href")).toBe("#/jobs/j_review");
  expect(query('[data-slot="status-icon"]', review).getAttribute("aria-label"), "the state is said, not only drawn").toBe("Needs you");
  expect(query("[data-job-meta]", review).textContent).toBe("j_reviewacme/webdefaultLinear");
  expect(query(".pr-chip", review).getAttribute("href")).toBe("https://github.com/acme/web/pull/7");
  expect(query(".risk-badge", review).textContent).toBe("High");
  expect(query('[data-job-row="j_done"] [data-slot="status-icon"]').getAttribute("aria-label")).toBe("Merged");
});

test("each view counts its jobs and narrows the list, and every filter narrows every view", async () => {
  serve();
  await showJobs();
  expect(["All", "Started by me", "Needs a person", "On the line", "Failed", "From automations"].map(count)).toStrictEqual(["7", "4", "2", "2", "1", "1"]);

  await click(tab("Started by me"));
  expect(tab("Started by me").getAttribute("aria-pressed")).toBe("true");
  expect(rows()).toStrictEqual(["j_review", "j_failed", "j_running", "j_cancelled"]);

  await setValue(chip("Project"), "acme/web");
  expect(rows()).toStrictEqual(["j_review"]);
  expect(["All", "Started by me", "Needs a person", "On the line", "Failed", "From automations"].map(count), "a view counts within the filters").toStrictEqual(["2", "1", "1", "1", "0", "0"]);
  expect(query('[data-filter="project"] > span').textContent, "the chip names the value it keeps").toBe("Project: acme/web");

  await click(tab("All"));
  await setValue(chip("Project"), "");
  for (const [label, value, shown] of [["Source", "schedule", ["j_done"]], ["Started by", "bob", ["j_queued"]], ["State", "running", ["j_running"]], ["State", "cancelled", ["j_cancelled"]], ["Pipeline", "default", rows()]] as const) {
    await setValue(chip(label), value);
    expect(rows(), `${label} ${value}`).toStrictEqual(shown);
    await setValue(chip(label), "");
  }
  expect(chip("Harness").disabled, "no job asked for a harness, so there is none to choose").toBe(true);
});

test("Save view keeps the view and filters under a name in this browser, and Remove view drops it", async () => {
  serve();
  await showJobs();
  expect(queryAll("button").some(button => button.textContent === "Save view"), "with no filter there is nothing to save").toBe(false);

  await click(tab("Failed"));
  await setValue(chip("Project"), "acme/api");
  await click(buttonNamed("Save view"));
  const name = query<HTMLInputElement>('input[aria-label="View name"]');
  expect(name.value, "it offers a name").toBe("Failed, acme/api");
  await setValue(name, "API failures");
  await act(async () => { query<HTMLFormElement>("[data-job-views] form").requestSubmit(); });
  expect(tab("API failures").getAttribute("aria-pressed")).toBe("true");
  expect(count("API failures")).toBe("1");
  expect(JSON.parse(localStorage.getItem("jidoka-jobs-views") ?? "[]")).toMatchObject([{ label: "API failures", view: "failed", filters: { project: "acme/api" } }]);

  await unmount();
  sessionStorage.clear();
  await showJobs();
  expect(chip("Project").value).toBe("");
  await click(tab("API failures"));
  expect(chip("Project").value).toBe("acme/api");
  expect(rows()).toStrictEqual(["j_failed"]);

  await click(buttonNamed("Remove view"));
  expect(queryAll('[aria-label="Views"] button').map(button => button.firstChild?.textContent)).not.toContain("API failures");
  expect(localStorage.getItem("jidoka-jobs-views")).toBe("[]");
});

test("J and K move the selection and the preview follows it, and Enter opens the job selected", async () => {
  serve();
  await showJobs();
  expect(selectedRow(), "the first job is selected to start with").toBe("j_gate");
  await eventually(() => expect(query("h2", preview()).textContent).toBe("Promote the release"));

  await press(document.body, "j");
  await press(document.body, "j");
  expect(selectedRow()).toBe("j_failed");
  expect(document.activeElement, "the row's link takes the focus").toBe(link("j_failed"));
  expect(link("j_failed").getAttribute("aria-current")).toBe("true");
  await eventually(() => expect(query("h2", preview()).textContent).toBe("Fix the flaky retry test"));
  expect(queryAll("[data-preview-steps] li", preview()).map(step => [step.dataset.step, step.dataset.state])).toStrictEqual([["checkout", "succeeded"], ["implement", "failed"], ["review", "skipped"]]);

  await press(document.body, "k");
  expect(selectedRow()).toBe("j_review");
  for (let i = 0; i < 10; i++) await press(document.body, "j");
  expect(selectedRow(), "J stops at the last job").toBe("j_cancelled");

  await press(document.body, "Enter");
  expect(window.location.hash).toBe("#/jobs/j_cancelled");
});

test("a key pressed in a field types, and Enter on a control is the control's", async () => {
  serve();
  await showJobs();
  await press(chip("Project"), "j");
  expect(selectedRow()).toBe("j_gate");
  window.location.hash = "#/jobs";
  await press(tab("Failed"), "Enter");
  expect(window.location.hash).toBe("#/jobs");
});

test("clicking a row shows it in the preview, and clicking it again opens it", async () => {
  serve();
  await showJobs();
  expect(await pick("j_running"), "the first click stays on the list").toBe(false);
  expect(selectedRow()).toBe("j_running");
  await eventually(() => expect(query("h2", preview()).textContent).toBe("Center the toasts"));
  expect(query("[data-preview-now]", preview()).textContent, "it says what the running job's agent is doing").toBe("implementRun go test ./...");
  expect(query('a[href="#/jobs/j_running"]', preview()).textContent).toMatch(/^Open job/);
  expect(await pick("j_running"), "a click on the row shown opens the job").toBe(true);

  const followed = await act(async () => link("j_done").dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true, detail: 1, metaKey: true })));
  expect(followed, "a click that opens a new tab is the browser's").toBe(true);
  expect(selectedRow()).toBe("j_running");
});

test("a queued job says why it waits beside the list", async () => {
  const held = job("j_held", "Held back", JobState.QUEUED);
  details.j_held = c.getJob({ job: held, steps: pipeline, wait: c.queueWait({ case: "projectCap", value: { repository: "acme/api", cap: 2, held: 2 } }) });
  onTestFinished(() => { delete details.j_held; });
  serve([held, job("j_next", "Next for a runner", JobState.QUEUED, { createdAt: at(40) }), jobs[3]]);
  await showJobs();
  await pick("j_held");
  await eventually(() => expect(queryAll("[data-why-it-waits] [data-wait-reason]", preview()).map(row => row.textContent)).toStrictEqual(["acme/api is at its project cap: its jobs hold 2 of 2 placesIt starts when one of the project’s jobs stops"]));
  expect(query("[data-why-it-waits] a", preview()).getAttribute("href")).toBe("#/runners");
  await pick("j_next");
  await eventually(() => expect(query("h2", preview()).textContent).toBe("Next for a runner"));
  expect(query("[data-why-it-waits] [data-wait-clear]", preview()).textContent, "a job nothing holds back says a runner takes it").toBe("Nothing holds it back. A runner takes it within seconds.");
  await pick("j_running");
  await eventually(() => expect(query("h2", preview()).textContent).toBe("Center the toasts"));
  expect(preview().querySelector("[data-why-it-waits]"), "a running job does not wait").toBe(null);
});

test("a live job's row lights a lamp for each step, from its latest attempt and the step its runner is on", async () => {
  serve();
  await showJobs();
  await eventually(() => expect(query('[data-job-row="j_running"] [data-job-lamps]').getAttribute("aria-label")).toBe("Steps: checkout passed, implement running, review pending"));
  expect(queryAll('[data-job-row="j_running"] [data-slot="step-lamp"]').map(lamp => lamp.dataset.andon)).toStrictEqual(["done", "running", "queued"]);
  expect(query('[data-job-row="j_queued"] [data-job-lamps]').getAttribute("aria-label")).toBe("Steps: checkout pending, implement pending, review pending");
  expect(document.querySelector('[data-job-row="j_done"] [data-job-lamps]'), "a job that ended has no lamps").toBe(null);
});

test("Show older jobs asks for 50 more of the jobs that ended, up to the 200 the control plane sends", async () => {
  const ended = Array.from({ length: 260 }, (_, index) => job(`j_old_${index}`, `Old job ${index}`, JobState.DONE, { updatedAt: at(100 + index) }));
  const api = serve([jobs[0], ...ended]);
  await showJobs();
  expect(rows()).toHaveLength(51);
  expect(query("[data-older-jobs]").textContent).toMatch(/^Showing the 50 latest of 260 jobs that ended/);
  for (const limit of [100, 150, 200]) {
    await click(buttonNamed("Show older jobs"));
    await eventually(() => expect(rows()).toHaveLength(limit + 1));
  }
  expect(api.calls(JobService.method.listJobs).map(call => call.request.doneLimit)).toStrictEqual([50, 100, 150, 200]);
  expect(query("[data-older-jobs]").textContent).toBe("Showing the 200 latest of 260 jobs that ended");
});

const infra = "git.example.com/acme/infra";
const olderElsewhere = [
  ...Array.from({ length: 210 }, (_, index) => job(`j_api_${index}`, `API job ${index}`, JobState.DONE, { updatedAt: at(100 + index) })),
  job("j_infra", "Rotate the certificates", JobState.DONE, { repository: infra, source: "linear", updatedAt: at(5000) }),
];

test("the Project and Source filters go to the control plane, so an older job that ended shows", async () => {
  const api = serve(olderElsewhere);
  await showJobs();
  expect(rows()).not.toContain("j_infra");
  await eventually(() => expect([...chip("Project").options].map(option => option.value), "a project with no job loaded can be chosen").toContain(infra));

  await setValue(chip("Project"), infra);
  await eventually(() => expect(rows()).toStrictEqual(["j_infra"]));
  expect(api.calls(JobService.method.listJobs).at(-1)?.request).toMatchObject({ repository: infra, source: "", view: JobListView.BOARD, doneLimit: 50 });
  expect(document.querySelector("[data-older-jobs]"), "every job of that project shows").toBe(null);

  await setValue(chip("Project"), "");
  await setValue(chip("Source"), "linear");
  await eventually(() => expect(rows()).toStrictEqual(["j_infra"]));
  expect(api.calls(JobService.method.listJobs).at(-1)?.request).toMatchObject({ repository: "", source: "linear" });
});

test("with a Project filter, the note and Show older jobs are about that project", async () => {
  serve([...olderElsewhere, ...Array.from({ length: 60 }, (_, index) => job(`j_infra_${index}`, `Infra job ${index}`, JobState.DONE, { repository: infra, updatedAt: at(6000 + index) }))]);
  await showJobs();
  expect(query("[data-older-jobs]").textContent).toMatch(/^Showing the 50 latest of 271 jobs that ended/);
  await eventually(() => expect(chip("Project").options).toHaveLength(3));
  await setValue(chip("Project"), infra);
  await eventually(() => expect(query("[data-older-jobs]").textContent).toMatch(/^Showing the 50 latest of 61 jobs that ended/));
  await click(buttonNamed("Show older jobs"));
  await eventually(() => expect(rows()).toHaveLength(61));
  expect(document.querySelector("[data-older-jobs]")).toBe(null);
});

test("with a Project filter, a saved view of another project keeps its count", async () => {
  localStorage.setItem("jidoka-jobs-views", JSON.stringify([{ id: "v1", label: "Web jobs", view: "all", filters: { project: "acme/web" } }]));
  const api = serve();
  await showJobs();
  expect(count("Web jobs")).toBe("2");
  await setValue(chip("Project"), "acme/api");
  await eventually(() => expect(api.calls(JobService.method.listJobs).at(-1)?.request.repository).toBe("acme/api"));
  await eventually(() => expect(rows()).toHaveLength(5));
  expect(count("Web jobs")).toBe("2");
});

test("while the filtered answer is on its way the list shows what it has, and a failure says so until a retry", async () => {
  const pending: (() => void)[] = [];
  let fails = true;
  serve(olderElsewhere).on(JobService.method.listJobs, async (request, call) => {
    if (request.repository) {
      await new Promise<void>(resolve => pending.push(resolve));
      if (fails) return connectFailure("internal", "the filtered jobs failed");
    }
    return listJobsFrom(olderElsewhere)(request, call);
  });
  await showJobs();
  await eventually(() => expect(chip("Project").options).toHaveLength(3));

  await setValue(chip("Project"), "acme/api");
  await eventually(() => expect(pending).toHaveLength(1));
  expect(rows(), "the jobs loaded already stay").toHaveLength(50);
  expect(document.querySelector("[data-older-jobs]"), "the count of every project is not this project's").toBe(null);

  await setValue(chip("Project"), infra);
  await eventually(() => expect(pending).toHaveLength(2));
  expect(document.querySelector('[data-job-rows-skeleton][aria-busy="true"]'), "a list still on its way is not an empty one").toBeTruthy();
  expect(document.querySelector('[data-slot="empty-state"]')).toBe(null);
  await act(async () => pending.splice(0).forEach(resolve => resolve()));
  await eventually(() => expect(query('[data-slot="error-banner"]').textContent).toMatch(/the filtered jobs failed/));

  fails = false;
  await click(query('[data-slot="error-banner"] button'));
  await eventually(() => expect(pending).toHaveLength(1));
  await act(async () => pending.splice(0).forEach(resolve => resolve()));
  await eventually(() => expect(rows()).toStrictEqual(["j_infra"]));
  expect(document.querySelector('[data-slot="error-banner"]')).toBe(null);
});

test("the list lasts while a person opens a job and comes back, and a new tab starts with every job", async () => {
  serve();
  await showJobs();
  await click(tab("On the line"));
  await setValue(chip("Project"), "acme/api");
  await press(document.body, "j");
  expect(rows()).toStrictEqual(["j_running"]);

  await unmount();
  await showJobs();
  expect(tab("On the line").getAttribute("aria-pressed")).toBe("true");
  expect(chip("Project").value).toBe("acme/api");
  expect(selectedRow()).toBe("j_running");

  await unmount();
  sessionStorage.clear();
  await showJobs();
  expect(tab("All").getAttribute("aria-pressed")).toBe("true");
  expect(rows()).toHaveLength(jobs.length);
});

test("a view with nothing in it says so, and leads back to every job", async () => {
  serve(jobs.filter(item => item.state !== JobState.FAILED));
  await showJobs();
  await click(tab("Failed"));
  expect(query('[data-slot="empty-state"]').textContent).toMatch(/^No jobs in this view/);
  expect(document.querySelector('[data-slot="empty-state"] [data-slot="figure"]'), "a narrowed list is not an empty one, so it has no figure").toBe(null);
  await click(buttonNamed("Show all jobs"));
  expect(tab("All").getAttribute("aria-pressed")).toBe("true");

  await setValue(chip("Started by"), "bob");
  await setValue(chip("Project"), "acme/api");
  await click(buttonNamed("Clear filters", query('[data-slot="empty-state"]')));
  expect(rows()).toHaveLength(jobs.length - 1);
});

test("before the first job, the list draws its conveyor, says where jobs come from, and offers New job to whoever may start one", async () => {
  drawFigures();
  serve([]);
  for (const role of [UserRole.ADMIN, UserRole.MEMBER, UserRole.VIEWER]) {
    await render(page({ role }));
    await eventually(() => expect(query('[data-slot="empty-state"] h2').textContent).toBe("No jobs yet"));
    await eventually(() => query('[data-slot="empty-state"] [data-hairline="line"] svg'));
    expect(query('[data-slot="empty-state"]').textContent).toMatch(/POST \/jidoka\/run/);
    expect(Boolean(document.querySelector('[data-slot="empty-state"] a[href="#/new"]')), `${role} may start a job`).toBe(role !== UserRole.VIEWER);
    expect(query('[data-slot="empty-state"]').textContent.includes("your own forge account may read"), `${role} may have jobs hidden`).toBe(role !== UserRole.ADMIN);
    await unmount();
  }
});

test("Jobs says why its list did not load, and Retry loads it", async () => {
  let calls = 0;
  mockApi()
    .on(c.JobService.method.listJobs, () => {
      calls += 1;
      if (calls === 1) return connectFailure("internal", "jobs fetch failed");
      return c.listJobs({ doneTotal: 0 });
    })
    .on(c.SetupService.method.listRepositories, () => c.listRepositories());
  visit("#/jobs");

  await render(React.createElement(JobsPage, { runners: [] }));
  await eventually(() => expect(document.querySelector('[data-page="jobs"] [data-slot="error-banner"][role="alert"]')?.textContent || "").toMatch(/jobs fetch failed/));
  await click(query('[data-slot="error-banner"] button'));
  await eventually(() => expect(document.querySelector('[data-slot="error-banner"]')).toBe(null));
});

test("Jobs holds the list's shape on a cold load, and keeps its rows while it asks for older jobs", async () => {
  const now = new Date().toISOString();
  const makeJob = (id: string, state = c.JobState.DONE) => c.job({ id, title: `Job ${id}`, repository: "owner/repo", pipeline: "default", state, source: "linear", createdAt: now, updatedAt: now });
  const { QUEUED, DONE } = c.JobState;
  const pending: { asked: c.ListJobsRequest; resolve: (reply: c.ListJobsResponse) => void }[] = [];
  mockApi()
    .on(JobService.method.listJobs, asked => new Promise(resolve => { pending.push({ asked, resolve }); }))
    .on(JobService.method.getJob, ({ jobId }) => c.getJob({ job: makeJob(jobId, QUEUED) }));

  await render(React.createElement(JobsPage, { runners: [] }));

  expect(document.querySelector("[data-jobs-skeleton][role='status'][aria-busy='true']")).toBeTruthy();
  expect(document.querySelectorAll("[data-jobs-skeleton] [data-skeleton-row]").length).toBe(6);

  await eventually(() => expect(pending).toHaveLength(1));
  await act(async () => found(pending.pop()).resolve(c.listJobs({ jobs: [makeJob("j_1", QUEUED), makeJob("j_2")], total: 4, hasMore: true, doneTotal: 3, doneLimit: 1 })));
  await eventually(() => expect(document.querySelectorAll("[data-job-row]").length).toBe(2));
  expect(document.querySelector("[data-jobs-skeleton]")).toBe(null);

  await click(buttonNamed("Show older jobs"));
  await eventually(() => expect(pending.map(({ asked }) => asked.doneLimit)).toStrictEqual([100]));
  expect(document.querySelectorAll("[data-job-row]").length, "the rows stay while older jobs load").toBe(2);
  expect(buttonNamed("Show older jobs").disabled).toBe(true);
  await act(async () => found(pending.pop()).resolve(c.listJobs({ jobs: [makeJob("j_1", QUEUED), makeJob("j_2"), makeJob("j_3"), makeJob("j_4")], total: 4, doneTotal: 3, doneLimit: 100 })));
  await eventually(() => expect(document.querySelectorAll("[data-job-row]").length).toBe(4));
});

test("a running job shows the step it is on, how long it has run and what its agent is doing", () => {
  const minutesAgo = (minutes: number) => new Date(Date.now() - minutes * 60000).toISOString();
  const running = c.job({ id: "j_1", title: "Center the toasts", repository: "owner/repo", pipeline: "default", state: JobState.RUNNING, createdAt: minutesAgo(9), updatedAt: minutesAgo(1) });
  const detail = c.getJob({ job: running, steps: ["checkout", "work", "publish"].map(name => c.pipelineStep({ name })), runs: [c.run({ id: "run_1", state: RunState.RUNNING, runner: "runner-1" })] });
  const progress = c.runnerJob({ runId: "run_1", jobId: "j_1", startedAt: minutesAgo(9), step: "work", stepStartedAt: minutesAgo(7), action: "Run go test ./..." });
  const jobs = (on: typeof progress) => staticHtml(React.createElement(JobsPage, { runners: [c.runner({ name: "runner-1", jobs: [on] })] }), answered => {
    answered(JobService.method.listJobs, { jobs: [running], total: 1 }, { view: JobListView.BOARD, doneLimit: 50 });
    answered(JobService.method.getJob, detail, { jobId: "j_1" });
  });

  const live = jobs(progress);
  expect(live).toMatch(/<li data-step="work" data-state="running"[^>]*>.*?<span[^>]*>7m \ds<\/span><\/li>/);
  expect(live).toMatch(/data-preview-now="true"[^>]*><code[^>]*>work<\/code><span[^>]*title="Run go test \.\/\.\.\.">Run go test \.\/\.\.\.<\/span>/);
  expect(live, "its row lights its steps").toMatch(/data-job-lamps="true" role="img" aria-label="Steps: checkout passed, work running, publish pending"/);
  expect(live, "its state icon is the one thing that moves").toMatch(/<li data-job-row="j_1" data-state="running"[^>]*><svg[^>]*animate-spin-running/);

  const quiet = jobs({ ...progress, step: "", action: "" });
  expect(quiet, "a job with no progress yet shows none").not.toMatch(/data-preview-now/);
});
