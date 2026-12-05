import assert from "node:assert/strict";
import test from "node:test";
import React, { act } from "react";
import { JSDOM } from "jsdom";
import { testVite } from "./test-vite.js";
import { connectFailure, connectReply, connectRequest, contract, isAutomationsCall, isIdentityCall, isInsightsCall, isJobsCall, isListRunners, isPipelinesCall, isRunsCall, isSetupCall } from "./test-fixtures.js";

const c = await contract();

function deferred() {
  let resolve;
  let reject;
  const promise = new Promise((res, rej) => { resolve = res; reject = rej; });
  return { promise, resolve, reject };
}

async function eventually(check, attempts = 60) {
  for (let i = 0; i < attempts; i++) {
    try { check(); return; } catch (error) { if (i === attempts - 1) throw error; }
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }
}

const reply = (status, body) => ({ ok: status < 400, status, json: async () => body });

async function setupDOM(context, { url = "http://localhost/#/", fetchImpl, jobsView = "board" }) {
  const dom = new JSDOM('<div id="root"></div>', { url, pretendToBeVisual: true });
  const previous = new Map();
  for (const name of ["window", "document", "navigator", "localStorage", "Event", "CustomEvent", "MouseEvent", "HTMLElement", "MutationObserver", "getComputedStyle", "requestAnimationFrame", "cancelAnimationFrame", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }
  dom.window.localStorage.setItem("jidoka-jobs-view", jobsView);
  globalThis.fetch = fetchImpl;
  const server = await testVite();
  let root;
  context.after(async () => {
    globalThis.IS_REACT_ACT_ENVIRONMENT = true;
    await act(async () => root?.unmount());
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else delete globalThis[name];
    }
  });
  return {
    dom,
    server,
    async render(element) {
      globalThis.IS_REACT_ACT_ENVIRONMENT = true;
      const { createRoot } = await import("react-dom/client");
      root = createRoot(document.getElementById("root"));
      await act(async () => { root.render(element); });
      return root;
    },
    async mountApp() {
      globalThis.IS_REACT_ACT_ENVIRONMENT = false;
      root = (await server.ssrLoadModule("/src/main.tsx")).appRoot;
      globalThis.IS_REACT_ACT_ENVIRONMENT = true;
      return root;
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
  await eventually(() => assert.match(booting()?.textContent || "", /Loading Jidoka/));
  assert.ok(document.querySelector('[data-slot="brand"]'), "the shell's mark shows while booting");
  assert.ok(document.querySelectorAll('[data-slot="skeleton"]').length > 5);
  assert.equal(document.querySelector("#token"), null);

  await act(async () => authDeferred.resolve(c.reply(c.GetAuthStatusResponseSchema, c.authStatus())));
  await eventually(() => assert.equal(document.querySelector("h1")?.textContent, "Jobs"));
  assert.equal(booting(), null);
});

test("Dashboard renders skeletons + reserved header control on cold load, and preserves data with refreshing indicator on filter changes", { timeout: 30000 }, async context => {
  const pending = [];
  const makeStats = (days, repository) => c.reply(c.GetStatsResponseSchema, c.stats({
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
      assert.ok(isInsightsCall(url, "GetStats"));
      const { days, repository = "" } = connectRequest(url, options);
      pending.push({ days, repository, resolve: () => resolve(makeStats(days, repository)) });
    }),
  });

  const { DashboardPage } = await env.server.ssrLoadModule("/src/dashboard/dashboard-page.tsx");
  await env.render(React.createElement(DashboardPage, { onSignedOut: () => {} }));

  // Cold load shows layout-matched skeleton and reserves repo-filter space; no bare Loading text or refresh spinner.
  const busy = () => document.querySelector('[role="tabpanel"][data-state="active"][aria-busy="true"]');
  assert.ok(busy(), "the tab is busy while it loads");
  assert.equal(busy().querySelector('[role="status"]').textContent, "Loading the dashboard");
  assert.equal(document.querySelector("p.page-note[role='status']"), null);
  assert.ok(document.querySelector("header [data-repo-skeleton]"), "reserves repo filter width during cold load");
  assert.equal(document.querySelector("[data-refresh]"), null, "no refresh indicator during cold load");
  // The skeleton is the final layout: the four figures keep their labels, and every chart and table keeps its title.
  assert.deepEqual([...busy().querySelectorAll("[data-slot=stat] dt")].map(label => label.textContent), ["PRs merged", "Cycle time", "Hands-free merges", "Jobs"]);
  assert.deepEqual([...busy().querySelectorAll("[data-chart][aria-busy=true] h2")].map(title => title.textContent),
    ["Pull requests per day", "Runs per day", "Jobs started per day", "Step runs per day", "By pipeline", "By repository", "By source"]);

  // Switching tabs during cold load switches skeleton layout cleanly.
  await selectTab("Spending");
  assert.deepEqual([...busy().querySelectorAll("[data-slot=stat] dt")].map(label => label.textContent), ["Total spend this month", "Spend (14 days)", "Cost per merged PR", "Tokens (14 days)"]);
  await selectTab("Overview");

  // Resolve initial 14-day stats.
  assert.equal(pending.length, 1);
  await act(async () => pending.shift().resolve());
  await eventually(() => assert.ok(document.querySelector('[data-tab="overview"]:not([aria-busy])')));
  assert.equal(busy(), null);
  assert.equal(document.querySelector("[data-repo-skeleton]"), null);
  assert.ok(document.querySelector('select[aria-label="Repository"]'));
  assert.match(document.querySelector('[data-tab="overview"] > [data-slot=stat-grid]').textContent, /Jobs.*9/);

  // Switch time range to 7 days while request is held: previous data stays visible with refreshing indicator.
  const sevenDayBtn = [...document.querySelectorAll('[aria-label="Time range"] button')].find(btn => btn.textContent === "7 days");
  await act(async () => sevenDayBtn.click());
  await eventually(() => assert.equal(pending.length, 1));
  assert.equal(busy(), null, "filter change must not collapse to skeleton");
  assert.ok(document.querySelector('[data-tab="overview"]'), "previous dashboard panel stays mounted");
  assert.match(document.querySelector('[data-tab="overview"] > [data-slot=stat-grid]').textContent, /Jobs.*9/, "previous numbers remain visible");
  assert.equal(document.querySelector('[data-tab="overview"]').getAttribute("data-refreshing"), "true");
  assert.ok(document.querySelector('[data-refresh][aria-label="Refreshing Dashboard"]'));

  // Resolve 7-day stats: numbers update and refreshing indicator clears.
  await act(async () => pending.shift().resolve());
  await eventually(() => assert.match(document.querySelector('[data-tab="overview"] > [data-slot=stat-grid]').textContent, /Jobs.*3/));
  assert.equal(document.querySelector("[data-refresh]"), null);
  assert.equal(document.querySelector('[data-tab="overview"]').getAttribute("data-refreshing"), null);

  // Change repository filter while request is held: previous data stays visible with refreshing indicator.
  const repoSelect = document.querySelector('select[aria-label="Repository"]');
  await act(async () => {
    repoSelect.value = "owner/app";
    repoSelect.dispatchEvent(new window.Event("change", { bubbles: true }));
  });
  await eventually(() => assert.equal(pending.length, 1));
  assert.equal(pending[0].repository, "owner/app");
  assert.ok(document.querySelector('[data-tab="overview"]'), "repo filter change preserves previous panel");
  assert.ok(document.querySelector('[data-refresh][aria-label="Refreshing Dashboard"]'));
  await act(async () => pending.shift().resolve());
  await eventually(() => assert.equal(document.querySelector("[data-refresh]"), null));
});

test("Jobs renders view-matched skeletons on cold load, never collapses on Board/List toggles, and preserves rows during filter/page fetches", { timeout: 30000 }, async context => {
  const now = new Date().toISOString();
  const makeJob = (id, state = c.JobState.DONE) => c.job({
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
  const jobsReply = fields => c.reply(c.ListJobsResponseSchema, c.listJobs({ counts, sources: ["linear"], ...fields }));
  const asked = request => connectRequest(request.url);
  const pending = [];

  const env = await setupDOM(context, {
    url: "http://localhost/#/jobs",
    jobsView: "board",
    fetchImpl: async url => new Promise(resolve => {
      pending.push({ url, resolve });
    }),
  });

  const { JobsPage } = await env.server.ssrLoadModule("/src/jobs/jobs-page.tsx");
  await env.render(React.createElement(JobsPage, { runners: [], pageSize: 3, onSignedOut: () => {} }));

  // Cold load on Board renders 4-column board skeleton instead of bare Loading jobs.
  assert.ok(document.querySelector("[data-jobs-skeleton][data-view='board'][role='status'][aria-busy='true']"));
  assert.equal(document.querySelector("p.page-note[role='status']"), null);
  assert.equal(document.querySelectorAll("[data-jobs-skeleton] [data-skeleton-column]").length, 4);

  // Toggling to List while still cold loading swaps to List skeleton, then back to Board.
  const listBtn = [...document.querySelectorAll(`[aria-label="Show jobs as"] button`)].find(btn => btn.textContent.includes("List"));
  const boardBtn = [...document.querySelectorAll(`[aria-label="Show jobs as"] button`)].find(btn => btn.textContent.includes("Board"));
  await act(async () => listBtn.click());
  assert.ok(document.querySelector("[data-jobs-skeleton][data-view='list'][role='status'][aria-busy='true']"));
  assert.equal(document.querySelectorAll("[data-jobs-skeleton] [data-skeleton-row]").length, 6);
  await act(async () => boardBtn.click());
  assert.ok(document.querySelector("[data-jobs-skeleton][data-view='board'][role='status'][aria-busy='true']"));

  // Resolve latest Board load.
  await eventually(() => assert.ok(pending.some(req => asked(req).view === "JOB_LIST_VIEW_BOARD")));
  const boardReq = pending.pop();
  pending.length = 0;
  await act(async () => boardReq.resolve(jobsReply({ jobs: boardJobs, total: 4, hasMore: true, doneTotal: 3 })));
  await eventually(() => assert.equal(document.querySelectorAll("[data-job-card]").length, 2));
  assert.equal(document.querySelector("[data-jobs-skeleton]"), null);

  // Toggle Board -> List while List fetch is held: List renders immediately with preserved jobs (no blank collapse) + refreshing indicator.
  await act(async () => listBtn.click());
  await eventually(() => assert.ok(pending.some(req => asked(req).limit === 3 && !asked(req).offset)));
  assert.equal(document.querySelector("[data-jobs-skeleton]"), null);
  assert.equal(document.querySelectorAll("[data-job-row]").length, 2, "List immediately projects loaded jobs with no blank collapse");
  assert.ok(document.querySelector('[role="status"][aria-label="Refreshing Jobs"]'));
  assert.equal(document.querySelector("[data-jobs-body]").getAttribute("data-refreshing"), "true");

  // Resolve List Page 1.
  await act(async () => pending.pop().resolve(jobsReply({ jobs: listPage1, total: 4, hasMore: true })));
  await eventually(() => assert.equal(document.querySelectorAll("[data-job-row]").length, 3));
  assert.equal(document.querySelector('[aria-label="Refreshing Jobs"]'), null);

  // Click Next page while Page 2 fetch is held: Page 1 rows stay visible with refreshing indicator.
  const nextBtn = [...document.querySelectorAll(`nav[aria-label="Jobs pages"] button`)].find(btn => btn.textContent.includes("Next"));
  await act(async () => nextBtn.click());
  await eventually(() => assert.ok(pending.some(req => asked(req).offset === 3)));
  assert.equal(document.querySelectorAll("[data-job-row]").length, 3, "previous page rows stay visible while next page loads");
  assert.ok(document.querySelector('[role="status"][aria-label="Refreshing Jobs"]'));

  await act(async () => pending.pop().resolve(jobsReply({ jobs: listPage2, total: 4, offset: 3, hasMore: false })));
  await eventually(() => assert.equal(document.querySelectorAll("[data-job-row]").length, 1));
  assert.equal(document.querySelector('[aria-label="Refreshing Jobs"]'), null);

  // Toggle back List -> Board while Board revalidation is held: cached Board renders immediately with zero blank flash.
  await act(async () => boardBtn.click());
  assert.equal(document.querySelectorAll("[data-job-card]").length, 2, "cached Board snapshot renders immediately");
  assert.ok(document.querySelector('[role="status"][aria-label="Refreshing Jobs"]'));

  // Apply quick filter Failed while request is held: previous Board stays visible with refreshing indicator.
  const failedChip = document.querySelector('[aria-label="Show jobs that are"] [data-value="failed"]');
  await act(async () => failedChip.click());
  await eventually(() => assert.ok(pending.some(req => asked(req).states?.join() === "JOB_STATE_FAILED")));
  assert.equal(document.querySelectorAll("[data-job-card]").length, 2, "previous cards stay visible while filter fetches");
  assert.ok(document.querySelector('[role="status"][aria-label="Refreshing Jobs"]'));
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

  const { JobPage } = await env.server.ssrLoadModule("/src/job/page.tsx");
  await env.render(React.createElement(JobPage, { jobID: "t_99", onSignedOut: () => {} }));

  // Cold load of job detail shows skeleton instead of bare Loading job.
  assert.ok(document.querySelector('[data-job-page] a[href="#/jobs"]'), "the way back shows while the job loads");
  assert.ok(document.querySelector("[data-job-skeleton][role='status'][aria-busy='true']"));
  assert.equal(document.querySelector("[data-job-skeleton] [data-slot=skeleton]").getAttribute("aria-hidden"), "true");
  assert.equal(document.querySelectorAll("[data-job-skeleton] [data-skeleton-node]").length, 4);
  assert.equal(document.querySelectorAll("[data-job-skeleton] [data-skeleton-step]").length, 4);

  // Resolve job detail with a running run that has no stages yet -> step list renders skeleton while events load.
  await act(async () => detailDeferred.resolve(c.reply(c.GetJobResponseSchema, c.getJob({
    job: c.job({ id: "t_99", title: "Build skeletons", repository: "owner/repo", pipeline: "default", state: c.JobState.RUNNING, createdBy: "alice", createdAt: now, updatedAt: now }),
    steps: [c.pipelineStep({ name: "checkout" }), c.pipelineStep({ name: "implement" }), c.pipelineStep({ name: "publish" })],
    runs: [c.run({ id: "run_99", state: c.RunState.RUNNING, runner: "vm-1", startedAt: now })],
  }))));
  await eventually(() => assert.equal(document.querySelector("h1")?.textContent, "Build skeletons"));
  assert.equal(document.querySelector("[data-job-skeleton]"), null);
  assert.ok(document.querySelector("[data-steps-skeleton][role='status'][aria-busy='true']"));
  assert.equal(document.querySelectorAll("[data-steps-skeleton] [data-skeleton-step]").length, 3);
  assert.equal(document.querySelector("[data-attempt-note]"), null, "no bare Loading steps note while skeleton shows");

  // Resolve events -> step list replaces skeleton cleanly.
  await act(async () => eventsDeferred.resolve(c.reply(c.ListRunEventsResponseSchema, c.runEvents({
    events: [c.stepStarted("checkout", now), c.processOutput("cloned\n")],
  }))));
  await eventually(() => assert.equal(document.querySelector("[data-steps-skeleton]"), null));
  assert.match(document.querySelector("[data-log]")?.textContent || "", /cloned/);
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

  const { RunnersPage } = await env.server.ssrLoadModule("/src/runners/runners-page.tsx");
  let root = await env.render(React.createElement(RunnersPage, { runners: [], queue: null, loaded: false, error: "", onSignedOut: () => {} }));
  assert.ok(document.querySelector("[data-runners-sub] [data-slot=skeleton]"), "Runners reserves subtitle geometry during cold load");
  assert.ok(document.querySelector("[data-runners-skeleton][role='status'][aria-busy='true']"));
  assert.equal(document.querySelectorAll("[data-runners-skeleton] [data-skeleton-row]").length, 3);
  assert.equal(document.querySelector("p.page-note[role='status']"), null);
  await act(async () => root.unmount());

  const { NewJobPage } = await env.server.ssrLoadModule("/src/new-job/new-job-page.tsx");
  root = await env.render(React.createElement(NewJobPage, { onSignedOut: () => {} }));
  assert.ok(document.querySelector("[data-new-job-skeleton][role='status'][aria-busy='true']"));
  assert.ok(document.querySelector("[data-new-job-skeleton] [data-prompt-skeleton]"), "the skeleton holds the prompt's place");
  assert.equal(document.querySelector("h1").textContent, "New job", "the title shows while the form loads");
  assert.equal(document.querySelector("p.page-note[role='status']"), null);

  await act(async () => pipelinesDeferred.resolve(connectReply({ defaultPipeline: "ship", pipelines: [{ name: "ship", steps: [{ name: "work" }] }] })));
  await eventually(() => assert.ok(document.querySelector("#new-job-prompt")));
  assert.equal(document.querySelector("[data-new-job-skeleton]"), null);
});

test("Automations renders list skeleton and shows option loading + retryable errors in both Editor and Run dialogs", { timeout: 30000 }, async context => {
  const listDeferred = deferred();
  let editorOptionsDeferred = deferred();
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

  const { AutomationsPage } = await env.server.ssrLoadModule("/src/automations/automations-page.tsx");
  await env.render(React.createElement(AutomationsPage, { runners: [], onSignedOut: () => {} }));

  // Cold load renders layout-matched automations skeleton.
  assert.ok(document.querySelector("[data-automations-skeleton][role='status'][aria-busy='true']"));
  assert.equal(document.querySelectorAll("[data-automations-skeleton] table [data-skeleton-row]").length, 4);
  assert.equal(document.querySelector("p.page-note[role='status']"), null);

  await act(async () => listDeferred.resolve(connectReply({ automations: [automation] })));
  await eventually(() => assert.equal(document.querySelectorAll("tr[data-automation]").length, 1));
  assert.equal(document.querySelector("[data-automations-skeleton]"), null);

  // Open New automation dialog while options are pending -> shows skeletons + loading status.
  const newBtn = [...document.querySelectorAll("header button")].find(btn => btn.textContent.includes("New automation"));
  await act(async () => newBtn.click());
  assert.ok(document.querySelector('[role="dialog"] [role="status"]'));
  assert.equal(document.querySelectorAll('[role="dialog"] [data-slot="skeleton"]').length, 2);

  // Reject options -> ErrorBanner with Retry renders inside AutomationEditorDialog.
  await act(async () => editorOptionsDeferred.resolve());
  await eventually(() => assert.match(document.querySelector('[role="dialog"] [data-slot="error-banner"][role="alert"]')?.textContent || "", /repositories unavailable|pipelines unavailable/));
  assert.equal(document.querySelector('[role="dialog"] [role="status"]'), null);

  // Retry succeeds and populates selects.
  failOptions = false;
  editorOptionsDeferred = deferred();
  await act(async () => document.querySelector('[role="dialog"] [data-slot="error-banner"] button').click());
  await act(async () => editorOptionsDeferred.resolve());
  await eventually(() => assert.ok(document.querySelector("#automation-edit-repo")));
  assert.equal(document.querySelector('[role="dialog"] [data-slot="error-banner"]'), null);
  await act(async () => document.querySelector('[role="dialog"] button[aria-label="Close"]').click());

  // Open RunAutomationDialog -> shows loading status, surfaces loadError (not dropped), and retries cleanly.
  failOptions = true;
  editorOptionsDeferred = deferred();
  await act(async () => document.querySelector('button[aria-label="Run nightly-audit"]').click());
  assert.ok(document.querySelector('[role="dialog"] [role="status"]'));
  await act(async () => editorOptionsDeferred.resolve());
  await eventually(() => assert.match(document.querySelector('[role="dialog"] [data-slot="error-banner"][role="alert"]')?.textContent || "", /repositories unavailable|pipelines unavailable/));

  failOptions = false;
  editorOptionsDeferred = deferred();
  await act(async () => document.querySelector('[role="dialog"] [data-slot="error-banner"] button').click());
  await act(async () => editorOptionsDeferred.resolve());
  await eventually(() => assert.equal(document.querySelector('[role="dialog"] [data-slot="error-banner"]'), null));
  assert.equal(document.querySelectorAll("#automation-run-repo option").length, 2);
});

test("Settings Account and Team show skeletons on cold load, preserve cached data across tab switches, and clear on sign-out", { timeout: 30000 }, async context => {
  const sessionsPath = "/api/jidoka.v1.IdentityService/ListMySessions";
  const membersPath = "/api/jidoka.v1.TeamService/ListMembers";
  const invitesPath = "/api/jidoka.v1.TeamService/ListInvites";
  let holdRoutes = new Set([sessionsPath, membersPath, invitesPath]);
  const pending = new Map();
  let signedIn = true;
  let memberName = "Boss v1";
  let sessionAgent = "Chrome v1";

  const answer = (schema, init) => c.reply(schema, c.create(schema, init));
  const respond = path => {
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
          if (!pending.has(path)) pending.set(path, []);
          pending.get(path).push(() => resolve(respond(path)));
        });
      }
      return respond(path);
    },
  });

  const release = async url => {
    await eventually(() => assert.ok((pending.get(url) || []).length > 0, `expected pending request for ${url}`));
    const resolvers = pending.get(url).splice(0);
    await act(async () => { for (const done of resolvers) done(); });
  };

  const go = async hash => act(async () => {
    window.location.hash = hash;
    window.dispatchEvent(new window.HashChangeEvent("hashchange"));
  });

  await env.mountApp();

  // Cold load on My Account shows SettingsHead + SessionsSkeleton (no bare Loading sessions).
  await eventually(() => assert.equal(document.querySelector("h1")?.textContent, "My Account"));
  assert.ok(document.querySelector("[data-settings-sub]"));
  assert.ok(document.querySelector("[data-settings-skeleton][role='status'][aria-busy='true']"));
  assert.equal(document.querySelectorAll("[data-settings-skeleton] [data-skeleton-row]").length, 2);
  assert.equal(document.querySelector("p.page-note[role='status']"), null);
  assert.equal(document.querySelector("[data-settings-refresh]"), null);

  await release(sessionsPath);
  await eventually(() => assert.match(document.querySelector('table[aria-label="Sessions"]')?.textContent || "", /Chrome v1/));
  assert.equal(document.querySelector("[data-settings-skeleton]"), null);

  // Cold load on Team shows SettingsHead + TeamMembersSkeleton + TeamInvitesSkeleton.
  await go("#/settings/team");
  await eventually(() => assert.equal(document.querySelector("h1")?.textContent, "Team"));
  assert.ok(document.querySelector("[data-settings-sub]"));
  const skeletons = [...document.querySelectorAll("[data-settings-skeleton][role='status'][aria-busy='true']")];
  assert.deepEqual(skeletons.map(skeleton => skeleton.querySelectorAll("[data-skeleton-row]").length), [3, 2], "members, then invites, in the shape of their tables");
  assert.equal(document.querySelector("p.page-note[role='status']"), null);

  await release(membersPath);
  await release(invitesPath);
  await eventually(() => assert.match(document.querySelector('tr[data-member="boss"]')?.textContent || "", /Boss v1/));
  assert.ok(document.querySelector('tr[data-invite="inv_1"]'));

  // Switch back to My Account while requests are held: cached sessions render immediately with refresh spinner.
  sessionAgent = "Chrome v2";
  await go("#/settings/account");
  assert.equal(document.querySelector("h1")?.textContent, "My Account");
  assert.equal(document.querySelector("[data-settings-skeleton]"), null, "Account renders cached sessions immediately");
  assert.match(document.querySelector('table[aria-label="Sessions"]')?.textContent || "", /Chrome v1/);
  assert.ok(document.querySelector('[data-settings-refresh][aria-label="Refreshing My Account"]'));
  await release(sessionsPath);
  await eventually(() => assert.match(document.querySelector('table[aria-label="Sessions"]')?.textContent || "", /Chrome v2/));
  await eventually(() => assert.equal(document.querySelector("[data-settings-refresh]"), null));

  // Switch back to Team while requests are held: cached members & invites render immediately with refresh spinner.
  memberName = "Boss v2";
  await go("#/settings/team");
  assert.equal(document.querySelector("h1")?.textContent, "Team");
  assert.equal(document.querySelector("[data-settings-skeleton]"), null, "Team renders cached content immediately");
  assert.match(document.querySelector('tr[data-member="boss"]')?.textContent || "", /Boss v1/);
  assert.ok(document.querySelector('[data-settings-refresh][aria-label="Refreshing Team"]'));
  await release(membersPath);
  await release(invitesPath);
  await eventually(() => assert.match(document.querySelector('tr[data-member="boss"]')?.textContent || "", /Boss v2/));
  await eventually(() => assert.equal(document.querySelector("[data-settings-refresh]"), null));

  // Sign out clears useResource cache so Team cold-loads with skeletons on next sign-in.
  await act(async () => document.querySelector('button[aria-label="Sign out"]').click());
  await eventually(() => assert.ok(document.querySelector("#token")));
  const tokenInput = document.querySelector("#token");
  const setter = Object.getOwnPropertyDescriptor(Object.getPrototypeOf(tokenInput), "value").set;
  await act(async () => {
    setter.call(tokenInput, "good");
    tokenInput.dispatchEvent(new window.Event("input", { bubbles: true }));
  });
  await act(async () => document.querySelector("form button").click());
  await eventually(() => assert.equal(document.querySelector("h1")?.textContent, "Team"));
  assert.equal(document.querySelectorAll("[data-settings-skeleton]").length, 2, "Team cache cleared on sign-out");
});

// selectTab picks a dashboard tab the way a pointer does: Radix tabs switch on
// mousedown, not click.
async function selectTab(name) {
  const tab = [...document.querySelectorAll('[role="tab"]')].find(element => element.textContent === name);
  await act(async () => tab.dispatchEvent(new window.MouseEvent("mousedown", { bubbles: true, button: 0 })));
}
