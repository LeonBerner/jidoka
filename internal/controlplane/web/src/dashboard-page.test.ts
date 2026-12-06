import { expect, test, type TestContext } from "vitest";
import React, { act } from "react";
import { JSDOM } from "jsdom";

import * as c from "./test-fixtures";
import { query, queryAll } from "./test-dom";

type StatsInit = NonNullable<Parameters<typeof c.stats>[0]>;

function makeStats(overrides: StatsInit = {}): StatsInit & Required<Pick<StatsInit, "daily">> {
  const daily = [
    { day: "2026-11-27", jobs: 2, succeeded: 2, failed: 0, cancelled: 0, opened: 1, merged: 1, costUsd: 1.2, hasCost: true, tokens: 12_000, costUnknown: 0, touches: 1, steps: { implement: 2, review: 1 } },
    { day: "2026-11-28", jobs: 3, succeeded: 2, failed: 1, cancelled: 0, opened: 2, merged: 1, costUsd: 2.0, hasCost: true, tokens: 18_000, costUnknown: 0, touches: 0, steps: { implement: 3, review: 2 } },
    { day: "2026-11-29", jobs: 4, succeeded: 3, failed: 0, cancelled: 1, opened: 2, merged: 2, costUsd: 2.8, hasCost: true, tokens: 24_000, costUnknown: 0, touches: 1, steps: { implement: 4, review: 2 } },
  ];
  return {
    days: 14,
    repositories: ["owner/app"],
    jobs: { total: 9, active: 1, waiting: 1, done: 6, failed: 1, cancelled: 0 },
    runs: { total: 9, succeeded: 7, failed: 1, cancelled: 1 },
    successRate: 7 / 8,
    runTime: { median: 75_000, p90: 190_000 },
    waitTime: { median: 2_500, p90: 8_000 },
    tokens: 54_000,
    costUsd: 6.0,
    hasCost: true,
    costUnknown: 0,
    costPerMergedPr: 1.5,
    daily,
    byPipeline: [{ name: "coding", jobs: { total: 9, active: 1, done: 6, failed: 1, cancelled: 0 }, runTime: 75_000 }],
    byRepository: [{ name: "owner/app", jobs: { total: 9, active: 1, done: 6, failed: 1, cancelled: 0 }, runTime: 75_000 }],
    bySource: [{ name: "linear", jobs: { total: 9, active: 1, done: 6, failed: 1, cancelled: 0 }, runTime: 75_000 }],
    models: [],
    modelSteps: [],
    pullRequests: { opened: 5, merged: 4, mergeRate: 0.8 },
    mergeGate: { evaluated: 6, approved: 4, autoMerged: 3, heldPolicy: 1, heldTripwire: 1, lowRisk: 4, mediumRisk: 1, highRisk: 1 },
    cycle: {
      merged: 4,
      reviewed: 1,
      toMerge: { median: 1_800_000, p90: 5_400_000 },
      toPullRequest: { median: 420_000, p90: 900_000 },
      toReview: { median: 600_000, p90: 1_200_000 },
      reviewToMerge: { median: 780_000, p90: 1_500_000 },
    },
    touches: { replies: 1, reruns: 0, reviews: 1, perPullRequest: 0.5 },
    steward: { retries: 2, rescued: 2 },
    steps: ["implement", "review"],
    ...overrides,
  };
}

async function mountDashboard(context: TestContext, stats: StatsInit) {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/dashboard", pretendToBeVisual: true });
  const previous = new Map<string, PropertyDescriptor | undefined>();
  for (const name of ["window", "document", "navigator", "Node", "Event", "MouseEvent", "KeyboardEvent", "HTMLElement", "getComputedStyle", "requestAnimationFrame", "cancelAnimationFrame", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: Reflect.get(dom.window, name) });
  }
  globalThis.fetch = async () => c.reply(c.GetStatsResponseSchema, c.stats(stats));
  Reflect.set(globalThis, "IS_REACT_ACT_ENVIRONMENT", true);
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(query("#root"));
  context.onTestFinished(async () => {
    await act(async () => root.unmount());
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else Reflect.deleteProperty(globalThis, name);
    }
  });
  const { DashboardPage } = await (await import("@/dashboard/dashboard-page"));
  await act(async () => root.render(React.createElement(DashboardPage, { onSignedOut: () => {} })));
  for (let i = 0; i < 60 && !document.querySelector('[data-tab="overview"]:not([aria-busy]) [data-slot=stat-grid]'); i++) {
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }
  return dom;
}

test("Dashboard Overview leads with 4 figures, then charts, then breakdown tables, then collapsible detailed metrics", { timeout: 30000 }, async context => {
  await mountDashboard(context, makeStats());

  const panel = query('[role="tabpanel"][data-tab="overview"]');
  expect(panel, "expected Overview tabpanel").toBeTruthy();
  const sections = queryAll(":scope > *", panel);
  expect(sections.length, "Overview has the figures, 2 chart rows, 2 breakdown rows, and 1 collapsible details section").toBe(6);

  // 1. One row of 4 figures, in one frame.
  expect(sections[0].dataset.slot).toBe("stat-grid");
  const figures = queryAll("[data-slot=stat]", sections[0]);
  expect(figures.map(figure => query("dt", figure).textContent)).toStrictEqual(["PRs merged", "Cycle time", "Hands-free merges", "Jobs"]);
  expect(figures[0].textContent).toMatch(/PRs merged.*4.*2 today, 4 in the last 7 days/);
  expect(figures[0].querySelector("svg[data-sparkline]")).toBeTruthy();
  expect(figures[1].textContent).toMatch(/Cycle time.*30m 0s.*90% under 1h 30m/);
  expect(figures[2].textContent).toMatch(/Hands-free merges.*75%.*3 of 4 merged PRs, 2 PR Steward saves/);
  expect(figures[3].textContent).toMatch(/Jobs.*9.*1 active, 1 waiting, 88% run success/);
  expect(figures[3].querySelector("svg[data-sparkline]")).toBeTruthy();

  const titles = (section: HTMLElement) => queryAll("[data-slot=panel] > header h2", section).map(el => el.textContent);
  // 2. Primary chart row: Pull requests per day + Runs per day.
  expect(titles(sections[1])).toStrictEqual(["Pull requests per day", "Runs per day"]);
  // 3. Secondary chart row: Jobs started per day + Step runs per day.
  expect(titles(sections[2])).toStrictEqual(["Jobs started per day", "Step runs per day"]);
  // 4. Breakdown tables below charts: By pipeline + By repository, then By source.
  expect(titles(sections[3])).toStrictEqual(["By pipeline", "By repository"]);
  expect(titles(sections[4])).toStrictEqual(["By source"]);

  // 5. Granular telemetry folded into one collapsible <details> section.
  const details = query<HTMLDetailsElement>(":scope > :nth-child(6)", panel);
  expect(details.tagName.toLowerCase()).toBe("details");
  expect(details.dataset.slot).toBe("disclosure");
  expect(details.open, "detailed metrics starts collapsed").toBe(false);
  expect(query("summary", details).textContent).toMatch(/Detailed metrics.*Merge gate, time-to-merge stages, execution latency, and daily numbers/);
  expect(queryAll(":scope > div > section", details).map(sec => sec.getAttribute("aria-labelledby"))).toStrictEqual(["merge-gate-heading", "merge-heading", "execution-heading", "daily-heading"]);
  expect(details.querySelectorAll("details").length, "daily numbers sits directly inside detailed metrics without nested details").toBe(0);
  expect(details.querySelectorAll('[aria-labelledby="daily-heading"] tbody tr').length).toBe(3);
});

test("Dashboard Overview omits merge gate from detailed metrics summary and body when none evaluated", { timeout: 30000 }, async context => {
  await mountDashboard(context, makeStats({
    mergeGate: { evaluated: 0, approved: 0, autoMerged: 0, heldPolicy: 0, heldTripwire: 0, lowRisk: 0, mediumRisk: 0, highRisk: 0 },
  }));

  const details = query<HTMLDetailsElement>('[data-tab="overview"] > details[data-slot=disclosure]');
  expect(details).toBeTruthy();
  expect(query("summary", details).textContent).not.toMatch(/Merge gate/);
  expect(queryAll(":scope > div > section", details).map(sec => sec.getAttribute("aria-labelledby"))).toStrictEqual(["merge-heading", "execution-heading", "daily-heading"]);
});

test("every chart and table with nothing in range says one sentence of the same shape", { timeout: 30000 }, async context => {
  await mountDashboard(context, makeStats({
    daily: makeStats().daily.map(day => ({ ...day, opened: 0, merged: 0, steps: {} })),
    pullRequests: { opened: 0, merged: 0, mergeRate: undefined },
    steps: [],
    byPipeline: [],
    bySource: [],
  }));
  const empties = queryAll('[data-tab="overview"] [data-chart-empty]');
  expect(empties.map(empty => empty.textContent)).toStrictEqual([
    "No pull requests in the last 14 days",
    "No step runs in the last 14 days",
    "No jobs in the last 14 days",
    "No jobs in the last 14 days",
  ]);
  for (const empty of empties) expect(empty.textContent).toMatch(/^No [a-z ]+ in the last 14 days$/);
  expect(document.querySelector('[data-chart="runs-chart"] [role="group"]'), "a chart with data still draws").toBeTruthy();
});

test("a daily chart is one tab stop: arrow keys read each day, Escape puts the reading away", { timeout: 30000 }, async context => {
  const dom = await mountDashboard(context, makeStats());
  const plot = query('[data-chart="runs-chart"] [role="group"][tabindex="0"]');
  expect(plot, "the plot is focusable").toBeTruthy();
  expect(document.querySelectorAll('[data-chart="runs-chart"] [tabindex]').length, "its days are not tab stops of their own").toBe(1);
  const press = (key: string) => act(async () => plot.dispatchEvent(new dom.window.KeyboardEvent("keydown", { key, bubbles: true })));
  const reading = () => query('[role="status"]', plot).textContent;

  await press("ArrowRight");
  expect(reading(), "the first key lands on the latest day").toBe("Nov 29: 3 succeeded, 0 failed, 1 cancelled");
  await press("ArrowLeft");
  expect(reading()).toBe("Nov 28: 2 succeeded, 1 failed, 0 cancelled");
  expect(plot.querySelector("[data-chart-reading]"), "the reading shows beside the day").toBeTruthy();
  await press("Home");
  expect(reading()).toMatch(/^Nov 27/);
  await press("Escape");
  expect(reading()).toBe("");
  expect(plot.querySelector("[data-chart-reading]"), "Escape closes the reading").toBe(null);
});

test("run outcomes and merged pull requests take andon colours; every other series is neutral ink", { timeout: 30000 }, async context => {
  await mountDashboard(context, makeStats());
  const swatches = (id: string) => queryAll(`[data-chart="${id}"] ul li`).map(item => [item.textContent, query("span", item).style.background]);
  expect(swatches("runs-chart")).toStrictEqual([["Succeeded", "var(--status-done)"], ["Failed", "var(--status-stopped)"], ["Cancelled", "var(--status-cancelled)"]]);
  expect(swatches("prs-chart")).toStrictEqual([["Opened", "var(--color-text-tertiary)"], ["Merged", "var(--status-done)"]]);
  for (const [, color] of swatches("steps-chart")) expect(color).not.toMatch(/--status-/);
  const jobBars = queryAll('[data-chart="jobs-chart"] [data-day] span');
  expect(jobBars.length > 0).toBeTruthy();
  for (const bar of jobBars) expect(bar.style.background).toBe("var(--color-text-tertiary)");
});
