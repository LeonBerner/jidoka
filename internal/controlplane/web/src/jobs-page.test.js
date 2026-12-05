import assert from "node:assert/strict";
import test from "node:test";
import React, { act } from "react";
import { JSDOM } from "jsdom";
import { testVite } from "./test-vite.js";
import { connectRequest, contract, runner } from "./test-fixtures.js";

const c = await contract();
const { JobState, PullRequestState, MergeDecision, MergeRisk, job } = c;

const stateNames = { working: JobState.QUEUED, running: JobState.RUNNING, waiting: JobState.WAITING, pr_ready: JobState.PR_READY, done: JobState.DONE, failed: JobState.FAILED };

function makeJob(index, { state = "done", source = "api", minutesAgo = index, ...rest } = {}) {
  const time = Date.UTC(2026, 10, 24, 12, 0, 0) - minutesAgo * 60_000;
  return job({
    id: `t_${String(index).padStart(4, "0")}`,
    title: `Job #${index}`,
    repository: "owner/repo",
    pipeline: "default",
    state: stateNames[state],
    source,
    createdAt: time,
    updatedAt: time,
    ...rest,
  });
}

function setupDOM(initialView = "board") {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/jobs" });
  const previous = new Map();
  for (const name of ["window", "document", "navigator", "HTMLElement", "MouseEvent", "Event", "localStorage", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;
  dom.window.localStorage.setItem("jidoka-jobs-view", initialView);
  return {
    dom,
    cleanup() {
      dom.window.close();
      for (const [name, descriptor] of previous) {
        if (descriptor) Object.defineProperty(globalThis, name, descriptor);
        else delete globalThis[name];
      }
    },
  };
}

async function eventually(check, attempts = 60) {
  for (let i = 0; i < attempts; i++) {
    try { check(); return; } catch (error) { if (i === attempts - 1) throw error; }
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }
}

test("Board caps Done to 20 cards, keeps Queued and Running uncapped, and jumps to paginated List past 200 jobs", { timeout: 30000 }, async context => {
  const { dom, cleanup } = setupDOM("board");
  const server = await testVite();
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(document.getElementById("root"));
  context.after(async () => {
    await act(async () => root.unmount());
    cleanup();
  });

  // 23 active jobs (12 queued + 11 running) + 215 finished jobs = 238 total (> 200 cliff).
  const queued = Array.from({ length: 12 }, (_, i) => makeJob(i + 1, { state: "working", source: "web", minutesAgo: 400 + i }));
  const running = Array.from({ length: 11 }, (_, i) => makeJob(100 + i, { state: "running", source: "linear", minutesAgo: 300 + i }));
  const finished = Array.from({ length: 215 }, (_, i) => makeJob(1000 + i, {
    state: i % 5 === 0 ? "failed" : "done",
    source: i % 2 === 0 ? "linear" : "api",
    minutesAgo: i,
  }));
  const serve = c.listJobsServer([...finished, ...running, ...queued]);
  const runners = [runner({ name: "runner-1", jobs: running.map(item => ({ jobId: item.id, step: "work" })) })];
  const requests = [];

  globalThis.fetch = async (url, init) => {
    requests.push(connectRequest(url, init));
    return serve(url, init);
  };

  const { JobsPage } = await server.ssrLoadModule("/src/jobs/jobs-page.tsx");
  await act(async () => root.render(React.createElement(JobsPage, { runners, onSignedOut() {} })));

  // Board shows all 12 Queued, all 11 Running, and caps Done to 20 cards while showing total 215.
  await eventually(() => assert.equal(document.querySelectorAll('[aria-labelledby="board-done"] [data-job-card]').length, 20));
  assert.equal(document.querySelectorAll('[aria-labelledby="board-queued"] [data-job-card]').length, 12, "all Queued jobs stay visible");
  assert.equal(document.querySelectorAll('[aria-labelledby="board-running"] [data-job-card]').length, 11, "all Running jobs stay visible");
  assert.equal(document.querySelector('#board-done [data-board-count]').textContent, "215");
  assert.match(document.querySelector("[data-board-summary]").textContent, /Showing 20 of 215/);

  // Footer button switches to List view and fetches page 1 (limit 50, offset 0).
  const viewAll = [...document.querySelectorAll('[aria-labelledby="board-done"] button')].find(button => button.textContent === "View all in List");
  assert.equal(viewAll.textContent, "View all in List");
  await act(async () => viewAll.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));

  await eventually(() => assert.equal(document.querySelectorAll("[data-job-row]").length, 50));
  assert.equal(dom.window.localStorage.getItem("jidoka-jobs-view"), "list");
  assert.equal(document.querySelector("[data-pagination-summary]").textContent, "Showing 1 to 50 of 238");
  assert.equal(document.querySelector("[data-pagination-page]").textContent, "Page 1 of 5");

  const prevButton = () => [...document.querySelectorAll(`nav[aria-label="Jobs pages"] button`)].find(btn => btn.textContent.includes("Previous"));
  const nextButton = () => [...document.querySelectorAll(`nav[aria-label="Jobs pages"] button`)].find(btn => btn.textContent.includes("Next"));
  assert.equal(prevButton().disabled, true);
  assert.equal(nextButton().disabled, false);

  // Navigate to Page 5 (offset 200), proving rows beyond 200 are browsable.
  for (let expectedPage = 2; expectedPage <= 5; expectedPage++) {
    await act(async () => nextButton().dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
    await eventually(() => assert.equal(document.querySelector("[data-pagination-page]").textContent, `Page ${expectedPage} of 5`));
  }
  assert.equal(document.querySelector("[data-pagination-summary]").textContent, "Showing 201 to 238 of 238");
  assert.equal(document.querySelectorAll("[data-job-row]").length, 38);
  assert.equal(prevButton().disabled, false);
  assert.equal(nextButton().disabled, true);
  assert.ok(requests.some(request => request.limit === 50 && request.offset === 200), `expected offset=200 request, got ${JSON.stringify(requests)}`);

  // Step back to Page 4.
  await act(async () => prevButton().dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
  await eventually(() => assert.equal(document.querySelector("[data-pagination-page]").textContent, "Page 4 of 5"));
  assert.equal(document.querySelector("[data-pagination-summary]").textContent, "Showing 151 to 200 of 238");

  // Applying a quick filter resets to Page 1 and asks for the failed jobs.
  const failedChip = document.querySelector('[aria-label="Show jobs that are"] [data-value="failed"]');
  assert.equal(failedChip.querySelector(`[data-slot="segmented-count"]`).textContent, "43", "chip counts span all 238 jobs");
  await act(async () => failedChip.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
  await eventually(() => assert.equal(document.querySelectorAll("[data-job-row]").length, 43));
  assert.equal(document.querySelector('nav[aria-label="Jobs pages"]'), null, "single-page results hide pagination controls");
  assert.ok(requests.some(request => request.states?.join() === "JOB_STATE_FAILED" && request.limit === 50 && !request.offset));
});

test("Board cards and List rows show Low, Medium, and High merge-gate risk badges and omit them when absent", { timeout: 30000 }, async context => {
  const { dom, cleanup } = setupDOM("board");
  const server = await testVite();
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(document.getElementById("root"));
  context.after(async () => {
    await act(async () => root.unmount());
    cleanup();
  });

  const pullRequest = (number, state, extra = {}) => ({ number, url: `https://github.com/owner/repo/pull/${number}`, state, ...extra });
  const jobs = [
    makeJob(1, {
      state: "done", source: "linear", minutesAgo: 1,
      title: "Auto-merged low risk",
      pullRequest: pullRequest(101, PullRequestState.MERGED),
      mergeGate: { decision: MergeDecision.APPROVE, risk: MergeRisk.LOW, reason: "Small docs update covered by tests." },
    }),
    makeJob(2, {
      state: "pr_ready", source: "linear", minutesAgo: 2,
      title: "Held medium risk",
      pullRequest: pullRequest(102, PullRequestState.OPEN),
      mergeGate: { decision: MergeDecision.APPROVE, risk: MergeRisk.MEDIUM, reason: "Changes API response schema." },
    }),
    makeJob(3, {
      state: "pr_ready", source: "api", minutesAgo: 3,
      title: "Held high risk",
      pullRequest: pullRequest(103, PullRequestState.OPEN),
      mergeGate: { decision: MergeDecision.HUMAN_REVIEW, risk: MergeRisk.HIGH, reason: "Alters authentication token handling." },
    }),
    makeJob(4, { state: "working", source: "web", minutesAgo: 4, title: "Plain queued job" }),
    makeJob(5, {
      state: "pr_ready", source: "api", minutesAgo: 5,
      title: "Legacy PR without merge gate",
      pullRequest: pullRequest(105, PullRequestState.OPEN),
    }),
  ];

  const { JobsPage } = await server.ssrLoadModule("/src/jobs/jobs-page.tsx");
  await act(async () => root.render(React.createElement(JobsPage, { jobs, runners: [], loaded: true })));

  const cardByTitle = title => [...document.querySelectorAll("[data-job-card]")].find(card => card.querySelector("[data-job-title]")?.textContent === title);

  const lowCard = cardByTitle("Auto-merged low risk");
  assert.ok(lowCard.querySelector("[data-job-badges] .pr-chip"), "PR chip stays in card footer");
  const lowBadge = lowCard.querySelector('[data-job-badges] .risk-badge[data-risk="low"]');
  assert.ok(lowBadge, "expected Low risk badge in [data-job-badges]");
  assert.equal(lowBadge.textContent, "Low");
  assert.match(lowBadge.getAttribute("title"), /Small docs update covered by tests\./);

  const mediumCard = cardByTitle("Held medium risk");
  assert.ok(mediumCard.querySelector("[data-job-badges] .pr-chip"));
  const mediumBadge = mediumCard.querySelector('[data-job-badges] .risk-badge[data-risk="medium"]');
  assert.ok(mediumBadge, "expected Medium risk badge in [data-job-badges]");
  assert.equal(mediumBadge.textContent, "Medium");

  const highCard = cardByTitle("Held high risk");
  assert.ok(highCard.querySelector("[data-job-badges] .pr-chip"));
  const highBadge = highCard.querySelector('[data-job-badges] .risk-badge[data-risk="high"]');
  assert.ok(highBadge, "expected High risk badge in [data-job-badges]");
  assert.equal(highBadge.textContent, "High");

  const plainCard = cardByTitle("Plain queued job");
  assert.equal(plainCard.querySelector("[data-pipeline]")?.textContent, "default", "queued card shows its pipeline badge");
  assert.equal(plainCard.querySelector(".pr-chip"), null);
  assert.equal(plainCard.querySelector(".risk-badge"), null);

  const legacyCard = cardByTitle("Legacy PR without merge gate");
  assert.ok(legacyCard.querySelector("[data-job-badges] .pr-chip"));
  assert.equal(legacyCard.querySelector(".risk-badge"), null, "card without a merge gate risk shows no risk badge");

  // Switch to List view and verify the Risk column renders matching badges cleanly.
  const listButton = [...document.querySelectorAll(`[aria-label="Show jobs as"] button`)].find(button => button.textContent.includes("List"));
  await act(async () => listButton.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));

  assert.equal(document.querySelector(`th[data-column="risk"]`)?.textContent, "Risk");
  const rowByTitle = title => [...document.querySelectorAll("[data-job-row]")].find(row => row.querySelector("[data-job-title]")?.textContent === title);

  assert.equal(rowByTitle("Auto-merged low risk").querySelector('[data-column="risk"] .risk-badge[data-risk="low"]')?.textContent, "Low");
  assert.equal(rowByTitle("Held medium risk").querySelector('[data-column="risk"] .risk-badge[data-risk="medium"]')?.textContent, "Medium");
  assert.equal(rowByTitle("Held high risk").querySelector('[data-column="risk"] .risk-badge[data-risk="high"]')?.textContent, "High");
  assert.equal(rowByTitle("Plain queued job").querySelector(`[data-column="risk"] .risk-badge`), null);
  assert.equal(rowByTitle("Legacy PR without merge gate").querySelector(`[data-column="risk"] .risk-badge`), null);
});

test("Board places auto-merging PRs waiting on CI in Running with Waiting for CI status, not Review", { timeout: 30000 }, async context => {
  const { dom, cleanup } = setupDOM("board");
  const server = await testVite();
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(document.getElementById("root"));
  context.after(async () => {
    await act(async () => root.unmount());
    cleanup();
  });

  const jobs = [
    makeJob(1, {
      state: "pr_ready", source: "linear", minutesAgo: 1,
      title: "Approved PR waiting on CI",
      pullRequest: { number: 201, url: "https://github.com/owner/repo/pull/201", state: PullRequestState.OPEN, waitsForChecks: true },
    }),
    makeJob(2, {
      state: "pr_ready", source: "linear", minutesAgo: 2,
      title: "Held PR needing review",
      pullRequest: { number: 202, url: "https://github.com/owner/repo/pull/202", state: PullRequestState.OPEN },
    }),
  ];

  const { JobsPage } = await server.ssrLoadModule("/src/jobs/jobs-page.tsx");
  await act(async () => root.render(React.createElement(JobsPage, { jobs, runners: [], loaded: true })));

  const runningTitles = [...document.querySelectorAll('[aria-labelledby="board-running"] [data-job-title]')].map(el => el.textContent);
  const reviewTitles = [...document.querySelectorAll('[aria-labelledby="board-needs_you"] [data-job-title]')].map(el => el.textContent);
  assert.deepEqual(runningTitles, ["Approved PR waiting on CI"]);
  assert.deepEqual(reviewTitles, ["Held PR needing review"]);

  const ciCard = document.querySelector('[aria-labelledby="board-running"] [data-job-card][data-state="waiting_for_ci"]');
  assert.ok(ciCard, "expected waiting_for_ci card in Running column");
  assert.match(ciCard.querySelector(`[data-slot="status-badge"][data-andon="running"]`)?.textContent || "", /Waiting for CI/);

  // Switch to List view and confirm the Status column distinguishes Waiting for CI from Needs you.
  const listButton = [...document.querySelectorAll(`[aria-label="Show jobs as"] button`)].find(button => button.textContent.includes("List"));
  await act(async () => listButton.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
  const rowByTitle = title => [...document.querySelectorAll("[data-job-row]")].find(row => row.querySelector("[data-job-title]")?.textContent === title);
  assert.match(rowByTitle("Approved PR waiting on CI").querySelector(`[data-slot="status-badge"][data-andon="running"]`)?.textContent || "", /Waiting for CI/);
  assert.match(rowByTitle("Held PR needing review").querySelector(`[data-slot="status-badge"][data-andon="attention"]`)?.textContent || "", /Needs you/);
});

test("Board places waiting gate jobs in Review with a Needs approval badge and includes them in Needs a person", { timeout: 30000 }, async context => {
  const { dom, cleanup } = setupDOM("board");
  const server = await testVite();
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(document.getElementById("root"));
  context.after(async () => {
    await act(async () => root.unmount());
    cleanup();
  });

  const jobs = [
    makeJob(1, {
      state: "waiting", source: "linear", minutesAgo: 1,
      title: "Approve production deploy",
      gate: { step: "approve-prod", message: "Promote build to production?" },
    }),
    makeJob(2, {
      state: "pr_ready", source: "linear", minutesAgo: 2,
      title: "Open PR needing review",
      pullRequest: { number: 301, url: "https://github.com/owner/repo/pull/301", state: PullRequestState.OPEN },
    }),
    makeJob(3, { state: "done", source: "api", minutesAgo: 3, title: "Finished job" }),
  ];

  const { JobsPage } = await server.ssrLoadModule("/src/jobs/jobs-page.tsx");
  await act(async () => root.render(React.createElement(JobsPage, { jobs, runners: [], loaded: true })));

  const reviewTitles = [...document.querySelectorAll('[aria-labelledby="board-needs_you"] [data-job-title]')].map(el => el.textContent);
  assert.deepEqual(reviewTitles, ["Approve production deploy", "Open PR needing review"]);
  assert.equal(document.querySelector("#board-needs_you [data-board-count]")?.textContent, "2");

  const gateCard = document.querySelector('[aria-labelledby="board-needs_you"] [data-job-card][data-state="waiting"]');
  assert.ok(gateCard, "expected waiting card in Review column");
  const gateBadge = gateCard.querySelector('[data-job-badges] [data-slot="status-badge"][data-andon="attention"]');
  assert.ok(gateBadge, "expected an attention badge in the waiting card's badges");
  assert.equal(gateBadge.textContent, "Needs approval");
  assert.match(gateBadge.getAttribute("title") || "", /Promote build to production\?/);

  // Needs a person filter counts and matches both waiting and pr_ready jobs.
  const needsPersonChip = document.querySelector('[aria-label="Show jobs that are"] [data-value="needs_person"]');
  assert.equal(needsPersonChip.querySelector(`[data-slot="segmented-count"]`)?.textContent, "2");
  await act(async () => needsPersonChip.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
  const filteredTitles = [...document.querySelectorAll("[data-job-title]")].map(el => el.textContent);
  assert.deepEqual(filteredTitles, ["Approve production deploy", "Open PR needing review"]);

  // Switch to List view and verify Waiting status pill renders cleanly.
  const listButton = [...document.querySelectorAll(`[aria-label="Show jobs as"] button`)].find(button => button.textContent.includes("List"));
  await act(async () => listButton.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
  const rowByTitle = title => [...document.querySelectorAll("[data-job-row]")].find(row => row.querySelector("[data-job-title]")?.textContent === title);
  assert.match(rowByTitle("Approve production deploy").querySelector(`[data-slot="status-badge"][data-andon="attention"]`)?.textContent || "", /Needs approval/);
});

test("Board cards show pipeline badges and Trigger source icon so parent and child jobs are distinct", { timeout: 30000 }, async context => {
  const { dom, cleanup } = setupDOM("board");
  const server = await testVite();
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(document.getElementById("root"));
  context.after(async () => {
    await act(async () => root.unmount());
    cleanup();
  });

  const jobs = [
    makeJob(1, { state: "done", source: "linear", minutesAgo: 2, title: "Ship billing v2", pipeline: "feature" }),
    makeJob(2, { state: "working", source: "trigger", minutesAgo: 1, title: "Ship billing v2", pipeline: "deploy", parentId: "t_0001" }),
  ];

  const { JobsPage } = await server.ssrLoadModule("/src/jobs/jobs-page.tsx");
  await act(async () => root.render(React.createElement(JobsPage, { jobs, runners: [], loaded: true })));

  const doneCard = document.querySelector('[aria-labelledby="board-done"] [data-job-card]');
  const queuedCard = document.querySelector('[aria-labelledby="board-queued"] [data-job-card]');
  assert.equal(doneCard.querySelector("[data-pipeline]")?.textContent, "feature");
  assert.equal(doneCard.querySelector("[data-pipeline]")?.getAttribute("title"), "Pipeline: feature");
  assert.equal(queuedCard.querySelector("[data-pipeline]")?.textContent, "deploy");
  assert.equal(queuedCard.querySelector("[data-pipeline]")?.getAttribute("title"), "Pipeline: deploy");
  assert.ok(queuedCard.querySelector('.source[data-source="trigger"] svg'), "trigger source renders its icon");
  assert.equal(queuedCard.querySelector('.source[data-source="trigger"]')?.getAttribute("title"), "Trigger");

  // List view column header says Pipeline and reads the job's pipeline.
  await act(async () => [...document.querySelectorAll(`[aria-label="Show jobs as"] button`)].find(btn => btn.textContent === "List").click());
  assert.equal(document.querySelector(`th[data-column="pipeline"]`)?.textContent, "Pipeline");
  assert.deepEqual([...document.querySelectorAll(`td[data-column="pipeline"]`)].map(td => td.textContent), ["deploy", "feature"]);
});

test("Jobs empty state renders structured panel with role-aware New job CTA, Automations link, and API pointer", { timeout: 30000 }, async context => {
  const { cleanup } = setupDOM("board");
  const server = await testVite();
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(document.getElementById("root"));
  context.after(async () => {
    await act(async () => root.unmount());
    cleanup();
  });

  const { JobsPage } = await server.ssrLoadModule("/src/jobs/jobs-page.tsx");

  for (const role of [c.UserRole.ADMIN, c.UserRole.MEMBER]) {
    await act(async () => root.render(React.createElement(JobsPage, { jobs: [], runners: [], loaded: true, role })));
    const panel = document.querySelector('[data-slot="empty-state"]');
    assert.ok(panel, `${role} sees structured jobs-empty panel`);
    assert.match(panel.textContent, /No jobs yet/);
    assert.match(panel.textContent, /POST \/jidoka\/run/);
    assert.ok(panel.querySelector('a[href="#/new"]'), `${role} sees New job CTA`);
    assert.ok(panel.querySelector('a[href="#/automations"]'), `${role} sees Automations link`);
  }

  await act(async () => root.render(React.createElement(JobsPage, { jobs: [], runners: [], loaded: true, role: c.UserRole.VIEWER })));
  const viewerPanel = document.querySelector('[data-slot="empty-state"]');
  assert.ok(viewerPanel, "viewer sees structured jobs-empty panel");
  assert.equal(document.querySelector('a[href="#/new"]'), null, "viewer must not see New job CTA");
  assert.ok(viewerPanel.querySelector('a[href="#/automations"]'), "viewer still sees Automations pointer");
  assert.match(viewerPanel.textContent, /POST \/jidoka\/run/);
});
