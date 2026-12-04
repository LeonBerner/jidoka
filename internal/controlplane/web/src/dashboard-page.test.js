import assert from "node:assert/strict";
import test from "node:test";
import React, { act } from "react";
import { JSDOM } from "jsdom";
import { createServer } from "vite";

function makeStats(overrides = {}) {
  const daily = [
    { day: "2026-11-27", jobs: 2, succeeded: 2, failed: 0, cancelled: 0, opened: 1, merged: 1, cost: 1.2, has_cost: true, tokens: 12_000, cost_unknown: 0, touches: 1, steps: { implement: 2, review: 1 } },
    { day: "2026-11-28", jobs: 3, succeeded: 2, failed: 1, cancelled: 0, opened: 2, merged: 1, cost: 2.0, has_cost: true, tokens: 18_000, cost_unknown: 0, touches: 0, steps: { implement: 3, review: 2 } },
    { day: "2026-11-29", jobs: 4, succeeded: 3, failed: 0, cancelled: 1, opened: 2, merged: 2, cost: 2.8, has_cost: true, tokens: 24_000, cost_unknown: 0, touches: 1, steps: { implement: 4, review: 2 } },
  ];
  return {
    days: 14,
    repositories: ["owner/app"],
    jobs: { total: 9, active: 1, waiting: 1, done: 6, failed: 1, cancelled: 0 },
    runs: { total: 9, succeeded: 7, failed: 1, cancelled: 1 },
    success_rate: 7 / 8,
    run_millis: { median: 75_000, p90: 190_000 },
    wait_millis: { median: 2_500, p90: 8_000 },
    tokens: 54_000,
    cost: 6.0,
    has_cost: true,
    cost_unknown: 0,
    cost_per_merged_pr: 1.5,
    daily,
    presets: [{ name: "coding", jobs: { total: 9, active: 1, done: 6, failed: 1, cancelled: 0 }, run_millis: 75_000 }],
    repos: [{ name: "owner/app", jobs: { total: 9, active: 1, done: 6, failed: 1, cancelled: 0 }, run_millis: 75_000 }],
    sources: [{ name: "linear", jobs: { total: 9, active: 1, done: 6, failed: 1, cancelled: 0 }, run_millis: 75_000 }],
    models: [],
    model_steps: [],
    prs: { opened: 5, merged: 4, merge_rate: 0.8 },
    merge_gate: { evaluated: 6, approved: 4, auto_merged: 3, held_policy: 1, held_tripwire: 1, low_risk: 4, medium_risk: 1, high_risk: 1 },
    cycle: {
      merged: 4,
      reviewed: 1,
      to_merge: { median: 1_800_000, p90: 5_400_000 },
      to_pr: { median: 420_000, p90: 900_000 },
      to_review: { median: 600_000, p90: 1_200_000 },
      review_to_merge: { median: 780_000, p90: 1_500_000 },
    },
    touches: { replies: 1, reruns: 0, reviews: 1, per_pr: 0.5 },
    steward: { retries: 2, rescued: 2 },
    steps: ["implement", "review"],
    ...overrides,
  };
}

async function mountDashboard(context, stats) {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/dashboard", pretendToBeVisual: true });
  const previous = new Map();
  for (const name of ["window", "document", "navigator", "Node", "Event", "MouseEvent", "KeyboardEvent", "HTMLElement", "getComputedStyle", "requestAnimationFrame", "cancelAnimationFrame", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }
  globalThis.fetch = async () => ({ ok: true, status: 200, json: async () => stats });
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;
  const server = await createServer({ server: { middlewareMode: true, hmr: false }, appType: "custom", logLevel: "silent" });
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(document.getElementById("root"));
  context.after(async () => {
    await act(async () => root.unmount());
    await server.close();
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else delete globalThis[name];
    }
  });
  const { DashboardPage } = await server.ssrLoadModule("/src/dashboard/dashboard-page.jsx");
  await act(async () => root.render(React.createElement(DashboardPage, { onSignedOut: () => {} })));
  for (let i = 0; i < 60 && !document.querySelector('[data-tab="overview"]:not([aria-busy]) [data-slot=stat-grid]'); i++) {
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }
  return dom;
}

test("Dashboard Overview leads with 4 figures, then charts, then breakdown tables, then collapsible detailed metrics", { timeout: 30000 }, async context => {
  await mountDashboard(context, makeStats());

  const panel = document.querySelector('[role="tabpanel"][data-tab="overview"]');
  assert.ok(panel, "expected Overview tabpanel");
  const sections = [...panel.children];
  assert.equal(sections.length, 6, "Overview has the figures, 2 chart rows, 2 breakdown rows, and 1 collapsible details section");

  // 1. One row of 4 figures, in one frame.
  assert.equal(sections[0].dataset.slot, "stat-grid");
  const figures = [...sections[0].querySelectorAll("[data-slot=stat]")];
  assert.deepEqual(figures.map(figure => figure.querySelector("dt").textContent), ["PRs merged", "Cycle time", "Hands-free merges", "Jobs"]);
  assert.match(figures[0].textContent, /PRs merged.*4.*2 today, 4 in the last 7 days/);
  assert.ok(figures[0].querySelector("svg[data-sparkline]"));
  assert.match(figures[1].textContent, /Cycle time.*30m 0s.*90% under 1h 30m/);
  assert.match(figures[2].textContent, /Hands-free merges.*75%.*3 of 4 merged PRs, 2 PR Steward saves/);
  assert.match(figures[3].textContent, /Jobs.*9.*1 active, 1 waiting, 88% run success/);
  assert.ok(figures[3].querySelector("svg[data-sparkline]"));

  const titles = section => [...section.querySelectorAll("[data-slot=panel] > header h2")].map(el => el.textContent);
  // 2. Primary chart row: Pull requests per day + Runs per day.
  assert.deepEqual(titles(sections[1]), ["Pull requests per day", "Runs per day"]);
  // 3. Secondary chart row: Jobs started per day + Step runs per day.
  assert.deepEqual(titles(sections[2]), ["Jobs started per day", "Step runs per day"]);
  // 4. Breakdown tables below charts: By pipeline + By repository, then By source.
  assert.deepEqual(titles(sections[3]), ["By pipeline", "By repository"]);
  assert.deepEqual(titles(sections[4]), ["By source"]);

  // 5. Granular telemetry folded into one collapsible <details> section.
  const details = sections[5];
  assert.equal(details.tagName.toLowerCase(), "details");
  assert.equal(details.dataset.slot, "disclosure");
  assert.equal(details.open, false, "detailed metrics starts collapsed");
  assert.match(details.querySelector("summary").textContent, /Detailed metrics.*Merge gate, time-to-merge stages, execution latency, and daily numbers/);
  assert.deepEqual(
    [...details.querySelectorAll(":scope > div > section")].map(sec => sec.getAttribute("aria-labelledby")),
    ["merge-gate-heading", "merge-heading", "execution-heading", "daily-heading"],
  );
  assert.equal(details.querySelectorAll("details").length, 0, "daily numbers sits directly inside detailed metrics without nested details");
  assert.equal(details.querySelectorAll('[aria-labelledby="daily-heading"] tbody tr').length, 3);
});

test("Dashboard Overview omits merge gate from detailed metrics summary and body when none evaluated", { timeout: 30000 }, async context => {
  await mountDashboard(context, makeStats({
    merge_gate: { evaluated: 0, approved: 0, auto_merged: 0, held_policy: 0, held_tripwire: 0, low_risk: 0, medium_risk: 0, high_risk: 0 },
  }));

  const details = document.querySelector('[data-tab="overview"] > details[data-slot=disclosure]');
  assert.ok(details);
  assert.doesNotMatch(details.querySelector("summary").textContent, /Merge gate/);
  assert.deepEqual(
    [...details.querySelectorAll(":scope > div > section")].map(sec => sec.getAttribute("aria-labelledby")),
    ["merge-heading", "execution-heading", "daily-heading"],
  );
});

test("every chart and table with nothing in range says one sentence of the same shape", { timeout: 30000 }, async context => {
  await mountDashboard(context, makeStats({
    daily: makeStats().daily.map(day => ({ ...day, opened: 0, merged: 0, steps: {} })),
    prs: { opened: 0, merged: 0, merge_rate: null },
    steps: [],
    presets: [],
    sources: [],
  }));
  const empties = [...document.querySelectorAll('[data-tab="overview"] [data-chart-empty]')];
  assert.deepEqual(empties.map(empty => empty.textContent), [
    "No pull requests in the last 14 days",
    "No step runs in the last 14 days",
    "No jobs in the last 14 days",
    "No jobs in the last 14 days",
  ]);
  for (const empty of empties) assert.match(empty.textContent, /^No [a-z ]+ in the last 14 days$/);
  assert.ok(document.querySelector('[data-chart="runs-chart"] [role="group"]'), "a chart with data still draws");
});

test("a daily chart is one tab stop: arrow keys read each day, Escape puts the reading away", { timeout: 30000 }, async context => {
  const dom = await mountDashboard(context, makeStats());
  const plot = document.querySelector('[data-chart="runs-chart"] [role="group"][tabindex="0"]');
  assert.ok(plot, "the plot is focusable");
  assert.equal(document.querySelectorAll('[data-chart="runs-chart"] [tabindex]').length, 1, "its days are not tab stops of their own");
  const press = key => act(async () => plot.dispatchEvent(new dom.window.KeyboardEvent("keydown", { key, bubbles: true })));
  const reading = () => plot.querySelector('[role="status"]').textContent;

  await press("ArrowRight");
  assert.equal(reading(), "Nov 29: 3 succeeded, 0 failed, 1 cancelled", "the first key lands on the latest day");
  await press("ArrowLeft");
  assert.equal(reading(), "Nov 28: 2 succeeded, 1 failed, 0 cancelled");
  assert.ok(plot.querySelector("[data-chart-reading]"), "the reading shows beside the day");
  await press("Home");
  assert.match(reading(), /^Nov 27/);
  await press("Escape");
  assert.equal(reading(), "");
  assert.equal(plot.querySelector("[data-chart-reading]"), null, "Escape closes the reading");
});

test("run outcomes and merged pull requests take andon colours; every other series is neutral ink", { timeout: 30000 }, async context => {
  await mountDashboard(context, makeStats());
  const swatches = id => [...document.querySelectorAll(`[data-chart="${id}"] ul li`)].map(item => [item.textContent, item.querySelector("span").style.background]);
  assert.deepEqual(swatches("runs-chart"), [["Succeeded", "var(--status-done)"], ["Failed", "var(--status-stopped)"], ["Cancelled", "var(--status-cancelled)"]]);
  assert.deepEqual(swatches("prs-chart"), [["Opened", "var(--color-text-tertiary)"], ["Merged", "var(--status-done)"]]);
  for (const [, color] of swatches("steps-chart")) assert.doesNotMatch(color, /--status-/);
  const jobBars = [...document.querySelectorAll('[data-chart="jobs-chart"] [data-day] span')];
  assert.ok(jobBars.length > 0);
  for (const bar of jobBars) assert.equal(bar.style.background, "var(--color-text-secondary)");
});
