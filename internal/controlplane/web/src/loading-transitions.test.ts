import { expect, test, type TestContext } from "vitest";
import React, { act, type ReactElement } from "react";
import type { Root } from "react-dom/client";
import { JSDOM } from "jsdom";
import type { DescMessage, MessageInitShape } from "@bufbuild/protobuf";
import { type FetchInput, connectFailure, connectReply, connectRequest, isAutomationsCall, isIdentityCall, isInsightsCall, isJobsCall, isListRunners, isPipelinesCall, isRunsCall, isSetupCall } from "./test-fixtures";

import * as c from "./test-fixtures";
import { query, queryAll } from "./test-dom";

function deferred<T = Response>() {
  let resolve: (value: T) => void = () => {};
  let reject: (reason?: unknown) => void = () => {};
  const promise = new Promise<T>((res, rej) => { resolve = res; reject = rej; });
  return { promise, resolve, reject };
}

// present is the value a query found, or a failure naming what was missing.
function present<T>(value: T | null | undefined, what = "value"): T {
  if (value === null || value === undefined) throw new Error(`no ${what}`);
  return value;
}

async function eventually(check: () => void, attempts = 60) {
  for (let i = 0; i < attempts; i++) {
    try { check(); return; } catch (error) { if (i === attempts - 1) throw error; }
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }
}

const reply = (status: number, body: unknown) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

async function setupDOM(context: TestContext, { url = "http://localhost/#/", fetchImpl, jobsView = "board" }: { url?: string; fetchImpl: typeof fetch; jobsView?: string }) {
  const dom = new JSDOM('<div id="root"></div>', { url, pretendToBeVisual: true });
  const previous = new Map<string, PropertyDescriptor | undefined>();
  for (const name of ["window", "document", "navigator", "localStorage", "Event", "CustomEvent", "MouseEvent", "HTMLElement", "MutationObserver", "getComputedStyle", "requestAnimationFrame", "cancelAnimationFrame", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: Reflect.get(dom.window, name) });
  }
  dom.window.localStorage.setItem("jidoka-jobs-view", jobsView);
  globalThis.fetch = fetchImpl;
  let root: Root | undefined;
  context.onTestFinished(async () => {
    Reflect.set(globalThis, "IS_REACT_ACT_ENVIRONMENT", true);
    await act(async () => root?.unmount());
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else Reflect.deleteProperty(globalThis, name);
    }
  });
  return {
    dom,
    async render(element: ReactElement) {
      Reflect.set(globalThis, "IS_REACT_ACT_ENVIRONMENT", true);
      const { createRoot } = await import("react-dom/client");
      const mounted = createRoot(query("#root"));
      root = mounted;
      await act(async () => { mounted.render(element); });
      return mounted;
    },
    async mountApp() {
      Reflect.set(globalThis, "IS_REACT_ACT_ENVIRONMENT", false);
      const mounted = (await (await import("@/main"))).appRoot;
      root = mounted;
      Reflect.set(globalThis, "IS_REACT_ACT_ENVIRONMENT", true);
      return mounted;
    },
  };
}

test("App boot renders a layout-matched shell skeleton instead of a blank screen while checking session", { timeout: 30000 }, async context => {
  const authDeferred = deferred();
  const env = await setupDOM(context, {
    url: "http://localhost/#/jobs",
    fetchImpl: async url => {
      if (isIdentityCall(url, "GetAuthStatus")) return authDeferred.promise;
      if (isIdentityCall(url, "GetMe")) return c.reply(c.GetMeResponseSchema, c.me());
      if (isSetupCall(url, "GetSetup")) return c.reply(c.GetSetupResponseSchema, c.getSetup());
      if (isListRunners(url)) return connectReply({ runners: [], queue: { waiting: 0 } });
      if (isJobsCall(url, "ListJobs")) return c.reply(c.ListJobsResponseSchema, c.listJobs({ doneTotal: 0 }));
      return reply(404, { error: `unexpected ${url}` });
    },
  });

  await env.mountApp();

  // Before the sign-in check resolves, boot shell skeleton renders instead of null.
  const booting = () => document.querySelector('[role="status"][aria-busy="true"]');
  await eventually(() => expect(booting()?.textContent || "").toMatch(/Loading Jidoka/));
  expect(document.querySelector('[data-slot="brand"]'), "the shell's mark shows while booting").toBeTruthy();
  expect(document.querySelectorAll('[data-slot="skeleton"]').length > 5).toBeTruthy();
  expect(document.querySelector("#token")).toBe(null);

  await act(async () => authDeferred.resolve(c.reply(c.GetAuthStatusResponseSchema, c.authStatus())));
  await eventually(() => expect(document.querySelector("h1")?.textContent).toBe("Jobs"));
  expect(booting()).toBe(null);
});

test("Dashboard renders skeletons + reserved header control on cold load, and preserves data with refreshing indicator on filter changes", { timeout: 30000 }, async context => {
  const pending: { days: number; repository: string; resolve: () => void }[] = [];
  const makeStats = (days: number, repository: string) => c.reply(c.GetStatsResponseSchema, c.stats({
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
  }));

  const env = await setupDOM(context, {
    url: "http://localhost/#/dashboard",
    fetchImpl: async (url, options) => new Promise(resolve => {
      expect(isInsightsCall(url, "GetStats")).toBeTruthy();
      const { days, repository = "" } = connectRequest<{ days: number; repository?: string }>(url, options);
      pending.push({ days, repository, resolve: () => resolve(makeStats(days, repository)) });
    }),
  });

  const { DashboardPage } = await (await import("@/dashboard/dashboard-page"));
  await env.render(React.createElement(DashboardPage, { onSignedOut: () => {} }));

  // Cold load shows layout-matched skeleton and reserves repo-filter space; no bare Loading text or refresh spinner.
  const busy = () => document.querySelector('[role="tabpanel"][data-state="active"][aria-busy="true"]');
  expect(busy(), "the tab is busy while it loads").toBeTruthy();
  expect(query('[role="status"]', present(busy())).textContent).toBe("Loading the dashboard");
  expect(document.querySelector("p.page-note[role='status']")).toBe(null);
  expect(document.querySelector("header [data-repo-skeleton]"), "reserves repo filter width during cold load").toBeTruthy();
  expect(document.querySelector("[data-refresh]"), "no refresh indicator during cold load").toBe(null);
  // The skeleton is the final layout: the four figures keep their labels, and every chart and table keeps its title.
  expect(queryAll("[data-slot=stat] dt", present(busy())).map(label => label.textContent)).toStrictEqual(["PRs merged", "Cycle time", "Hands-free merges", "Jobs"]);
  expect(queryAll("[data-chart][aria-busy=true] h2", present(busy())).map(title => title.textContent)).toStrictEqual(["Pull requests per day", "Runs per day", "Jobs started per day", "Step runs per day", "By pipeline", "By repository", "By source"]);

  // Switching tabs during cold load switches skeleton layout cleanly.
  await selectTab("Spending");
  expect(queryAll("[data-slot=stat] dt", present(busy())).map(label => label.textContent)).toStrictEqual(["Total spend this month", "Spend (14 days)", "Cost per merged PR", "Tokens (14 days)"]);
  await selectTab("Overview");

  // Resolve initial 14-day stats.
  expect(pending.length).toBe(1);
  await act(async () => present(pending.shift()).resolve());
  await eventually(() => expect(document.querySelector('[data-tab="overview"]:not([aria-busy])')).toBeTruthy());
  expect(busy()).toBe(null);
  expect(document.querySelector("[data-repo-skeleton]")).toBe(null);
  expect(document.querySelector('select[aria-label="Repository"]')).toBeTruthy();
  expect(query('[data-tab="overview"] > [data-slot=stat-grid]').textContent).toMatch(/Jobs.*9/);

  // Switch time range to 7 days while request is held: previous data stays visible with refreshing indicator.
  const sevenDayBtn = queryAll<HTMLButtonElement>('[aria-label="Time range"] button').find(btn => btn.textContent === "7 days");
  await act(async () => present(sevenDayBtn).click());
  await eventually(() => expect(pending.length).toBe(1));
  expect(busy(), "filter change must not collapse to skeleton").toBe(null);
  expect(document.querySelector('[data-tab="overview"]'), "previous dashboard panel stays mounted").toBeTruthy();
  expect(query('[data-tab="overview"] > [data-slot=stat-grid]').textContent, "previous numbers remain visible").toMatch(/Jobs.*9/);
  expect(query('[data-tab="overview"]').getAttribute("data-refreshing")).toBe("true");
  expect(document.querySelector('[data-refresh][aria-label="Refreshing Dashboard"]')).toBeTruthy();

  // Resolve 7-day stats: numbers update and refreshing indicator clears.
  await act(async () => present(pending.shift()).resolve());
  await eventually(() => expect(query('[data-tab="overview"] > [data-slot=stat-grid]').textContent).toMatch(/Jobs.*3/));
  expect(document.querySelector("[data-refresh]")).toBe(null);
  expect(query('[data-tab="overview"]').getAttribute("data-refreshing")).toBe(null);

  // Change repository filter while request is held: previous data stays visible with refreshing indicator.
  const repoSelect = query<HTMLSelectElement>('select[aria-label="Repository"]');
  await act(async () => {
    repoSelect.value = "owner/app";
    repoSelect.dispatchEvent(new window.Event("change", { bubbles: true }));
  });
  await eventually(() => expect(pending.length).toBe(1));
  expect(pending[0].repository).toBe("owner/app");
  expect(document.querySelector('[data-tab="overview"]'), "repo filter change preserves previous panel").toBeTruthy();
  expect(document.querySelector('[data-refresh][aria-label="Refreshing Dashboard"]')).toBeTruthy();
  await act(async () => present(pending.shift()).resolve());
  await eventually(() => expect(document.querySelector("[data-refresh]")).toBe(null));
});

test("Jobs renders view-matched skeletons on cold load, never collapses on Board/List toggles, and preserves rows during filter/page fetches", { timeout: 30000 }, async context => {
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
  const boardJobs = [makeJob("t_1", QUEUED), makeJob("t_2", DONE)];
  const listPage1 = [makeJob("t_1", QUEUED), makeJob("t_2", DONE), makeJob("t_3", FAILED)];
  const listPage2 = [makeJob("t_4", DONE)];
  const counts = { queued: 1, running: 0, done: 2, failed: 1, needsPerson: 0, cancelled: 0 };
  const jobsReply = (fields: Parameters<typeof c.listJobs>[0]) => c.reply(c.ListJobsResponseSchema, c.listJobs({ counts, sources: ["linear"], ...fields }));
  const asked = (request: { url: FetchInput }) => connectRequest<{ view?: string; limit?: number; offset?: number; states?: string[] }>(request.url);
  const pending: { url: FetchInput; resolve: (response: Response) => void }[] = [];

  const env = await setupDOM(context, {
    url: "http://localhost/#/jobs",
    jobsView: "board",
    fetchImpl: async url => new Promise(resolve => {
      pending.push({ url, resolve });
    }),
  });

  const { JobsPage } = await (await import("@/jobs/jobs-page"));
  await env.render(React.createElement(JobsPage, { runners: [], pageSize: 3, onSignedOut: () => {} }));

  // Cold load on Board renders 4-column board skeleton instead of bare Loading jobs.
  expect(document.querySelector("[data-jobs-skeleton][data-view='board'][role='status'][aria-busy='true']")).toBeTruthy();
  expect(document.querySelector("p.page-note[role='status']")).toBe(null);
  expect(document.querySelectorAll("[data-jobs-skeleton] [data-skeleton-column]").length).toBe(4);

  // Toggling to List while still cold loading swaps to List skeleton, then back to Board.
  const listBtn = queryAll<HTMLButtonElement>(`[aria-label="Show jobs as"] button`).find(btn => btn.textContent?.includes("List"));
  const boardBtn = queryAll<HTMLButtonElement>(`[aria-label="Show jobs as"] button`).find(btn => btn.textContent?.includes("Board"));
  await act(async () => present(listBtn).click());
  expect(document.querySelector("[data-jobs-skeleton][data-view='list'][role='status'][aria-busy='true']")).toBeTruthy();
  expect(document.querySelectorAll("[data-jobs-skeleton] [data-skeleton-row]").length).toBe(6);
  await act(async () => present(boardBtn).click());
  expect(document.querySelector("[data-jobs-skeleton][data-view='board'][role='status'][aria-busy='true']")).toBeTruthy();

  // Resolve latest Board load.
  await eventually(() => expect(pending.some(req => asked(req).view === "JOB_LIST_VIEW_BOARD")).toBeTruthy());
  const boardReq = present(pending.pop());
  pending.length = 0;
  await act(async () => boardReq.resolve(jobsReply({ jobs: boardJobs, total: 4, hasMore: true, doneTotal: 3 })));
  await eventually(() => expect(document.querySelectorAll("[data-job-card]").length).toBe(2));
  expect(document.querySelector("[data-jobs-skeleton]")).toBe(null);

  // Toggle Board -> List while List fetch is held: List renders immediately with preserved jobs (no blank collapse) + refreshing indicator.
  await act(async () => present(listBtn).click());
  await eventually(() => expect(pending.some(req => asked(req).limit === 3 && !asked(req).offset)).toBeTruthy());
  expect(document.querySelector("[data-jobs-skeleton]")).toBe(null);
  expect(document.querySelectorAll("[data-job-row]").length, "List immediately projects loaded jobs with no blank collapse").toBe(2);
  expect(document.querySelector('[role="status"][aria-label="Refreshing Jobs"]')).toBeTruthy();
  expect(query("[data-jobs-body]").getAttribute("data-refreshing")).toBe("true");

  // Resolve List Page 1.
  await act(async () => present(pending.pop()).resolve(jobsReply({ jobs: listPage1, total: 4, hasMore: true })));
  await eventually(() => expect(document.querySelectorAll("[data-job-row]").length).toBe(3));
  expect(document.querySelector('[aria-label="Refreshing Jobs"]')).toBe(null);

  // Click Next page while Page 2 fetch is held: Page 1 rows stay visible with refreshing indicator.
  const nextBtn = queryAll<HTMLButtonElement>(`nav[aria-label="Jobs pages"] button`).find(btn => btn.textContent?.includes("Next"));
  await act(async () => present(nextBtn).click());
  await eventually(() => expect(pending.some(req => asked(req).offset === 3)).toBeTruthy());
  expect(document.querySelectorAll("[data-job-row]").length, "previous page rows stay visible while next page loads").toBe(3);
  expect(document.querySelector('[role="status"][aria-label="Refreshing Jobs"]')).toBeTruthy();

  await act(async () => present(pending.pop()).resolve(jobsReply({ jobs: listPage2, total: 4, offset: 3, hasMore: false })));
  await eventually(() => expect(document.querySelectorAll("[data-job-row]").length).toBe(1));
  expect(document.querySelector('[aria-label="Refreshing Jobs"]')).toBe(null);

  // Toggle back List -> Board while Board revalidation is held: cached Board renders immediately with zero blank flash.
  await act(async () => present(boardBtn).click());
  expect(document.querySelectorAll("[data-job-card]").length, "cached Board snapshot renders immediately").toBe(2);
  expect(document.querySelector('[role="status"][aria-label="Refreshing Jobs"]')).toBeTruthy();

  // Apply quick filter Failed while request is held: previous Board stays visible with refreshing indicator.
  const failedChip = query('[aria-label="Show jobs that are"] [data-value="failed"]');
  await act(async () => failedChip.click());
  await eventually(() => expect(pending.some(req => asked(req).states?.join() === "JOB_STATE_FAILED")).toBeTruthy());
  expect(document.querySelectorAll("[data-job-card]").length, "previous cards stay visible while filter fetches").toBe(2);
  expect(document.querySelector('[role="status"][aria-label="Refreshing Jobs"]')).toBeTruthy();
});

test("Job detail and step log render layout-matched skeletons during cold loads", { timeout: 30000 }, async context => {
  const now = new Date().toISOString();
  const detailDeferred = deferred();
  const eventsDeferred = deferred();
  const env = await setupDOM(context, {
    url: "http://localhost/#/jobs/t_99",
    fetchImpl: async url => {
      if (isJobsCall(url, "GetJob")) return detailDeferred.promise;
      if (isRunsCall(url, "ListRunEvents")) return eventsDeferred.promise;
      return reply(404, { error: `unexpected ${url}` });
    },
  });

  const { JobPage } = await (await import("@/job/page"));
  await env.render(React.createElement(JobPage, { jobID: "t_99", onSignedOut: () => {} }));

  // Cold load of job detail shows skeleton instead of bare Loading job.
  expect(document.querySelector('[data-job-page] a[href="#/jobs"]'), "the way back shows while the job loads").toBeTruthy();
  expect(document.querySelector("[data-job-skeleton][role='status'][aria-busy='true']")).toBeTruthy();
  expect(query("[data-job-skeleton] [data-slot=skeleton]").getAttribute("aria-hidden")).toBe("true");
  expect(document.querySelectorAll("[data-job-skeleton] [data-skeleton-node]").length).toBe(4);
  expect(document.querySelectorAll("[data-job-skeleton] [data-skeleton-step]").length).toBe(4);

  // Resolve job detail with a running run that has no stages yet -> step list renders skeleton while events load.
  await act(async () => detailDeferred.resolve(c.reply(c.GetJobResponseSchema, c.getJob({
    job: c.job({ id: "t_99", title: "Build skeletons", repository: "owner/repo", pipeline: "default", state: c.JobState.RUNNING, createdBy: "alice", createdAt: now, updatedAt: now }),
    steps: [c.pipelineStep({ name: "checkout" }), c.pipelineStep({ name: "implement" }), c.pipelineStep({ name: "publish" })],
    runs: [c.run({ id: "run_99", state: c.RunState.RUNNING, runner: "vm-1", startedAt: now })],
  }))));
  await eventually(() => expect(document.querySelector("h1")?.textContent).toBe("Build skeletons"));
  expect(document.querySelector("[data-job-skeleton]")).toBe(null);
  expect(document.querySelector("[data-steps-skeleton][role='status'][aria-busy='true']")).toBeTruthy();
  expect(document.querySelectorAll("[data-steps-skeleton] [data-skeleton-step]").length).toBe(3);
  expect(document.querySelector("[data-attempt-note]"), "no bare Loading steps note while skeleton shows").toBe(null);

  // Resolve events -> step list replaces skeleton cleanly.
  await act(async () => eventsDeferred.resolve(c.reply(c.ListRunEventsResponseSchema, c.runEvents({
    events: [c.stepStarted("checkout", now), c.processOutput("cloned\n")],
  }))));
  await eventually(() => expect(document.querySelector("[data-steps-skeleton]")).toBe(null));
  expect(document.querySelector("[data-log]")?.textContent || "").toMatch(/cloned/);
});

test("Runners and NewJob render layout-matched skeletons and Runners reserves subtitle height", { timeout: 30000 }, async context => {
  const pipelinesDeferred = deferred();
  const env = await setupDOM(context, {
    url: "http://localhost/#/runners",
    fetchImpl: async url => {
      if (isPipelinesCall(url, "ListPipelines")) return pipelinesDeferred.promise;
      if (isSetupCall(url, "ListRepositories")) return connectReply({ repositories: ["owner/repo"] });
      if (isListRunners(url)) return connectReply({ runners: [] });
      return reply(404, { error: `unexpected ${url}` });
    },
  });

  const { RunnersPage } = await (await import("@/runners/runners-page"));
  let root = await env.render(React.createElement(RunnersPage, { runners: [], queue: undefined, loaded: false, error: "", onSignedOut: () => {} }));
  expect(document.querySelector("[data-runners-sub] [data-slot=skeleton]"), "Runners reserves subtitle geometry during cold load").toBeTruthy();
  expect(document.querySelector("[data-runners-skeleton][role='status'][aria-busy='true']")).toBeTruthy();
  expect(document.querySelectorAll("[data-runners-skeleton] [data-skeleton-row]").length).toBe(3);
  expect(document.querySelector("p.page-note[role='status']")).toBe(null);
  await act(async () => root.unmount());

  const { NewJobPage } = await (await import("@/new-job/new-job-page"));
  root = await env.render(React.createElement(NewJobPage, { onSignedOut: () => {} }));
  expect(document.querySelector("[data-new-job-skeleton][role='status'][aria-busy='true']")).toBeTruthy();
  expect(document.querySelector("[data-new-job-skeleton] [data-prompt-skeleton]"), "the skeleton holds the prompt's place").toBeTruthy();
  expect(query("h1").textContent, "the title shows while the form loads").toBe("New job");
  expect(document.querySelector("p.page-note[role='status']")).toBe(null);

  await act(async () => pipelinesDeferred.resolve(connectReply({ defaultPipeline: "ship", pipelines: [{ name: "ship", steps: [{ name: "work" }] }] })));
  await eventually(() => expect(document.querySelector("#new-job-prompt")).toBeTruthy());
  expect(document.querySelector("[data-new-job-skeleton]")).toBe(null);
});

test("Automations renders list skeleton and shows option loading + retryable errors in both Editor and Run dialogs", { timeout: 30000 }, async context => {
  const listDeferred = deferred();
  let editorOptionsDeferred = deferred<void>();
  let failOptions = true;
  const automation = {
    name: "nightly-audit",
    spec: { repository: "owner/app", pipeline: "default", schedule: "0 9 * * 1-5", timezone: "UTC", prompt: "Audit dependencies." },
    editable: true,
  };

  const env = await setupDOM(context, {
    url: "http://localhost/#/automations",
    fetchImpl: async url => {
      if (isAutomationsCall(url, "ListAutomations")) return listDeferred.promise;
      if (isSetupCall(url, "ListRepositories")) return editorOptionsDeferred.promise.then(() => (
        failOptions ? connectFailure("internal", "repositories unavailable") : connectReply({ repositories: ["owner/app", "owner/api"] })
      ));
      if (isPipelinesCall(url, "ListPipelines")) return editorOptionsDeferred.promise.then(() => (
        failOptions ? connectFailure("internal", "pipelines unavailable") : connectReply({ defaultPipeline: "default", pipelines: [{ name: "default" }, { name: "neon" }] })
      ));
      return reply(404, { error: `unexpected ${url}` });
    },
  });

  const { AutomationsPage } = await (await import("@/automations/automations-page"));
  await env.render(React.createElement(AutomationsPage, { runners: [], onSignedOut: () => {} }));

  // Cold load renders layout-matched automations skeleton.
  expect(document.querySelector("[data-automations-skeleton][role='status'][aria-busy='true']")).toBeTruthy();
  expect(document.querySelectorAll("[data-automations-skeleton] table [data-skeleton-row]").length).toBe(4);
  expect(document.querySelector("p.page-note[role='status']")).toBe(null);

  await act(async () => listDeferred.resolve(connectReply({ automations: [automation] })));
  await eventually(() => expect(document.querySelectorAll("tr[data-automation]").length).toBe(1));
  expect(document.querySelector("[data-automations-skeleton]")).toBe(null);

  // Open New automation dialog while options are pending -> shows skeletons + loading status.
  const newBtn = queryAll<HTMLButtonElement>("header button").find(btn => btn.textContent?.includes("New automation"));
  await act(async () => present(newBtn).click());
  expect(document.querySelector('[role="dialog"] [role="status"]')).toBeTruthy();
  expect(document.querySelectorAll('[role="dialog"] [data-slot="skeleton"]').length).toBe(2);

  // Reject options -> ErrorBanner with Retry renders inside AutomationEditorDialog.
  await act(async () => editorOptionsDeferred.resolve());
  await eventually(() => expect(document.querySelector('[role="dialog"] [data-slot="error-banner"][role="alert"]')?.textContent || "").toMatch(/repositories unavailable|pipelines unavailable/));
  expect(document.querySelector('[role="dialog"] [role="status"]')).toBe(null);

  // Retry succeeds and populates selects.
  failOptions = false;
  editorOptionsDeferred = deferred<void>();
  await act(async () => query<HTMLButtonElement>('[role="dialog"] [data-slot="error-banner"] button').click());
  await act(async () => editorOptionsDeferred.resolve());
  await eventually(() => expect(document.querySelector("#automation-edit-repo")).toBeTruthy());
  expect(document.querySelector('[role="dialog"] [data-slot="error-banner"]')).toBe(null);
  await act(async () => query<HTMLButtonElement>('[role="dialog"] button[aria-label="Close"]').click());

  // Open RunAutomationDialog -> shows loading status, surfaces loadError (not dropped), and retries cleanly.
  failOptions = true;
  editorOptionsDeferred = deferred<void>();
  await act(async () => query<HTMLButtonElement>('button[aria-label="Run nightly-audit"]').click());
  expect(document.querySelector('[role="dialog"] [role="status"]')).toBeTruthy();
  await act(async () => editorOptionsDeferred.resolve());
  await eventually(() => expect(document.querySelector('[role="dialog"] [data-slot="error-banner"][role="alert"]')?.textContent || "").toMatch(/repositories unavailable|pipelines unavailable/));

  failOptions = false;
  editorOptionsDeferred = deferred<void>();
  await act(async () => query<HTMLButtonElement>('[role="dialog"] [data-slot="error-banner"] button').click());
  await act(async () => editorOptionsDeferred.resolve());
  await eventually(() => expect(document.querySelector('[role="dialog"] [data-slot="error-banner"]')).toBe(null));
  expect(document.querySelectorAll("#automation-run-repo option").length).toBe(2);
});

test("Settings Account and Team show skeletons on cold load, preserve cached data across tab switches, and clear on sign-out", { timeout: 30000 }, async context => {
  const sessionsPath = "/api/jidoka.v1.IdentityService/ListMySessions";
  const membersPath = "/api/jidoka.v1.TeamService/ListMembers";
  const invitesPath = "/api/jidoka.v1.TeamService/ListInvites";
  let holdRoutes = new Set([sessionsPath, membersPath, invitesPath]);
  const pending = new Map<string, (() => void)[]>();
  let signedIn = true;
  let memberName = "Boss v1";
  let sessionAgent = "Chrome v1";

  const answer = <S extends DescMessage>(schema: S, init: MessageInitShape<S>) => c.reply(schema, c.create(schema, init));
  const respond = (path: string) => {
    if (path === sessionsPath) {
      return answer(c.ListMySessionsResponseSchema, { sessions: [c.browserSession({ id: "ses_1", userAgent: sessionAgent, ipAddress: "127.0.0.1", createdAt: "2026-11-26T12:00:00Z", lastSeenAt: "2026-11-26T12:00:00Z", current: true })] });
    }
    if (path === membersPath) {
      return answer(c.ListMembersResponseSchema, { members: [c.teamMember({ id: "usr_1", role: c.UserRole.ADMIN, githubLogin: "boss", name: memberName, email: "boss@team.example", lastSeenAt: "2026-11-26T12:00:00Z" })] });
    }
    if (path === invitesPath) {
      return answer(c.ListInvitesResponseSchema, { invites: [c.teamInvite({ id: "inv_1", role: c.UserRole.MEMBER, githubLogin: "newdev", expiresAt: "2026-12-03T00:00:00Z" })] });
    }
    return connectFailure("not_found", `unexpected ${path}`);
  };

  const env = await setupDOM(context, {
    url: "http://localhost/#/settings/account",
    fetchImpl: async (url, options = {}) => {
      if (isIdentityCall(url, "GetAuthStatus")) return c.reply(c.GetAuthStatusResponseSchema, c.authStatus({ authenticated: signedIn }));
      if (isIdentityCall(url, "SignIn")) { signedIn = true; return connectReply({ tokenName: "boss" }); }
      if (isIdentityCall(url, "SignOut")) { signedIn = false; return connectReply({}); }
      if (!signedIn) return connectFailure("unauthenticated", "unauthorized");
      if (isIdentityCall(url, "GetMe")) return c.reply(c.GetMeResponseSchema, c.me({ user: { id: "usr_1", githubLogin: "boss", name: "Boss" } }));
      if (isSetupCall(url, "GetSetup")) return c.reply(c.GetSetupResponseSchema, c.getSetup());
      if (isListRunners(url)) return connectReply({ runners: [], queue: { waiting: 0 } });
      const path = String(url).split("?")[0];
      if (holdRoutes.has(path)) {
        return new Promise(resolve => {
          const queue = pending.get(path) ?? [];
          queue.push(() => resolve(respond(path)));
          pending.set(path, queue);
        });
      }
      return respond(path);
    },
  });

  const release = async (url: string) => {
    await eventually(() => expect((pending.get(url) || []).length > 0, `expected pending request for ${url}`).toBeTruthy());
    const resolvers = (pending.get(url) ?? []).splice(0);
    await act(async () => { for (const done of resolvers) done(); });
  };

  const go = async (hash: string) => act(async () => {
    window.location.hash = hash;
    window.dispatchEvent(new window.HashChangeEvent("hashchange"));
  });

  await env.mountApp();

  // Cold load on My Account shows SettingsHead + SessionsSkeleton (no bare Loading sessions).
  await eventually(() => expect(document.querySelector("h1")?.textContent).toBe("My Account"));
  expect(document.querySelector("[data-settings-sub]")).toBeTruthy();
  expect(document.querySelector("[data-settings-skeleton][role='status'][aria-busy='true']")).toBeTruthy();
  expect(document.querySelectorAll("[data-settings-skeleton] [data-skeleton-row]").length).toBe(2);
  expect(document.querySelector("p.page-note[role='status']")).toBe(null);
  expect(document.querySelector("[data-settings-refresh]")).toBe(null);

  await release(sessionsPath);
  await eventually(() => expect(document.querySelector('table[aria-label="Sessions"]')?.textContent || "").toMatch(/Chrome v1/));
  expect(document.querySelector("[data-settings-skeleton]")).toBe(null);

  // Cold load on Team shows SettingsHead + TeamMembersSkeleton + TeamInvitesSkeleton.
  await go("#/settings/team");
  await eventually(() => expect(document.querySelector("h1")?.textContent).toBe("Team"));
  expect(document.querySelector("[data-settings-sub]")).toBeTruthy();
  const skeletons = queryAll("[data-settings-skeleton][role='status'][aria-busy='true']");
  expect(skeletons.map(skeleton => skeleton.querySelectorAll("[data-skeleton-row]").length), "members, then invites, in the shape of their tables").toStrictEqual([3, 2]);
  expect(document.querySelector("p.page-note[role='status']")).toBe(null);

  await release(membersPath);
  await release(invitesPath);
  await eventually(() => expect(document.querySelector('tr[data-member="boss"]')?.textContent || "").toMatch(/Boss v1/));
  expect(document.querySelector('tr[data-invite="inv_1"]')).toBeTruthy();

  // Switch back to My Account while requests are held: cached sessions render immediately with refresh spinner.
  sessionAgent = "Chrome v2";
  await go("#/settings/account");
  expect(document.querySelector("h1")?.textContent).toBe("My Account");
  expect(document.querySelector("[data-settings-skeleton]"), "Account renders cached sessions immediately").toBe(null);
  expect(document.querySelector('table[aria-label="Sessions"]')?.textContent || "").toMatch(/Chrome v1/);
  expect(document.querySelector('[data-settings-refresh][aria-label="Refreshing My Account"]')).toBeTruthy();
  await release(sessionsPath);
  await eventually(() => expect(document.querySelector('table[aria-label="Sessions"]')?.textContent || "").toMatch(/Chrome v2/));
  await eventually(() => expect(document.querySelector("[data-settings-refresh]")).toBe(null));

  // Switch back to Team while requests are held: cached members & invites render immediately with refresh spinner.
  memberName = "Boss v2";
  await go("#/settings/team");
  expect(document.querySelector("h1")?.textContent).toBe("Team");
  expect(document.querySelector("[data-settings-skeleton]"), "Team renders cached content immediately").toBe(null);
  expect(document.querySelector('tr[data-member="boss"]')?.textContent || "").toMatch(/Boss v1/);
  expect(document.querySelector('[data-settings-refresh][aria-label="Refreshing Team"]')).toBeTruthy();
  await release(membersPath);
  await release(invitesPath);
  await eventually(() => expect(document.querySelector('tr[data-member="boss"]')?.textContent || "").toMatch(/Boss v2/));
  await eventually(() => expect(document.querySelector("[data-settings-refresh]")).toBe(null));

  // Sign out clears useResource cache so Team cold-loads with skeletons on next sign-in.
  await act(async () => query<HTMLButtonElement>('button[aria-label="Sign out"]').click());
  await eventually(() => expect(document.querySelector("#token")).toBeTruthy());
  const tokenInput = query<HTMLInputElement>("#token");
  const setter = present(Object.getOwnPropertyDescriptor(Object.getPrototypeOf(tokenInput), "value")?.set, "value setter");
  await act(async () => {
    setter.call(tokenInput, "good");
    tokenInput.dispatchEvent(new window.Event("input", { bubbles: true }));
  });
  await act(async () => query<HTMLButtonElement>("form button").click());
  await eventually(() => expect(document.querySelector("h1")?.textContent).toBe("Team"));
  expect(document.querySelectorAll("[data-settings-skeleton]").length, "Team cache cleared on sign-out").toBe(2);
});

// selectTab picks a dashboard tab the way a pointer does: Radix tabs switch on
// mousedown, not click.
async function selectTab(name: string) {
  const tab = queryAll('[role="tab"]').find(element => element.textContent === name);
  await act(async () => present(tab).dispatchEvent(new window.MouseEvent("mousedown", { bubbles: true, button: 0 })));
}
