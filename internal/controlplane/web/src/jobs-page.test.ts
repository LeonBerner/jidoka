import { expect, test } from "vitest";
import React, { act } from "react";
import { JSDOM } from "jsdom";
import { connectRequest, runner } from "./test-fixtures";

import * as c from "./test-fixtures";
import { query, queryAll } from "./test-dom";
const { JobState, PullRequestState, MergeDecision, MergeRisk, job } = c;

const stateNames = { working: JobState.QUEUED, running: JobState.RUNNING, waiting: JobState.WAITING, pr_ready: JobState.PR_READY, done: JobState.DONE, failed: JobState.FAILED };

type JobFields = Omit<NonNullable<Parameters<typeof job>[0]>, "state"> & { state?: keyof typeof stateNames; minutesAgo?: number };

function required<T>(value: T | undefined, what: string): T {
  if (value === undefined) throw new Error(`no ${what}`);
  return value;
}

function makeJob(index: number, { state = "done", source = "api", minutesAgo = index, ...rest }: JobFields = {}) {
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
  const previous = new Map<string, PropertyDescriptor | undefined>();
  for (const name of ["window", "document", "navigator", "HTMLElement", "MouseEvent", "Event", "localStorage", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: Reflect.get(dom.window, name) });
  }
  Reflect.set(globalThis, "IS_REACT_ACT_ENVIRONMENT", true);
  dom.window.localStorage.setItem("jidoka-jobs-view", initialView);
  return {
    dom,
    cleanup() {
      dom.window.close();
      for (const [name, descriptor] of previous) {
        if (descriptor) Object.defineProperty(globalThis, name, descriptor);
        else Reflect.deleteProperty(globalThis, name);
      }
    },
  };
}

async function eventually(check: () => void, attempts = 60) {
  for (let i = 0; i < attempts; i++) {
    try { check(); return; } catch (error) { if (i === attempts - 1) throw error; }
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }
}

test("Board caps Done to 20 cards, keeps Queued and Running uncapped, and jumps to paginated List past 200 jobs", { timeout: 30000 }, async context => {
  const { dom, cleanup } = setupDOM("board");
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(query("#root"));
  context.onTestFinished(async () => {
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
  const requests: { limit?: number; offset?: number; states?: string[] }[] = [];

  globalThis.fetch = async (url, init) => {
    requests.push(connectRequest<{ limit?: number; offset?: number; states?: string[] }>(url, init));
    return serve(url, init);
  };

  const { JobsPage } = await (await import("@/jobs/jobs-page"));
  await act(async () => root.render(React.createElement(JobsPage, { runners, onSignedOut() {} })));

  // Board shows all 12 Queued, all 11 Running, and caps Done to 20 cards while showing total 215.
  await eventually(() => expect(document.querySelectorAll('[aria-labelledby="board-done"] [data-job-card]').length).toBe(20));
  expect(document.querySelectorAll('[aria-labelledby="board-queued"] [data-job-card]').length, "all Queued jobs stay visible").toBe(12);
  expect(document.querySelectorAll('[aria-labelledby="board-running"] [data-job-card]').length, "all Running jobs stay visible").toBe(11);
  expect(query('#board-done [data-board-count]').textContent).toBe("215");
  expect(query("[data-board-summary]").textContent).toMatch(/Showing 20 of 215/);

  // Footer button switches to List view and fetches page 1 (limit 50, offset 0).
  const viewAll = required(queryAll('[aria-labelledby="board-done"] button').find(button => button.textContent === "View all in List"), "View all in List button");
  expect(viewAll.textContent).toBe("View all in List");
  await act(async () => viewAll.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));

  await eventually(() => expect(document.querySelectorAll("[data-job-row]").length).toBe(50));
  expect(dom.window.localStorage.getItem("jidoka-jobs-view")).toBe("list");
  expect(query("[data-pagination-summary]").textContent).toBe("Showing 1 to 50 of 238");
  expect(query("[data-pagination-page]").textContent).toBe("Page 1 of 5");

  const prevButton = () => required(queryAll<HTMLButtonElement>(`nav[aria-label="Jobs pages"] button`).find(btn => btn.textContent?.includes("Previous")), "Previous button");
  const nextButton = () => required(queryAll<HTMLButtonElement>(`nav[aria-label="Jobs pages"] button`).find(btn => btn.textContent?.includes("Next")), "Next button");
  expect(prevButton().disabled).toBe(true);
  expect(nextButton().disabled).toBe(false);

  // Navigate to Page 5 (offset 200), proving rows beyond 200 are browsable.
  for (let expectedPage = 2; expectedPage <= 5; expectedPage++) {
    await act(async () => nextButton().dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
    await eventually(() => expect(query("[data-pagination-page]").textContent).toBe(`Page ${expectedPage} of 5`));
  }
  expect(query("[data-pagination-summary]").textContent).toBe("Showing 201 to 238 of 238");
  expect(document.querySelectorAll("[data-job-row]").length).toBe(38);
  expect(prevButton().disabled).toBe(false);
  expect(nextButton().disabled).toBe(true);
  expect(requests.some(request => request.limit === 50 && request.offset === 200), `expected offset=200 request, got ${JSON.stringify(requests)}`).toBeTruthy();

  // Step back to Page 4.
  await act(async () => prevButton().dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
  await eventually(() => expect(query("[data-pagination-page]").textContent).toBe("Page 4 of 5"));
  expect(query("[data-pagination-summary]").textContent).toBe("Showing 151 to 200 of 238");

  // Applying a quick filter resets to Page 1 and asks for the failed jobs.
  const failedChip = query('[aria-label="Show jobs that are"] [data-value="failed"]');
  expect(query(`[data-slot="segmented-count"]`, failedChip).textContent, "chip counts span all 238 jobs").toBe("43");
  await act(async () => failedChip.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
  await eventually(() => expect(document.querySelectorAll("[data-job-row]").length).toBe(43));
  expect(document.querySelector('nav[aria-label="Jobs pages"]'), "single-page results hide pagination controls").toBe(null);
  expect(requests.some(request => request.states?.join() === "JOB_STATE_FAILED" && request.limit === 50 && !request.offset)).toBeTruthy();
});

test("Board cards and List rows show Low, Medium, and High merge-gate risk badges and omit them when absent", { timeout: 30000 }, async context => {
  const { dom, cleanup } = setupDOM("board");
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(query("#root"));
  context.onTestFinished(async () => {
    await act(async () => root.unmount());
    cleanup();
  });

  const pullRequest = (number: number, state: c.PullRequestState, extra: c.Friendly<typeof c.PullRequestSchema> = {}) => ({ number, url: `https://github.com/owner/repo/pull/${number}`, state, ...extra });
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

  const { JobsPage } = await (await import("@/jobs/jobs-page"));
  await act(async () => root.render(React.createElement(JobsPage, { jobs, runners: [], loaded: true })));

  const cardByTitle = (title: string) => required(queryAll("[data-job-card]").find(card => card.querySelector("[data-job-title]")?.textContent === title), `card ${title}`);

  const lowCard = cardByTitle("Auto-merged low risk");
  expect(lowCard.querySelector("[data-job-badges] .pr-chip"), "PR chip stays in card footer").toBeTruthy();
  const lowBadge = query('[data-job-badges] .risk-badge[data-risk="low"]', lowCard);
  expect(lowBadge, "expected Low risk badge in [data-job-badges]").toBeTruthy();
  expect(lowBadge.textContent).toBe("Low");
  expect(lowBadge.getAttribute("title")).toMatch(/Small docs update covered by tests\./);

  const mediumCard = cardByTitle("Held medium risk");
  expect(mediumCard.querySelector("[data-job-badges] .pr-chip")).toBeTruthy();
  const mediumBadge = query('[data-job-badges] .risk-badge[data-risk="medium"]', mediumCard);
  expect(mediumBadge, "expected Medium risk badge in [data-job-badges]").toBeTruthy();
  expect(mediumBadge.textContent).toBe("Medium");

  const highCard = cardByTitle("Held high risk");
  expect(highCard.querySelector("[data-job-badges] .pr-chip")).toBeTruthy();
  const highBadge = query('[data-job-badges] .risk-badge[data-risk="high"]', highCard);
  expect(highBadge, "expected High risk badge in [data-job-badges]").toBeTruthy();
  expect(highBadge.textContent).toBe("High");

  const plainCard = cardByTitle("Plain queued job");
  expect(plainCard.querySelector("[data-pipeline]")?.textContent, "queued card shows its pipeline badge").toBe("default");
  expect(plainCard.querySelector(".pr-chip")).toBe(null);
  expect(plainCard.querySelector(".risk-badge")).toBe(null);

  const legacyCard = cardByTitle("Legacy PR without merge gate");
  expect(legacyCard.querySelector("[data-job-badges] .pr-chip")).toBeTruthy();
  expect(legacyCard.querySelector(".risk-badge"), "card without a merge gate risk shows no risk badge").toBe(null);

  // Switch to List view and verify the Risk column renders matching badges cleanly.
  const listButton = required(queryAll(`[aria-label="Show jobs as"] button`).find(button => button.textContent?.includes("List")), "List button");
  await act(async () => listButton.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));

  expect(document.querySelector(`th[data-column="risk"]`)?.textContent).toBe("Risk");
  const rowByTitle = (title: string) => required(queryAll("[data-job-row]").find(row => row.querySelector("[data-job-title]")?.textContent === title), `row ${title}`);

  expect(rowByTitle("Auto-merged low risk").querySelector('[data-column="risk"] .risk-badge[data-risk="low"]')?.textContent).toBe("Low");
  expect(rowByTitle("Held medium risk").querySelector('[data-column="risk"] .risk-badge[data-risk="medium"]')?.textContent).toBe("Medium");
  expect(rowByTitle("Held high risk").querySelector('[data-column="risk"] .risk-badge[data-risk="high"]')?.textContent).toBe("High");
  expect(rowByTitle("Plain queued job").querySelector(`[data-column="risk"] .risk-badge`)).toBe(null);
  expect(rowByTitle("Legacy PR without merge gate").querySelector(`[data-column="risk"] .risk-badge`)).toBe(null);
});

test("Board places auto-merging PRs waiting on CI in Running with Waiting for CI status, not Review", { timeout: 30000 }, async context => {
  const { dom, cleanup } = setupDOM("board");
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(query("#root"));
  context.onTestFinished(async () => {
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

  const { JobsPage } = await (await import("@/jobs/jobs-page"));
  await act(async () => root.render(React.createElement(JobsPage, { jobs, runners: [], loaded: true })));

  const runningTitles = queryAll('[aria-labelledby="board-running"] [data-job-title]').map(el => el.textContent);
  const reviewTitles = queryAll('[aria-labelledby="board-needs_you"] [data-job-title]').map(el => el.textContent);
  expect(runningTitles).toStrictEqual(["Approved PR waiting on CI"]);
  expect(reviewTitles).toStrictEqual(["Held PR needing review"]);

  const ciCard = query('[aria-labelledby="board-running"] [data-job-card][data-state="waiting_for_ci"]');
  expect(ciCard, "expected waiting_for_ci card in Running column").toBeTruthy();
  expect(ciCard.querySelector(`[data-slot="status-badge"][data-andon="running"]`)?.textContent || "").toMatch(/Waiting for CI/);

  // Switch to List view and confirm the Status column distinguishes Waiting for CI from Needs you.
  const listButton = required(queryAll(`[aria-label="Show jobs as"] button`).find(button => button.textContent?.includes("List")), "List button");
  await act(async () => listButton.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
  const rowByTitle = (title: string) => required(queryAll("[data-job-row]").find(row => row.querySelector("[data-job-title]")?.textContent === title), `row ${title}`);
  expect(rowByTitle("Approved PR waiting on CI").querySelector(`[data-slot="status-badge"][data-andon="running"]`)?.textContent || "").toMatch(/Waiting for CI/);
  expect(rowByTitle("Held PR needing review").querySelector(`[data-slot="status-badge"][data-andon="attention"]`)?.textContent || "").toMatch(/Needs you/);
});

test("Board places waiting gate jobs in Review with a Needs approval badge and includes them in Needs a person", { timeout: 30000 }, async context => {
  const { dom, cleanup } = setupDOM("board");
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(query("#root"));
  context.onTestFinished(async () => {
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

  const { JobsPage } = await (await import("@/jobs/jobs-page"));
  await act(async () => root.render(React.createElement(JobsPage, { jobs, runners: [], loaded: true })));

  const reviewTitles = queryAll('[aria-labelledby="board-needs_you"] [data-job-title]').map(el => el.textContent);
  expect(reviewTitles).toStrictEqual(["Approve production deploy", "Open PR needing review"]);
  expect(document.querySelector("#board-needs_you [data-board-count]")?.textContent).toBe("2");

  const gateCard = query('[aria-labelledby="board-needs_you"] [data-job-card][data-state="waiting"]');
  expect(gateCard, "expected waiting card in Review column").toBeTruthy();
  const gateBadge = query('[data-job-badges] [data-slot="status-badge"][data-andon="attention"]', gateCard);
  expect(gateBadge, "expected an attention badge in the waiting card's badges").toBeTruthy();
  expect(gateBadge.textContent).toBe("Needs approval");
  expect(gateBadge.getAttribute("title") || "").toMatch(/Promote build to production\?/);

  // Needs a person filter counts and matches both waiting and pr_ready jobs.
  const needsPersonChip = query('[aria-label="Show jobs that are"] [data-value="needs_person"]');
  expect(needsPersonChip.querySelector(`[data-slot="segmented-count"]`)?.textContent).toBe("2");
  await act(async () => needsPersonChip.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
  const filteredTitles = queryAll("[data-job-title]").map(el => el.textContent);
  expect(filteredTitles).toStrictEqual(["Approve production deploy", "Open PR needing review"]);

  // Switch to List view and verify Waiting status pill renders cleanly.
  const listButton = required(queryAll(`[aria-label="Show jobs as"] button`).find(button => button.textContent?.includes("List")), "List button");
  await act(async () => listButton.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
  const rowByTitle = (title: string) => required(queryAll("[data-job-row]").find(row => row.querySelector("[data-job-title]")?.textContent === title), `row ${title}`);
  expect(rowByTitle("Approve production deploy").querySelector(`[data-slot="status-badge"][data-andon="attention"]`)?.textContent || "").toMatch(/Needs approval/);
});

test("Board cards show pipeline badges and Trigger source icon so parent and child jobs are distinct", { timeout: 30000 }, async context => {
  const { dom, cleanup } = setupDOM("board");
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(query("#root"));
  context.onTestFinished(async () => {
    await act(async () => root.unmount());
    cleanup();
  });

  const jobs = [
    makeJob(1, { state: "done", source: "linear", minutesAgo: 2, title: "Ship billing v2", pipeline: "feature" }),
    makeJob(2, { state: "working", source: "trigger", minutesAgo: 1, title: "Ship billing v2", pipeline: "deploy", parentId: "t_0001" }),
  ];

  const { JobsPage } = await (await import("@/jobs/jobs-page"));
  await act(async () => root.render(React.createElement(JobsPage, { jobs, runners: [], loaded: true })));

  const doneCard = query('[aria-labelledby="board-done"] [data-job-card]');
  const queuedCard = query('[aria-labelledby="board-queued"] [data-job-card]');
  expect(doneCard.querySelector("[data-pipeline]")?.textContent).toBe("feature");
  expect(doneCard.querySelector("[data-pipeline]")?.getAttribute("title")).toBe("Pipeline: feature");
  expect(queuedCard.querySelector("[data-pipeline]")?.textContent).toBe("deploy");
  expect(queuedCard.querySelector("[data-pipeline]")?.getAttribute("title")).toBe("Pipeline: deploy");
  expect(queuedCard.querySelector('.source[data-source="trigger"] svg'), "trigger source renders its icon").toBeTruthy();
  expect(queuedCard.querySelector('.source[data-source="trigger"]')?.getAttribute("title")).toBe("Trigger");

  // List view column header says Pipeline and reads the job's pipeline.
  await act(async () => required(queryAll(`[aria-label="Show jobs as"] button`).find(btn => btn.textContent === "List"), "List button").click());
  expect(document.querySelector(`th[data-column="pipeline"]`)?.textContent).toBe("Pipeline");
  expect(queryAll(`td[data-column="pipeline"]`).map(td => td.textContent)).toStrictEqual(["deploy", "feature"]);
});

test("Jobs empty state renders structured panel with role-aware New job CTA, Automations link, and API pointer", { timeout: 30000 }, async context => {
  const { cleanup } = setupDOM("board");
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(query("#root"));
  context.onTestFinished(async () => {
    await act(async () => root.unmount());
    cleanup();
  });

  const { JobsPage } = await (await import("@/jobs/jobs-page"));

  for (const role of [c.UserRole.ADMIN, c.UserRole.MEMBER]) {
    await act(async () => root.render(React.createElement(JobsPage, { jobs: [], runners: [], loaded: true, role })));
    const panel = query('[data-slot="empty-state"]');
    expect(panel, `${role} sees structured jobs-empty panel`).toBeTruthy();
    expect(panel.textContent).toMatch(/No jobs yet/);
    expect(panel.textContent).toMatch(/POST \/jidoka\/run/);
    expect(panel.querySelector('a[href="#/new"]'), `${role} sees New job CTA`).toBeTruthy();
    expect(panel.querySelector('a[href="#/automations"]'), `${role} sees Automations link`).toBeTruthy();
  }

  await act(async () => root.render(React.createElement(JobsPage, { jobs: [], runners: [], loaded: true, role: c.UserRole.VIEWER })));
  const viewerPanel = query('[data-slot="empty-state"]');
  expect(viewerPanel, "viewer sees structured jobs-empty panel").toBeTruthy();
  expect(document.querySelector('a[href="#/new"]'), "viewer must not see New job CTA").toBe(null);
  expect(viewerPanel.querySelector('a[href="#/automations"]'), "viewer still sees Automations pointer").toBeTruthy();
  expect(viewerPanel.textContent).toMatch(/POST \/jidoka\/run/);
});
