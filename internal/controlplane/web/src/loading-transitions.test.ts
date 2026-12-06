import { expect, test } from "vitest";
import React, { act } from "react";
import type { DescMessage, DescMethodUnary, MessageInitShape } from "@bufbuild/protobuf";
import { AutomationsPage } from "@/automations/automations-page";
import { DashboardPage } from "@/dashboard/dashboard-page";
import { JobPage } from "@/job/page";
import { JobsPage } from "@/jobs/jobs-page";
import { NewJobPage } from "@/new-job/new-job-page";
import { RunnersPage } from "@/runners/runners-page";

import * as c from "./test-fixtures";
import { connectFailure, mockApi, type Handler } from "./test-api";
import { buttonNamed, click, deferred, eventually, found, navigate, openApp, query, queryAll, render, selectTab, setValue } from "./test-dom";

const { AutomationService, IdentityService, InsightsService, JobService, PipelineService, RunnerService, RunService, SetupService, TeamService } = c;

test("App boot renders a layout-matched shell skeleton instead of a blank screen while checking session", async () => {
  localStorage.setItem("jidoka-jobs-view", "board");
  const authStatus = deferred<c.GetAuthStatusResponse>();
  const who = deferred<c.GetMeResponse>();
  const api = mockApi()
    .on(IdentityService.method.getAuthStatus, () => authStatus.promise)
    .on(IdentityService.method.getMe, () => who.promise)
    .on(SetupService.method.getSetup, () => c.getSetup())
    .on(RunnerService.method.listRunners, () => ({ runners: [], queue: { waiting: 0 } }))
    .on(JobService.method.listJobs, () => c.listJobs({ doneTotal: 0 }));

  await openApp("#/jobs");

  // Before the sign-in check resolves, boot shell skeleton renders instead of null.
  const booting = () => document.querySelector('[role="status"][aria-busy="true"]');
  await eventually(() => expect(booting()?.textContent || "").toMatch(/Loading Jidoka/));
  expect(document.querySelector('[data-slot="brand"]'), "the shell's mark shows while booting").toBeTruthy();
  expect(document.querySelectorAll('[data-slot="skeleton"]').length > 5).toBeTruthy();
  expect(document.querySelector("#token")).toBe(null);

  // Once the session is known but not yet who it is, the shell skeleton stays: a person who is signed in
  // never sees the sign-in screen flash by.
  await act(async () => authStatus.resolve(c.authStatus()));
  await eventually(() => expect(api.calls(IdentityService.method.getMe), "who it is is asked for").toHaveLength(1));
  expect(booting()?.textContent || "").toMatch(/Loading Jidoka/);
  expect(document.querySelector("[data-sign-in]"), "the sign-in screen does not flash by").toBe(null);

  await act(async () => who.resolve(c.me()));
  await eventually(() => expect(document.querySelector("h1")?.textContent).toBe("Jobs"));
  expect(booting()).toBe(null);
});

test("Dashboard renders skeletons + reserved header control on cold load, and preserves data with refreshing indicator on filter changes", async () => {
  const pending: { days: number; repository: string; resolve: () => void }[] = [];
  const makeStats = (days: number, repository: string) => c.stats({
    days,
    repository,
    repositories: ["owner/app", "owner/api"],
    jobs: { total: days === 7 ? 3 : 9, active: 0, done: days === 7 ? 3 : 8, failed: days === 7 ? 0 : 1, cancelled: 0 },
    runs: { total: days === 7 ? 3 : 10, succeeded: days === 7 ? 3 : 9, failed: days === 7 ? 0 : 1, cancelled: 0 },
    successRate: days === 7 ? 1 : 0.9,
    runTime: { median: 60_000, p90: 120_000 },
    waitTime: { median: 2_000, p90: 5_000 },
    tokens: 100_000,
    costUsd: 4.5,
    hasCost: true,
    daily: [{ day: "2026-11-28", jobs: days === 7 ? 1 : 3, succeeded: 1, opened: 1, merged: 1, costUsd: 1.5, hasCost: true, tokens: 10_000 }],
    pullRequests: { opened: 2, merged: 2, mergeRate: 1 },
    cycle: { merged: 2, reviewed: 1, toMerge: { median: 60_000, p90: 120_000 } },
    touches: { reviews: 1, perPullRequest: 0.5 },
  });
  mockApi().on(InsightsService.method.getStats, ({ days, repository }) => new Promise(resolve => {
    pending.push({ days, repository, resolve: () => resolve(makeStats(days, repository)) });
  }));

  await render(React.createElement(DashboardPage));

  // Cold load shows layout-matched skeleton and reserves repo-filter space; no bare Loading text or refresh spinner.
  const busy = () => document.querySelector('[role="tabpanel"][data-state="active"][aria-busy="true"]');
  expect(busy(), "the tab is busy while it loads").toBeTruthy();
  expect(query('[role="status"]', found(busy())).textContent).toBe("Loading the dashboard");
  expect(document.querySelector("p.page-note[role='status']")).toBe(null);
  expect(document.querySelector("header [data-repo-skeleton]"), "reserves repo filter width during cold load").toBeTruthy();
  expect(document.querySelector("[data-refresh]"), "no refresh indicator during cold load").toBe(null);
  // The skeleton is the final layout: the four figures keep their labels, and every chart and table keeps its title.
  expect(queryAll("[data-slot=stat] dt", found(busy())).map(label => label.textContent)).toStrictEqual(["PRs merged", "Cycle time", "Hands-free merges", "Jobs"]);
  expect(queryAll("[data-chart][aria-busy=true] h2", found(busy())).map(title => title.textContent)).toStrictEqual(["Pull requests per day", "Runs per day", "Jobs started per day", "Step runs per day", "By pipeline", "By repository", "By source"]);

  // Switching tabs during cold load switches skeleton layout cleanly.
  await selectTab("Spending");
  expect(queryAll("[data-slot=stat] dt", found(busy())).map(label => label.textContent)).toStrictEqual(["Total spend this month", "Spend (14 days)", "Cost per merged PR", "Tokens (14 days)"]);
  await selectTab("Overview");

  // Resolve initial 14-day stats.
  expect(pending.length).toBe(1);
  await act(async () => found(pending.shift()).resolve());
  await eventually(() => expect(document.querySelector('[data-tab="overview"]:not([aria-busy])')).toBeTruthy());
  expect(busy()).toBe(null);
  expect(document.querySelector("[data-repo-skeleton]")).toBe(null);
  expect(document.querySelector('select[aria-label="Repository"]')).toBeTruthy();
  expect(query('[data-tab="overview"] > [data-slot=stat-grid]').textContent).toMatch(/Jobs.*9/);

  // Switch time range to 7 days while request is held: previous data stays visible with refreshing indicator.
  await click(buttonNamed("7 days", query('[aria-label="Time range"]')));
  await eventually(() => expect(pending.length).toBe(1));
  expect(busy(), "filter change must not collapse to skeleton").toBe(null);
  expect(document.querySelector('[data-tab="overview"]'), "previous dashboard panel stays mounted").toBeTruthy();
  expect(query('[data-tab="overview"] > [data-slot=stat-grid]').textContent, "previous numbers remain visible").toMatch(/Jobs.*9/);
  expect(query('[data-tab="overview"]').getAttribute("data-refreshing")).toBe("true");
  expect(document.querySelector('[data-refresh][aria-label="Refreshing Dashboard"]')).toBeTruthy();

  // Resolve 7-day stats: numbers update and refreshing indicator clears.
  await act(async () => found(pending.shift()).resolve());
  await eventually(() => expect(query('[data-tab="overview"] > [data-slot=stat-grid]').textContent).toMatch(/Jobs.*3/));
  expect(document.querySelector("[data-refresh]")).toBe(null);
  expect(query('[data-tab="overview"]').getAttribute("data-refreshing")).toBe(null);

  // Change repository filter while request is held: previous data stays visible with refreshing indicator.
  await setValue(query<HTMLSelectElement>('select[aria-label="Repository"]'), "owner/app");
  await eventually(() => expect(pending.length).toBe(1));
  expect(pending[0].repository).toBe("owner/app");
  expect(document.querySelector('[data-tab="overview"]'), "repo filter change preserves previous panel").toBeTruthy();
  expect(document.querySelector('[data-refresh][aria-label="Refreshing Dashboard"]')).toBeTruthy();
  await act(async () => found(pending.shift()).resolve());
  await eventually(() => expect(document.querySelector("[data-refresh]")).toBe(null));
});

test("Jobs renders view-matched skeletons on cold load, never collapses on Board/List toggles, and preserves rows during filter/page fetches", async () => {
  localStorage.setItem("jidoka-jobs-view", "board");
  const now = new Date().toISOString();
  const makeJob = (id: string, state = c.JobState.DONE) => c.job({
    id,
    title: `Job ${id}`,
    repository: "owner/repo",
    pipeline: "default",
    state,
    source: "linear",
    createdAt: now,
    updatedAt: now,
  });
  const { QUEUED, DONE, FAILED } = c.JobState;
  const boardJobs = [makeJob("j_1", QUEUED), makeJob("j_2", DONE)];
  const listPage1 = [makeJob("j_1", QUEUED), makeJob("j_2", DONE), makeJob("j_3", FAILED)];
  const listPage2 = [makeJob("j_4", DONE)];
  const counts = { queued: 1, running: 0, done: 2, failed: 1, needsPerson: 0, cancelled: 0 };
  const jobsReply = (fields: Parameters<typeof c.listJobs>[0]) => c.listJobs({ counts, sources: ["linear"], ...fields });
  const pending: { asked: c.ListJobsRequest; resolve: (reply: c.ListJobsResponse) => void }[] = [];
  mockApi().on(JobService.method.listJobs, asked => new Promise(resolve => { pending.push({ asked, resolve }); }));

  await render(React.createElement(JobsPage, { runners: [], pageSize: 3 }));

  // Cold load on Board renders 4-column board skeleton instead of bare Loading jobs.
  expect(document.querySelector("[data-jobs-skeleton][data-view='board'][role='status'][aria-busy='true']")).toBeTruthy();
  expect(document.querySelector("p.page-note[role='status']")).toBe(null);
  expect(document.querySelectorAll("[data-jobs-skeleton] [data-skeleton-column]").length).toBe(4);

  // Toggling to List while still cold loading swaps to List skeleton, then back to Board.
  const showJobsAs = (view: "List" | "Board") => buttonNamed(view, query('[aria-label="Show jobs as"]'));
  await click(showJobsAs("List"));
  expect(document.querySelector("[data-jobs-skeleton][data-view='list'][role='status'][aria-busy='true']")).toBeTruthy();
  expect(document.querySelectorAll("[data-jobs-skeleton] [data-skeleton-row]").length).toBe(6);
  await click(showJobsAs("Board"));
  expect(document.querySelector("[data-jobs-skeleton][data-view='board'][role='status'][aria-busy='true']")).toBeTruthy();

  // Resolve latest Board load.
  await eventually(() => expect(pending.some(({ asked }) => asked.view === c.JobListView.BOARD)).toBeTruthy());
  const boardReq = found(pending.pop());
  pending.length = 0;
  await act(async () => boardReq.resolve(jobsReply({ jobs: boardJobs, total: 4, hasMore: true, doneTotal: 3 })));
  await eventually(() => expect(document.querySelectorAll("[data-job-card]").length).toBe(2));
  expect(document.querySelector("[data-jobs-skeleton]")).toBe(null);

  // Toggle Board -> List while List fetch is held: List renders immediately with preserved jobs (no blank collapse) + refreshing indicator.
  await click(showJobsAs("List"));
  await eventually(() => expect(pending.some(({ asked }) => asked.limit === 3 && !asked.offset)).toBeTruthy());
  expect(document.querySelector("[data-jobs-skeleton]")).toBe(null);
  expect(document.querySelectorAll("[data-job-row]").length, "List immediately projects loaded jobs with no blank collapse").toBe(2);
  expect(document.querySelector('[role="status"][aria-label="Refreshing Jobs"]')).toBeTruthy();
  expect(query("[data-jobs-body]").getAttribute("data-refreshing")).toBe("true");

  // Resolve List Page 1.
  await act(async () => found(pending.pop()).resolve(jobsReply({ jobs: listPage1, total: 4, hasMore: true })));
  await eventually(() => expect(document.querySelectorAll("[data-job-row]").length).toBe(3));
  expect(document.querySelector('[aria-label="Refreshing Jobs"]')).toBe(null);

  // Click Next page while Page 2 fetch is held: Page 1 rows stay visible with refreshing indicator.
  await click(buttonNamed("Next", query('nav[aria-label="Jobs pages"]')));
  await eventually(() => expect(pending.some(({ asked }) => asked.offset === 3)).toBeTruthy());
  expect(document.querySelectorAll("[data-job-row]").length, "previous page rows stay visible while next page loads").toBe(3);
  expect(document.querySelector('[role="status"][aria-label="Refreshing Jobs"]')).toBeTruthy();

  await act(async () => found(pending.pop()).resolve(jobsReply({ jobs: listPage2, total: 4, offset: 3, hasMore: false })));
  await eventually(() => expect(document.querySelectorAll("[data-job-row]").length).toBe(1));
  expect(document.querySelector('[aria-label="Refreshing Jobs"]')).toBe(null);

  // Toggle back List -> Board while Board revalidation is held: cached Board renders immediately with zero blank flash.
  await click(showJobsAs("Board"));
  expect(document.querySelectorAll("[data-job-card]").length, "cached Board snapshot renders immediately").toBe(2);
  expect(document.querySelector('[role="status"][aria-label="Refreshing Jobs"]')).toBeTruthy();

  // Apply quick filter Failed while request is held: previous Board stays visible with refreshing indicator.
  await click(query('[aria-label="Show jobs that are"] [data-value="failed"]'));
  await eventually(() => expect(pending.some(({ asked }) => asked.states.join() === String(FAILED))).toBeTruthy());
  expect(document.querySelectorAll("[data-job-card]").length, "previous cards stay visible while filter fetches").toBe(2);
  expect(document.querySelector('[role="status"][aria-label="Refreshing Jobs"]')).toBeTruthy();
});

test("Job detail and step log render layout-matched skeletons during cold loads", async () => {
  const now = new Date().toISOString();
  const detail = deferred<c.GetJobResponse>();
  const events = deferred<c.ListRunEventsResponse>();
  mockApi()
    .on(JobService.method.getJob, () => detail.promise)
    .on(RunService.method.listRunEvents, () => events.promise);

  await render(React.createElement(JobPage, { jobID: "j_99" }));

  // Cold load of job detail shows skeleton instead of bare Loading job.
  expect(document.querySelector('[data-job-page] a[href="#/jobs"]'), "the way back shows while the job loads").toBeTruthy();
  expect(document.querySelector("[data-job-skeleton][role='status'][aria-busy='true']")).toBeTruthy();
  expect(query("[data-job-skeleton] [data-slot=skeleton]").getAttribute("aria-hidden")).toBe("true");
  expect(document.querySelectorAll("[data-job-skeleton] [data-skeleton-node]").length).toBe(4);
  expect(document.querySelectorAll("[data-job-skeleton] [data-skeleton-step]").length).toBe(4);

  // Resolve job detail with a running run that has no stages yet -> step list renders skeleton while events load.
  await act(async () => detail.resolve(c.getJob({
    job: c.job({ id: "j_99", title: "Build skeletons", repository: "owner/repo", pipeline: "default", state: c.JobState.RUNNING, createdBy: "alice", createdAt: now, updatedAt: now }),
    steps: [c.pipelineStep({ name: "checkout" }), c.pipelineStep({ name: "implement" }), c.pipelineStep({ name: "publish" })],
    runs: [c.run({ id: "run_99", state: c.RunState.RUNNING, runner: "vm-1", startedAt: now })],
  })));
  await eventually(() => expect(document.querySelector("h1")?.textContent).toBe("Build skeletons"));
  expect(document.querySelector("[data-job-skeleton]")).toBe(null);
  expect(document.querySelector("[data-steps-skeleton][role='status'][aria-busy='true']")).toBeTruthy();
  expect(document.querySelectorAll("[data-steps-skeleton] [data-skeleton-step]").length).toBe(3);
  expect(document.querySelector("[data-attempt-note]"), "no bare Loading steps note while skeleton shows").toBe(null);

  // Resolve events -> step list replaces skeleton cleanly.
  await act(async () => events.resolve(c.runEvents({
    events: [c.stepStarted("checkout", now), c.processOutput("cloned\n")],
  })));
  await eventually(() => expect(document.querySelector("[data-steps-skeleton]")).toBe(null));
  expect(document.querySelector("[data-log]")?.textContent || "").toMatch(/cloned/);
});

test("Runners and NewJob render layout-matched skeletons and Runners reserves subtitle height", async () => {
  const pipelines = deferred<c.ListPipelinesResponse>();
  mockApi()
    .on(PipelineService.method.listPipelines, () => pipelines.promise)
    .on(SetupService.method.listRepositories, () => c.listRepositories(["owner/repo"]))
    .on(RunnerService.method.listRunners, () => ({ runners: [] }));

  await render(React.createElement(RunnersPage, { runners: [], queue: undefined, loaded: false, error: "" }));
  expect(document.querySelector("[data-runners-sub] [data-slot=skeleton]"), "Runners reserves subtitle geometry during cold load").toBeTruthy();
  expect(document.querySelector("[data-runners-skeleton][role='status'][aria-busy='true']")).toBeTruthy();
  expect(document.querySelectorAll("[data-runners-skeleton] [data-skeleton-row]").length).toBe(3);
  expect(document.querySelector("p.page-note[role='status']")).toBe(null);

  await render(React.createElement(NewJobPage));
  expect(document.querySelector("[data-new-job-skeleton][role='status'][aria-busy='true']")).toBeTruthy();
  expect(document.querySelector("[data-new-job-skeleton] [data-prompt-skeleton]"), "the skeleton holds the prompt's place").toBeTruthy();
  expect(query("h1").textContent, "the title shows while the form loads").toBe("New job");
  expect(document.querySelector("p.page-note[role='status']")).toBe(null);

  await act(async () => pipelines.resolve(c.listPipelines({ defaultPipeline: "ship", pipelines: [c.pipelineSpec({ name: "ship", steps: [{ name: "work" }] })] })));
  await eventually(() => expect(document.querySelector("#new-job-prompt")).toBeTruthy());
  expect(document.querySelector("[data-new-job-skeleton]")).toBe(null);
});

// automationsApi is the control plane for the Automations screen, where the choices a dialog offers answer when
// the test lets them, and fail while failOptions is set.
function automationsApi() {
  const options = { held: deferred<void>(), failing: true };
  const nightlyAudit = c.automation({
    name: "nightly-audit",
    spec: { repository: "owner/app", pipeline: "default", schedule: "0 9 * * 1-5", timezone: "UTC", prompt: "Audit dependencies." },
    editable: true,
  });
  mockApi()
    .on(AutomationService.method.listAutomations, () => c.listAutomations([nightlyAudit]))
    .on(SetupService.method.listRepositories, async () => {
      await options.held.promise;
      return options.failing ? connectFailure("internal", "repositories unavailable") : { repositories: ["owner/app", "owner/api"] };
    })
    .on(PipelineService.method.listPipelines, async () => {
      await options.held.promise;
      return options.failing ? connectFailure("internal", "pipelines unavailable") : { defaultPipeline: "default", pipelines: [{ name: "default" }, { name: "neon" }] };
    });
  return options;
}

test("RunAutomationDialog shows loading status on a cold open, surfaces a load error with Retry, and retries cleanly", async () => {
  const options = automationsApi();
  await render(React.createElement(AutomationsPage, { runners: [] }));
  await eventually(() => expect(document.querySelectorAll("tr[data-automation]").length).toBe(1));

  await click(query('button[aria-label="Run nightly-audit"]'));
  expect(document.querySelector('[role="dialog"] [role="status"]')).toBeTruthy();
  await act(async () => options.held.resolve());
  await eventually(() => expect(document.querySelector('[role="dialog"] [data-slot="error-banner"][role="alert"]')?.textContent || "").toMatch(/repositories unavailable|pipelines unavailable/));

  options.failing = false;
  options.held = deferred<void>();
  await click(query('[role="dialog"] [data-slot="error-banner"] button'));
  await act(async () => options.held.resolve());
  await eventually(() => expect(document.querySelector('[role="dialog"] [data-slot="error-banner"]')).toBe(null));
  expect(document.querySelectorAll("#automation-run-repo option").length).toBe(2);
});

test("Automations renders list skeleton and shows option loading + retryable errors in the Editor dialog, and a reopened dialog starts from what it loaded", async () => {
  const list = deferred<c.ListAutomationsResponse>();
  let editorOptions = deferred<void>();
  let failOptions = true;
  const nightlyAudit = c.automation({
    name: "nightly-audit",
    spec: { repository: "owner/app", pipeline: "default", schedule: "0 9 * * 1-5", timezone: "UTC", prompt: "Audit dependencies." },
    editable: true,
  });
  mockApi()
    .on(AutomationService.method.listAutomations, () => list.promise)
    .on(SetupService.method.listRepositories, async () => {
      await editorOptions.promise;
      return failOptions ? connectFailure("internal", "repositories unavailable") : { repositories: ["owner/app", "owner/api"] };
    })
    .on(PipelineService.method.listPipelines, async () => {
      await editorOptions.promise;
      return failOptions ? connectFailure("internal", "pipelines unavailable") : { defaultPipeline: "default", pipelines: [{ name: "default" }, { name: "neon" }] };
    });

  await render(React.createElement(AutomationsPage, { runners: [] }));

  // Cold load renders layout-matched automations skeleton.
  expect(document.querySelector("[data-automations-skeleton][role='status'][aria-busy='true']")).toBeTruthy();
  expect(document.querySelectorAll("[data-automations-skeleton] table [data-skeleton-row]").length).toBe(4);
  expect(document.querySelector("p.page-note[role='status']")).toBe(null);

  await act(async () => list.resolve(c.listAutomations([nightlyAudit])));
  await eventually(() => expect(document.querySelectorAll("tr[data-automation]").length).toBe(1));
  expect(document.querySelector("[data-automations-skeleton]")).toBe(null);

  // Open New automation dialog while options are pending -> shows skeletons + loading status.
  await click(buttonNamed("New automation", query("header")));
  expect(document.querySelector('[role="dialog"] [role="status"]')).toBeTruthy();
  expect(document.querySelectorAll('[role="dialog"] [data-slot="skeleton"]').length).toBe(2);

  // Reject options -> ErrorBanner with Retry renders inside AutomationEditorDialog.
  await act(async () => editorOptions.resolve());
  await eventually(() => expect(document.querySelector('[role="dialog"] [data-slot="error-banner"][role="alert"]')?.textContent || "").toMatch(/repositories unavailable|pipelines unavailable/));
  expect(document.querySelector('[role="dialog"] [role="status"]')).toBe(null);

  // Retry succeeds and populates selects.
  failOptions = false;
  editorOptions = deferred<void>();
  await click(query('[role="dialog"] [data-slot="error-banner"] button'));
  await act(async () => editorOptions.resolve());
  await eventually(() => expect(document.querySelector("#automation-edit-repo")).toBeTruthy());
  expect(document.querySelector('[role="dialog"] [data-slot="error-banner"]')).toBe(null);
  await click(query('[role="dialog"] button[aria-label="Close"]'));

  // Open RunAutomationDialog while the choices are asked for again and fail: it starts from the cached
  // choices, with no loading status, and surfaces loadError (not dropped), and retries cleanly.
  failOptions = true;
  editorOptions = deferred<void>();
  await click(query('button[aria-label="Run nightly-audit"]'));
  expect(document.querySelector('[role="dialog"] [role="status"]'), "the choices are already cached").toBe(null);
  expect(document.querySelectorAll("#automation-run-repo option").length, "so the form is filled at once").toBe(2);
  await act(async () => editorOptions.resolve());
  await eventually(() => expect(document.querySelector('[role="dialog"] [data-slot="error-banner"][role="alert"]')?.textContent || "").toMatch(/repositories unavailable|pipelines unavailable/));
  expect(document.querySelectorAll("#automation-run-repo option").length, "the failed refresh leaves the choices in place").toBe(2);

  failOptions = false;
  editorOptions = deferred<void>();
  await click(query('[role="dialog"] [data-slot="error-banner"] button'));
  await act(async () => editorOptions.resolve());
  await eventually(() => expect(document.querySelector('[role="dialog"] [data-slot="error-banner"]')).toBe(null));
  expect(document.querySelectorAll("#automation-run-repo option").length).toBe(2);
});

test("Settings Account and Team show skeletons on cold load, preserve cached data across tab switches, and clear on sign-out", async () => {
  const pending = new Map<string, (() => void)[]>();
  let signedIn = true;
  let memberName = "Boss v1";
  let sessionAgent = "Chrome v1";

  const api = mockApi()
    .on(IdentityService.method.getAuthStatus, () => c.authStatus({ authenticated: signedIn }))
    .on(IdentityService.method.signIn, () => { signedIn = true; return { tokenName: "boss" }; })
    .on(IdentityService.method.signOut, () => { signedIn = false; return {}; });
  // Everything else needs someone signed in.
  const whenSignedIn = <I extends DescMessage, O extends DescMessage>(method: DescMethodUnary<I, O>, handler: Handler<I, O>) =>
    api.on(method, (request, call) => (signedIn ? handler(request, call) : connectFailure("unauthenticated", "unauthorized")));
  // The three lists answer only when released, one request at a time.
  const hold = <I extends DescMessage, O extends DescMessage>(method: DescMethodUnary<I, O>, answer: () => MessageInitShape<O>) =>
    whenSignedIn(method, () => new Promise<MessageInitShape<O>>(resolve => {
      pending.set(method.name, [...(pending.get(method.name) ?? []), () => resolve(answer())]);
    }));
  whenSignedIn(IdentityService.method.getMe, () => c.me({ user: { id: "usr_1", githubLogin: "boss", name: "Boss" } }));
  whenSignedIn(SetupService.method.getSetup, () => c.getSetup());
  whenSignedIn(RunnerService.method.listRunners, () => ({ runners: [], queue: { waiting: 0 } }));
  hold(IdentityService.method.listMySessions, () => ({ sessions: [c.browserSession({ id: "ses_1", userAgent: sessionAgent, ipAddress: "127.0.0.1", createdAt: "2026-11-26T12:00:00Z", lastSeenAt: "2026-11-26T12:00:00Z", current: true })] }));
  hold(TeamService.method.listMembers, () => ({ members: [c.teamMember({ id: "usr_1", role: c.UserRole.ADMIN, githubLogin: "boss", name: memberName, email: "boss@team.example", lastSeenAt: "2026-11-26T12:00:00Z" })] }));
  hold(TeamService.method.listInvites, () => ({ invites: [c.teamInvite({ id: "inv_1", role: c.UserRole.MEMBER, githubLogin: "newdev", expiresAt: "2026-12-03T00:00:00Z" })] }));

  const release = async (method: DescMethodUnary) => {
    await eventually(() => expect((pending.get(method.name) || []).length > 0, `expected pending request for ${method.name}`).toBeTruthy());
    const resolvers = (pending.get(method.name) ?? []).splice(0);
    await act(async () => { for (const done of resolvers) done(); });
  };

  await openApp("#/settings/account");

  // Cold load on My Account shows SettingsHead + SessionsSkeleton (no bare Loading sessions).
  await eventually(() => expect(document.querySelector("h1")?.textContent).toBe("My Account"));
  expect(document.querySelector("[data-settings-sub]")).toBeTruthy();
  expect(document.querySelector("[data-settings-skeleton][role='status'][aria-busy='true']")).toBeTruthy();
  expect(document.querySelectorAll("[data-settings-skeleton] [data-skeleton-row]").length).toBe(2);
  expect(document.querySelector("p.page-note[role='status']")).toBe(null);
  expect(document.querySelector("[data-settings-refresh]")).toBe(null);

  await release(IdentityService.method.listMySessions);
  await eventually(() => expect(document.querySelector('table[aria-label="Sessions"]')?.textContent || "").toMatch(/Chrome v1/));
  expect(document.querySelector("[data-settings-skeleton]")).toBe(null);

  // Cold load on Team shows SettingsHead + TeamMembersSkeleton + TeamInvitesSkeleton.
  await navigate("#/settings/team");
  await eventually(() => expect(document.querySelector("h1")?.textContent).toBe("Team"));
  expect(document.querySelector("[data-settings-sub]")).toBeTruthy();
  const skeletons = queryAll("[data-settings-skeleton][role='status'][aria-busy='true']");
  expect(skeletons.map(skeleton => skeleton.querySelectorAll("[data-skeleton-row]").length), "members, then invites, in the shape of their tables").toStrictEqual([3, 2]);
  expect(document.querySelector("p.page-note[role='status']")).toBe(null);

  await release(TeamService.method.listMembers);
  await release(TeamService.method.listInvites);
  await eventually(() => expect(document.querySelector('tr[data-member="boss"]')?.textContent || "").toMatch(/Boss v1/));
  expect(document.querySelector('tr[data-invite="inv_1"]')).toBeTruthy();

  // Switch back to My Account while requests are held: cached sessions render immediately with refresh spinner.
  sessionAgent = "Chrome v2";
  await navigate("#/settings/account");
  expect(document.querySelector("h1")?.textContent).toBe("My Account");
  expect(document.querySelector("[data-settings-skeleton]"), "Account renders cached sessions immediately").toBe(null);
  expect(document.querySelector('table[aria-label="Sessions"]')?.textContent || "").toMatch(/Chrome v1/);
  expect(document.querySelector('[data-settings-refresh][aria-label="Refreshing My Account"]')).toBeTruthy();
  await release(IdentityService.method.listMySessions);
  await eventually(() => expect(document.querySelector('table[aria-label="Sessions"]')?.textContent || "").toMatch(/Chrome v2/));
  await eventually(() => expect(document.querySelector("[data-settings-refresh]")).toBe(null));

  // Switch back to Team while requests are held: cached members & invites render immediately with refresh spinner.
  memberName = "Boss v2";
  await navigate("#/settings/team");
  expect(document.querySelector("h1")?.textContent).toBe("Team");
  expect(document.querySelector("[data-settings-skeleton]"), "Team renders cached content immediately").toBe(null);
  expect(document.querySelector('tr[data-member="boss"]')?.textContent || "").toMatch(/Boss v1/);
  expect(document.querySelector('[data-settings-refresh][aria-label="Refreshing Team"]')).toBeTruthy();
  await release(TeamService.method.listMembers);
  await release(TeamService.method.listInvites);
  await eventually(() => expect(document.querySelector('tr[data-member="boss"]')?.textContent || "").toMatch(/Boss v2/));
  await eventually(() => expect(document.querySelector("[data-settings-refresh]")).toBe(null));

  // Sign out clears the query cache so Team cold-loads with skeletons on next sign-in.
  await click(query('button[aria-label="Sign out"]'));
  await eventually(() => expect(document.querySelector("#token")).toBeTruthy());
  await setValue(query<HTMLInputElement>("#token"), "good");
  await click(query("form button"));
  await eventually(() => expect(document.querySelector("h1")?.textContent).toBe("Team"));
  expect(document.querySelectorAll("[data-settings-skeleton]").length, "Team cache cleared on sign-out").toBe(2);
});
