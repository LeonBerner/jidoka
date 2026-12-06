import { expect, test } from "vitest";
import React, { act } from "react";
import { JSDOM } from "jsdom";
import { connectRequest, isInsightsCall } from "./test-fixtures";

import * as c from "./test-fixtures";
import { query, queryAll } from "./test-dom";
import {
  autoMergeRate, availableRepos, dailyTouchTrend, dashboardEmptyState, dayLabel, detailParts, doneRate, emptyNote, formatCostPerPR,
  formatMedianCost, formatMillis, formatPercent, formatRatio, formatSpend, formatTokens, formatUSD,
  handsFreeDetail, handsFreeMerges, hasDashboardActivity, jobsDetail, linePoints, mergeGateRiskParts, mergedWindow, modelLabel, monthLabel, niceMax,
  runsActiveDetail, runsOn, sortBySpend, sparkPoints, spendShare, statsView, stepDays, stepSeries,
  touchParts, unreportedNote,
} from "@/dashboard";

type StatsInit = NonNullable<Parameters<typeof c.stats>[0]>;

// found is what a search turned up, or a failure that names the miss.
function found<T>(item: T | undefined): T {
  if (item === undefined) throw new Error("nothing matches");
  return item;
}

test("chart tops are round numbers above the data", () => {
  expect(niceMax(0)).toBe(1);
  expect(niceMax(1)).toBe(1);
  expect(niceMax(3)).toBe(5);
  expect(niceMax(7)).toBe(10);
  expect(niceMax(12)).toBe(20);
  expect(niceMax(240)).toBe(500);
  expect(niceMax(0.35)).toBe(0.5);
  expect(niceMax(1.4)).toBe(2);
});

test("numbers read plainly, and missing ones say so", () => {
  expect(formatPercent(0.876)).toBe("88%");
  expect(formatPercent(null)).toBe("None yet");
  expect(formatMillis(125_000)).toBe("2m 5s");
  expect(formatMillis(null)).toBe("None yet");
  expect(formatTokens(950)).toBe("950");
  expect(formatTokens(12_345)).toBe("12k");
  expect(formatTokens(4_100_000)).toBe("4.1M");
});

test("spend formatting never presents unknown-cost harnesses as $0.00", () => {
  expect(formatUSD(0.004)).toBe("$0.004");
  expect(formatUSD(0.42)).toBe("$0.42");
  expect(formatUSD(1234.5)).toBe("$1,234.50");
  expect(formatUSD(null)).toBe("None yet");

  expect(formatSpend({ costUsd: 12.5, hasCost: true, costUnknown: 0 })).toBe("$12.50");
  expect(formatSpend({ costUsd: 12.5, hasCost: true, costUnknown: 2 })).toBe("$12.50+");
  expect(formatSpend({ costUsd: 0, hasCost: false, costUnknown: 3, tokens: 45_000 })).toBe("Not reported");
  expect(formatSpend({ costUsd: 0, hasCost: false, costUnknown: 0, tokens: 12_000 })).toBe("Not reported");
  expect(formatSpend({ costUsd: 0, hasCost: false, costUnknown: 0, tokens: 0 })).toBe("None yet");

  expect(formatMedianCost({ medianCostUsd: 0.25, hasCost: true, costUnknown: 0 })).toBe("$0.25");
  expect(formatMedianCost({ medianCostUsd: 0.25, hasCost: true, costUnknown: 1 })).toBe("$0.25+");
  expect(formatMedianCost({ hasCost: false, costUnknown: 2 })).toBe("Not reported");
  expect(formatMedianCost({ hasCost: false, costUnknown: 0 })).toBe("None yet");

  expect(formatCostPerPR(1.5, { mergedPRs: 2, costUnknown: 0 })).toBe("$1.50");
  expect(formatCostPerPR(1.5, { mergedPRs: 2, costUnknown: 1 })).toBe("$1.50+");
  expect(formatCostPerPR(null, { mergedPRs: 2, costUnknown: 2 })).toBe("Not reported");
  expect(formatCostPerPR(null, { mergedPRs: 3, costUnknown: 3, tokens: 15_300_000 })).toBe("5.1M / PR");
  expect(formatCostPerPR(null, { mergedPRs: 3, costUnknown: 3, tokens: 1_000 })).toBe("333 / PR");
  expect(formatCostPerPR(null, { mergedPRs: 0, costUnknown: 2, tokens: 50_000 })).toBe("None yet");

  expect(unreportedNote(0)).toBe("");
  expect(unreportedNote(1)).toBe("1 run unreported");
  expect(unreportedNote(3, "step")).toBe("3 steps unreported");
});

test("overview factory output helpers compute today/7d merges, hands-free detail, and empty states", () => {
  expect(mergedWindow([])).toStrictEqual({ today: 0, last7d: 0 });
  expect(mergedWindow([{ merged: 2 }, { merged: 1 }])).toStrictEqual({ today: 1, last7d: 3 });
  expect(mergedWindow([
      { merged: 5 }, // 8 days ago (excluded from last 7d)
      { merged: 1 }, { merged: 0 }, { merged: 2 }, { merged: 1 }, { merged: 0 }, { merged: 3 }, { merged: 2 },
    ])).toStrictEqual({ today: 2, last7d: 9 });

  expect(handsFreeMerges({ merged: 4, reviewed: 1 })).toStrictEqual({ merged: 4, auto: 3, rate: 0.75 });
  expect(handsFreeMerges({ merged: 3, reviewed: 0 })).toStrictEqual({ merged: 3, auto: 3, rate: 1 });
  const noMerges = handsFreeMerges({ merged: 0, reviewed: 0 });
  expect(noMerges.merged).toBe(0);
  expect(noMerges.auto).toBe(0);
  expect(Number.isNaN(noMerges.rate)).toBeTruthy();

  expect(handsFreeDetail({ merged: 3, reviewed: 2 }, { rescued: 2 })).toBe("1 of 3 merged PRs, 2 PR Steward saves");
  expect(handsFreeDetail({ merged: 1, reviewed: 0 }, { rescued: 1 })).toBe("1 of 1 merged PR, 1 PR Steward save");
  expect(handsFreeDetail({ merged: 2, reviewed: 1 }, { rescued: 0 })).toBe("1 of 2 merged PRs, 0 PR Steward saves");
  expect(handsFreeDetail({ merged: 0, reviewed: 0 }, { rescued: 1 })).toBe("No merged PRs, 1 PR Steward save");
  expect(handsFreeDetail({ merged: 0, reviewed: 0 }, { rescued: 0 })).toBe("No merged PRs");

  expect(hasDashboardActivity(statsView(c.stats({ jobs: { total: 0 }, runs: { total: 0 }, pullRequests: { opened: 0, merged: 0 } })))).toBe(false);
  expect(hasDashboardActivity(statsView(c.stats({ jobs: { total: 1 }, runs: { total: 0 }, pullRequests: { opened: 0, merged: 0 } })))).toBe(true);
  expect(dashboardEmptyState(statsView(c.stats({ jobs: { total: 0 }, runs: { total: 0 }, pullRequests: { opened: 0, merged: 0 }, repositories: [] })))).toBe("workspace");
  expect(dashboardEmptyState(statsView(c.stats({ jobs: { total: 0 }, runs: { total: 0 }, pullRequests: { opened: 0, merged: 0 }, repositories: ["owner/app"] })))).toBe("filtered");
  expect(dashboardEmptyState(statsView(c.stats({ jobs: { total: 0 }, runs: { total: 0 }, pullRequests: { opened: 0, merged: 0 }, repositories: [] })), { repo: "owner/app" })).toBe("filtered");
  expect(dashboardEmptyState(statsView(c.stats({ jobs: { total: 2 }, runs: { total: 2 }, pullRequests: { opened: 1, merged: 1 }, repositories: ["owner/app"] })))).toBe(null);
});

test("model, month, repo and spend helpers handle defaults cleanly", () => {
  expect(monthLabel("2026-11")).toBe("Nov 2026");
  expect(monthLabel("")).toBe("This month");
  expect(modelLabel({ harness: "claude", model: "claude-opus-5-5" })).toBe("claude-opus-5-5");
  expect(modelLabel({ harness: "agy", model: "" })).toBe("Antigravity default");
  expect(spendShare(2, 8)).toBe(0.25);
  expect(Number.isNaN(spendShare(0, 0))).toBeTruthy();
  expect(sortBySpend([{ name: "a", costUsd: 1, tokens: 50 }, { name: "b", costUsd: 4, tokens: 10 }, { name: "c", costUsd: 0, tokens: 90 }]).map(x => x.name)).toStrictEqual(["b", "a", "c"]);
  expect(dailyTouchTrend([{ merged: 2, touches: 3 }, { merged: 0, touches: 0 }, { merged: 1, touches: 2 }])).toStrictEqual([1.5, 0, 2]);
  expect(availableRepos({ repositories: ["owner/b", "owner/a"] }, "")).toStrictEqual(["owner/a", "owner/b"]);
  expect(availableRepos({ repositories: ["owner/only"] }, "owner/selected")).toStrictEqual(["owner/only", "owner/selected"]);
});

test("a day's runs add up its outcomes", () => {
  expect(runsOn({ succeeded: 3, failed: 1, cancelled: 2 })).toBe(6);
  expect(dayLabel("2026-11-18")).toBe("Nov 18");
});

const jobCounts = (jobs: NonNullable<StatsInit["jobs"]>) => statsView(c.stats({ jobs })).jobs;

test("done rate leaves out jobs still running or waiting at a gate", () => {
  expect(doneRate({ jobs: jobCounts({ total: 6, active: 2, waiting: 1, done: 2, failed: 1 }) })).toBe(2 / 3);
  expect(Number.isNaN(doneRate({ jobs: jobCounts({ total: 2, active: 1, waiting: 1 }) }))).toBeTruthy();
});

test("jobsDetail and runsActiveDetail surface waiting counts only when waiting jobs exist", () => {
  expect(jobsDetail(jobCounts({ done: 5, active: 1, waiting: 0, failed: 2 }), 0.875)).toBe("1 active, 88% run success");
  expect(jobsDetail(jobCounts({ done: 5, active: 1, failed: 2 }), 1)).toBe("1 active, 100% run success");
  expect(jobsDetail(jobCounts({ done: 5, active: 1, waiting: 3, failed: 2 }), 0.8)).toBe("1 active, 3 waiting, 80% run success");
  expect(jobsDetail(jobCounts({ done: 0, active: 2, waiting: 0, failed: 0 }), null)).toBe("2 active, No finished runs");
  expect(runsActiveDetail({ active: 2, waiting: 0 })).toBe("2 jobs active");
  expect(runsActiveDetail({ active: 2 })).toBe("2 jobs active");
  expect(runsActiveDetail({ active: 2, waiting: 3 })).toBe("2 jobs active, 3 waiting");
});

test("a sparkline spans its box, with the largest day at the top", () => {
  expect(sparkPoints([0, 5, 10], 100, 32)).toStrictEqual([[0, 32], [50, 16], [100, 0]]);
  expect(sparkPoints([0, 0], 100, 32), "an empty range lies flat on the floor").toStrictEqual([[0, 32], [100, 32]]);
  expect(sparkPoints([4], 100, 32), "one day has no shape to draw").toStrictEqual([]);
});

test("touches per pull request read as a short number", () => {
  expect(formatRatio(0)).toBe("0");
  expect(formatRatio(1.25)).toBe("1.3");
  expect(formatRatio(3)).toBe("3");
  expect(formatRatio(12.4)).toBe("12");
  expect(formatRatio(null)).toBe("None yet");
  expect(touchParts({ replies: 1, reruns: 2, reviews: 0 })).toBe("1 reply, 2 reruns, 0 reviews");
});

test("each known step keeps its color, whichever ran most", () => {
  const busy = stepSeries(["review", "implement"]);
  const quiet = stepSeries(["implement", "review", "publish"]);
  expect(busy.map(({ label }) => label)).toStrictEqual(["Implement", "Review"]);
  expect(busy[0].color).toBe(quiet[0].color);
  expect(busy[1].color).toBe(quiet[1].color);
  expect(quiet[2].color).toBe("var(--color-border-strong)");
});

test("steps are not states, so their shades are neutral ink, never an andon hue", () => {
  const series = stepSeries(["implement", "plan", "test", "lint", "docs"]);
  for (const { color } of series) expect(color).toMatch(/^var\(--color-(text|border)-/);
});

test("every chart and table says the same sentence when its range is empty", () => {
  expect(emptyNote("runs", { days: 14 })).toBe("No runs in the last 14 days");
  expect(emptyNote("model spend", { days: 7, repo: "acme/api" })).toBe("No model spend for acme/api in the last 7 days");
  expect(detailParts("3 runs", "", false, "12k tokens")).toBe("3 runs, 12k tokens");
});

test("other steps take the free colors and the rest fold into Other", () => {
  const series = stepSeries(["implement", "plan", "test", "lint", "docs"]);
  expect(series.map(({ label }) => label)).toStrictEqual(["Implement", "Plan", "Test", "Lint", "Other"]);
  expect(new Set(series.map(({ color }) => color)).size).toBe(5);
  expect(series.at(-1)?.names).toStrictEqual(["docs"]);
  const days = stepDays([{ day: "2026-11-18", steps: { implement: 2, docs: 1 } }, { day: "2026-11-19", steps: {} }], series);
  expect(days[0]).toStrictEqual({ day: "2026-11-18", "step:implement": 2, "step:plan": 0, "step:test": 0, "step:lint": 0, "step:other": 1 });
  expect(days[1]["step:implement"]).toBe(0);
  expect(stepSeries([])).toStrictEqual([]);
});

test("a line chart's points sit mid-column, with the top at the chart's top", () => {
  expect(linePoints([0, 5, 10], 10)).toStrictEqual([[16.67, 100], [50, 50], [83.33, 0]]);
  expect(linePoints([0, 0], 0), "an empty range lies on the floor").toStrictEqual([[25, 100], [75, 100]]);
});

test("merge gate helpers compute auto-merge rate and risk summary", () => {
  expect(autoMergeRate({ evaluated: 8, autoMerged: 4 })).toBe(0.5);
  expect(autoMergeRate({ evaluated: 4, autoMerged: 0 })).toBe(0);
  expect(Number.isNaN(autoMergeRate({ evaluated: 0, autoMerged: 0 }))).toBeTruthy();
  expect(Number.isNaN(autoMergeRate(null))).toBeTruthy();

  expect(mergeGateRiskParts({ evaluated: 8, lowRisk: 5, mediumRisk: 2, highRisk: 1 })).toBe("5 low, 2 medium, 1 high risk");
  expect(mergeGateRiskParts({ evaluated: 0, lowRisk: 0, mediumRisk: 0, highRisk: 0 })).toBe("");
  expect(mergeGateRiskParts(null)).toBe("");
});

test("Dashboard tabs show Overview, Models (with By step & costUnknown), Spending, and filter by repo", { timeout: 30000 }, async context => {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/dashboard", pretendToBeVisual: true });
  const previous = new Map<string, PropertyDescriptor | undefined>();
  for (const name of ["window", "document", "navigator", "Node", "Event", "MouseEvent", "KeyboardEvent", "HTMLElement", "getComputedStyle", "requestAnimationFrame", "cancelAnimationFrame", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }
  const asked: { days: number; repository: string }[] = [];
  const makeStats = (days: number, repo: string): StatsInit => {
    const onlyUnmetered = repo === "owner/unmetered";
    const daily = Array.from({ length: days }, (_, index) => ({
      day: `2026-11-${String(index + 1).padStart(2, "0")}`,
      jobs: 1,
      succeeded: 1,
      failed: 0,
      cancelled: 0,
      opened: 1,
      merged: index === days - 1 ? 1 : (index === days - 3 ? 2 : 0),
      costUsd: onlyUnmetered ? 0 : (index === days - 1 ? 3.5 : 0.5),
      hasCost: !onlyUnmetered,
      tokens: 20_000,
      costUnknown: index === days - 1 ? 1 : 0,
      touches: index === days - 1 ? 2 : 0,
      steps: { implement: 1, review: 1 },
    }));
    const claudeModel = {
      harness: "claude", model: "claude-opus-5-5", runs: 5, steps: 6, passed: 5, failed: 1, cancelled: 0,
      passRate: 5 / 6, openedPullRequests: 4, mergedPullRequests: 3, mergeRate: 0.75,
      stepTime: { median: 90_000, p90: 180_000 }, tokens: 120_000, costUsd: 6.0, hasCost: true,
      medianCostUsd: 0.95, costUnknown: 0, touchesPerPullRequest: 1.5, reworkRate: 0.25,
    };
    const agyModel = {
      harness: "agy", model: "gemini-4-neon-high", runs: 3, steps: 4, passed: 4, failed: 0, cancelled: 0,
      passRate: 1, openedPullRequests: 3, mergedPullRequests: 3, mergeRate: 1,
      stepTime: { median: 45_000, p90: 60_000 }, tokens: 240_000, costUsd: 0, hasCost: false,
      medianCostUsd: undefined, costUnknown: 4, touchesPerPullRequest: 0.5, reworkRate: 0,
    };
    const models = onlyUnmetered ? [agyModel] : [claudeModel, agyModel];
    const modelSteps = onlyUnmetered
      ? [{ ...agyModel, step: "implement" }]
      : [
          { ...claudeModel, step: "implement", steps: 4, runs: 4 },
          { ...agyModel, step: "implement", steps: 2, runs: 2 },
          { ...agyModel, step: "review", steps: 2, runs: 2 },
        ];
    return {
      days,
      ...(repo ? { repository: repo } : {}),
      repositories: ["owner/app", "owner/unmetered"],
      jobs: { total: 6, active: 0, done: 5, failed: 1, cancelled: 0 },
      runs: { total: 8, succeeded: 7, failed: 1, cancelled: 0 },
      successRate: 7 / 8,
      runTime: { median: 80_000, p90: 200_000 },
      waitTime: { median: 3_000, p90: 10_000 },
      tokens: onlyUnmetered ? 240_000 : 360_000,
      costUsd: onlyUnmetered ? 0 : 6.0,
      hasCost: !onlyUnmetered,
      costUnknown: onlyUnmetered ? 3 : 2,
      costPerMergedPr: onlyUnmetered ? undefined : 2.0,
      monthSpend: {
        month: "2026-11",
        costUsd: onlyUnmetered ? 0 : 18.5,
        hasCost: !onlyUnmetered,
        tokens: onlyUnmetered ? 240_000 : 850_000,
        runs: onlyUnmetered ? 3 : 14,
        costUnknown: onlyUnmetered ? 3 : 2,
        mergedPullRequests: 3,
        costPerMergedPullRequest: onlyUnmetered ? undefined : 6.17,
      },
      daily,
      byPipeline: [{ name: "coding", jobs: { total: 6, active: 0, done: 5, failed: 1, cancelled: 0 }, runTime: 80_000, runs: 8, tokens: onlyUnmetered ? 240_000 : 360_000, costUsd: onlyUnmetered ? 0 : 6.0, hasCost: !onlyUnmetered, costUnknown: onlyUnmetered ? 3 : 2, mergedPullRequests: 3 }],
      byRepository: onlyUnmetered
        ? [{ name: "owner/unmetered", jobs: { total: 3, active: 0, done: 3, failed: 0, cancelled: 0 }, runTime: 45_000, runs: 3, tokens: 240_000, costUsd: 0, hasCost: false, costUnknown: 3, mergedPullRequests: 3 }]
        : [
            { name: "owner/app", jobs: { total: 3, active: 0, done: 2, failed: 1, cancelled: 0 }, runTime: 90_000, runs: 5, tokens: 120_000, costUsd: 6.0, hasCost: true, costUnknown: 0, mergedPullRequests: 2 },
            { name: "owner/unmetered", jobs: { total: 3, active: 0, done: 3, failed: 0, cancelled: 0 }, runTime: 45_000, runs: 3, tokens: 240_000, costUsd: 0, hasCost: false, costUnknown: 3, mergedPullRequests: 1 },
          ],
      bySource: [{ name: "linear", jobs: { total: 6, active: 0, done: 5, failed: 1, cancelled: 0 }, runTime: 80_000 }],
      models,
      modelSteps,
      pullRequests: { opened: 4, merged: 3, mergeRate: 0.75 },
      mergeGate: onlyUnmetered
        ? { evaluated: 0, approved: 0, autoMerged: 0, heldPolicy: 0, heldTripwire: 0, lowRisk: 0, mediumRisk: 0, highRisk: 0 }
        : { evaluated: 8, approved: 5, autoMerged: 4, heldPolicy: 2, heldTripwire: 1, lowRisk: 5, mediumRisk: 2, highRisk: 1 },
      cycle: { merged: 3, reviewed: 2, toMerge: { median: 3_600_000, p90: 7_200_000 }, toPullRequest: { median: 600_000, p90: 1_200_000 }, toReview: { median: 1_800_000, p90: 2_400_000 }, reviewToMerge: { median: 1_200_000, p90: 1_800_000 } },
      touches: { replies: 2, reruns: 1, reviews: 3, perPullRequest: 2 },
      steward: { retries: 3, rescued: 2 },
      steps: ["implement", "review"],
    };
  };

  globalThis.fetch = async (url, options = {}) => {
    expect(isInsightsCall(url, "GetStats"), `unexpected ${url}`).toBeTruthy();
    const { days = 14, repository = "" } = connectRequest<{ days?: number; repository?: string }>(url, options);
    asked.push({ days, repository });
    return c.reply(c.GetStatsResponseSchema, c.stats(makeStats(days, repository)));
  };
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

  // 1. Overview tab: 4 KPI tiles, charts immediately below, breakdown tables, and collapsible detailed telemetry.
  await eventually(() => expect(document.querySelector('[role="tabpanel"][data-tab="overview"]:not([aria-busy]) [data-slot=stat-grid]')).toBeTruthy());
  expect(queryAll('[role="tab"]').map(el => el.textContent)).toStrictEqual(["Overview", "Models", "Spending"]);
  const heroTiles = queryAll('[data-tab="overview"] > [data-slot=stat-grid] [data-slot=stat]');
  expect(heroTiles.length).toBe(4);
  expect(heroTiles[0].textContent).toMatch(/PRs merged.*3.*1 today, 3 in the last 7 days/);
  expect(heroTiles[0].querySelector("svg[data-sparkline]"), "PRs merged renders a daily sparkline").toBeTruthy();
  expect(heroTiles[1].textContent).toMatch(/Cycle time.*1h 0m.*90% under 2h 0m/);
  expect(heroTiles[2].textContent).toMatch(/Hands-free merges.*33%.*1 of 3 merged PRs, 2 PR Steward saves/);
  expect(heroTiles[3].textContent).toMatch(/Jobs.*6.*0 active, 88% run success/);
  expect(heroTiles[3].querySelector("svg[data-sparkline]"), "Jobs renders a daily sparkline").toBeTruthy();
  expect(query('[data-tab="overview"]').textContent).not.toMatch(/Spend this month/);

  const detailsPanel = query<HTMLDetailsElement>('[data-tab="overview"] > details[data-slot=disclosure]');
  expect(detailsPanel, "expected collapsible Detailed metrics section").toBeTruthy();
  expect(detailsPanel.open, "Detailed metrics starts collapsed").toBe(false);

  const mergeTiles = queryAll('[aria-labelledby="merge-heading"] [data-slot=stat]', detailsPanel);
  expect(mergeTiles.length).toBe(4);
  expect(mergeTiles[3].querySelector("svg[data-sparkline]"), "Human touches per PR renders a daily sparkline").toBeTruthy();

  // Sparklines are one neutral line under a figure's words, never behind them, and hidden from assistive tech.
  const sparklineTiles = queryAll('[data-tab="overview"] [data-slot=stat]').filter(tile => tile.querySelector("svg[data-sparkline]"));
  expect(sparklineTiles.length, "PRs merged, Jobs, Human touches per PR, and Runs each render a sparkline").toBe(4);
  for (const tile of sparklineTiles) {
    const sparkline = query<SVGSVGElement>("svg[data-sparkline]", tile);
    expect(sparkline.closest("[aria-hidden]")?.getAttribute("aria-hidden")).toBe("true");
    expect(sparkline.getAttribute("preserveAspectRatio")).toBe("none");
    expect(sparkline.querySelector("polyline")?.getAttribute("vector-effect")).toBe("non-scaling-stroke");
    expect(sparkline.querySelector("polygon"), "no gradient wash under the line").toBe(null);
    expect(query("polyline", sparkline).getAttribute("class"), "the line is neutral ink").toMatch(/stroke-text-tertiary/);
    const label = query("dt", tile);
    expect(label.compareDocumentPosition(sparkline) & dom.window.Node.DOCUMENT_POSITION_FOLLOWING, "the sparkline comes after the words").toBeTruthy();
  }

  const mergeGateSection = query('[aria-labelledby="merge-gate-heading"]');
  expect(mergeGateSection, "Merge gate section renders when verdicts exist").toBeTruthy();
  expect(mergeGateSection.textContent).toMatch(/Merge gate, for pull requests evaluated in the last 14 days/);
  expect(mergeGateSection.textContent).toMatch(/5 low, 2 medium, 1 high risk/);
  const gateTiles = queryAll("[data-slot=stat]", mergeGateSection);
  expect(gateTiles.length).toBe(4);
  expect(gateTiles[0].textContent).toMatch(/Auto-merge rate.*50%.*4 of 8 evaluated PRs/);
  expect(gateTiles[1].textContent).toMatch(/Approved \(low risk\).*5.*63% of evaluated, 4 auto-merged/);
  expect(gateTiles[2].textContent).toMatch(/Held by policy.*2.*25% of evaluated/);
  expect(gateTiles[3].textContent).toMatch(/Held by tripwire.*1.*13% of evaluated/);

  const execText = query('[aria-labelledby="execution-heading"]').textContent;
  expect(execText).toMatch(/Run success.*88%.*7 of 8 runs/);
  expect(execText).toMatch(/Median run.*1m 20s/);
  expect(execText).toMatch(/Median wait.*3s/);

  // 2. Models tab: compares claude-opus-5-5 vs gemini-4-neon-high, costUnknown never shows $0.00.
  await selectTab("Models");
  await eventually(() => expect(document.querySelector('[role="tabpanel"][data-tab="models"]')).toBeTruthy());
  const modelRows = queryAll('[data-tab="models"] tbody tr');
  expect(modelRows.length).toBe(2);
  expect(modelRows[0].textContent).toMatch(/claude-opus-5-5.*Claude Code.*5 \/ 6.*83%.*75%.*1m 30s.*\$0\.95.*\$6\.00.*120k.*1\.5.*25% rework/);
  expect(modelRows[1].textContent).toMatch(/gemini-4-neon-high.*Antigravity.*3 \/ 4.*100%.*100%.*45s.*Not reported.*Not reported.*4 steps unreported.*240k.*0\.5/);
  expect(modelRows[1].textContent, "unmetered harness must never display $0.00").not.toMatch(/\$0\.00/);

  // Toggle "By step" and filter to "review".
  await act(async () => found(queryAll<HTMLButtonElement>('[aria-label="Group models by"] button').find(b => b.textContent === "By step")).click());
  await eventually(() => expect(document.querySelectorAll('[data-tab="models"] tbody tr').length).toBe(3));
  expect(document.querySelector('[data-tab="models"] thead th[data-model-name]')?.textContent === "Harness & model").toBeTruthy();
  await act(async () => found(queryAll<HTMLButtonElement>('[aria-label="Filter by step"] button').find(b => b.textContent === "review")).click());
  await eventually(() => expect(document.querySelectorAll('[data-tab="models"] tbody tr').length).toBe(1));
  expect(query('[data-tab="models"] tbody tr').textContent).toMatch(/review.*gemini-4-neon-high/);

  // 3. Spending tab: MTD, rolling-range, Cost per merged PR, Daily spend chart, Model/Repo/Pipeline tables.
  await selectTab("Spending");
  await eventually(() => expect(document.querySelector('[role="tabpanel"][data-tab="spending"]')).toBeTruthy());
  const spendText = query('[data-tab="spending"]').textContent;
  expect(spendText).toMatch(/Total spend this month.*\$18\.50\+.*Nov 2026/);
  expect(spendText).toMatch(/Spend \(14 days\).*\$6\.00\+/);
  expect(spendText).toMatch(/Cost per merged PR.*\$2\.00\+/);
  expect(document.querySelector('[aria-labelledby="spend-chart"]')).toBeTruthy();
  expect(document.querySelector('[aria-labelledby="spend-models-table"]')).toBeTruthy();
  expect(document.querySelector('[aria-labelledby="spend-repos-table"]')?.querySelector("[data-spend-table]")).toBeTruthy();
  expect(document.querySelector('[aria-labelledby="spend-pipelines-table"]')?.querySelector("[data-spend-table]")).toBeTruthy();
  expect(document.querySelector("#spend-pipelines-table")?.textContent).toBe("Spend by pipeline");

  // Hovering the last column of Daily spend shows reported spend + unreported runs.
  const spendCols = document.querySelectorAll('[aria-labelledby="spend-chart"] [data-day]');
  await act(async () => spendCols[spendCols.length - 1].dispatchEvent(new window.MouseEvent("mouseover", { bubbles: true })));
  await eventually(() => expect(document.querySelector('[aria-labelledby="spend-chart"] [data-chart-reading]')?.textContent || "").toMatch(/\$3\.50\+.*Tokens\s*20k.*Unreported\s*1 run/));

  // 4. Repository filter sends ?repo= and purely unmetered repo shows token/PR fallback and never displays $0.00.
  const repoSelect = query<HTMLSelectElement>('select[aria-label="Repository"]');
  expect([...repoSelect.options].map(o => o.value)).toStrictEqual(["", "owner/app", "owner/unmetered"]);
  await act(async () => {
    repoSelect.value = "owner/unmetered";
    repoSelect.dispatchEvent(new window.Event("change", { bubbles: true }));
  });
  await eventually(() => expect(asked.some(request => request.days === 14 && request.repository === "owner/unmetered")).toBeTruthy());
  await eventually(() => expect(query('[data-tab="spending"] [data-slot=stat-grid]').textContent).toMatch(/Tokens per merged PR.*80k \/ PR.*Token-only harnesses: USD not reported/));
  const unmeteredSpendTiles = query('[data-tab="spending"] [data-slot=stat-grid]').textContent;
  expect(unmeteredSpendTiles).toMatch(/Not reported/);
  expect(unmeteredSpendTiles).not.toMatch(/\$0\.00/);
  expect(unmeteredSpendTiles, "token-only summary avoids repeating unreported run notes across tiles").not.toMatch(/runs unreported/);
  expect([...query<HTMLSelectElement>('select[aria-label="Repository"]').options].map(o => o.value)).toStrictEqual(["", "owner/app", "owner/unmetered"]);

  // Switching back to Overview for a repo with zero merge-gate evaluations hides the Merge gate section.
  await selectTab("Overview");
  await eventually(() => expect(document.querySelector('[role="tabpanel"][data-tab="overview"]:not([aria-busy]) [data-slot=stat-grid]')).toBeTruthy());
  expect(document.querySelector('[aria-labelledby="merge-gate-heading"]')).toBe(null);
});

test("Dashboard Overview surfaces waiting gate counts in Jobs and Runs tiles when waiting jobs exist", { timeout: 30000 }, async context => {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/dashboard", pretendToBeVisual: true });
  const previous = new Map<string, PropertyDescriptor | undefined>();
  for (const name of ["window", "document", "navigator", "Node", "Event", "MouseEvent", "KeyboardEvent", "HTMLElement", "getComputedStyle", "requestAnimationFrame", "cancelAnimationFrame", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }
  const stats = {
    days: 14,
    repositories: ["owner/app"],
    jobs: { total: 9, active: 1, waiting: 2, done: 5, failed: 1, cancelled: 0 },
    runs: { total: 10, succeeded: 8, failed: 1, cancelled: 0 },
    successRate: 8 / 9,
    runTime: { median: 60_000, p90: 120_000 },
    waitTime: { median: 2_000, p90: 5_000 },
    daily: [{ day: "2026-11-28", jobs: 3, succeeded: 2, failed: 0, cancelled: 0, opened: 1, merged: 1, costUsd: 1.0, hasCost: true, tokens: 10_000, costUnknown: 0, touches: 0, steps: {} }],
    byPipeline: [],
    byRepository: [],
    bySource: [],
    models: [],
    modelSteps: [],
    pullRequests: { opened: 1, merged: 1, mergeRate: 1 },
    cycle: { merged: 1, reviewed: 0 },
    touches: { replies: 0, reruns: 0, reviews: 0, perPullRequest: 0 },
    steward: { retries: 0, rescued: 0 },
    steps: [],
  };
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
  await eventually(() => expect(document.querySelector('[role="tabpanel"][data-tab="overview"]:not([aria-busy]) [data-slot=stat-grid]')).toBeTruthy());

  const heroTiles = queryAll('[data-tab="overview"] > [data-slot=stat-grid] [data-slot=stat]');
  expect(heroTiles[3].textContent).toMatch(/Jobs.*9.*1 active, 2 waiting, 89% run success/);

  const execTiles = queryAll('[aria-labelledby="execution-heading"] [data-slot=stat]');
  expect(execTiles[0].textContent).toMatch(/Runs.*10.*1 jobs active, 2 waiting/);
});

test("Dashboard renders role-aware empty state for zero jobs, one-click reset for empty filters, and zero-PR steward copy", { timeout: 30000 }, async context => {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/dashboard", pretendToBeVisual: true });
  const previous = new Map<string, PropertyDescriptor | undefined>();
  for (const name of ["window", "document", "navigator", "Node", "Event", "MouseEvent", "KeyboardEvent", "HTMLElement", "getComputedStyle", "requestAnimationFrame", "cancelAnimationFrame", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }
  const emptyWorkspaceStats = {
    days: 14,
    repositories: [],
    jobs: { total: 0, active: 0, waiting: 0, done: 0, failed: 0, cancelled: 0 },
    runs: { total: 0, succeeded: 0, failed: 0, cancelled: 0 },
    daily: [],
    byPipeline: [],
    byRepository: [],
    bySource: [],
    models: [],
    modelSteps: [],
    pullRequests: { opened: 0, merged: 0, mergeRate: undefined },
    cycle: { merged: 0, reviewed: 0 },
    touches: { replies: 0, reruns: 0, reviews: 0, perPullRequest: undefined },
    steward: { retries: 0, rescued: 0 },
    steps: [],
  };
  const zeroPRStats = {
    ...emptyWorkspaceStats,
    days: 30,
    repositories: ["owner/app", "owner/quiet"],
    jobs: { total: 2, active: 1, waiting: 0, done: 0, failed: 1, cancelled: 0 },
    runs: { total: 1, succeeded: 0, failed: 1, cancelled: 0 },
    daily: [{ day: "2026-11-28", jobs: 2, succeeded: 0, failed: 1, cancelled: 0, opened: 0, merged: 0, costUsd: 0, hasCost: false, tokens: 0, costUnknown: 0, touches: 0, steps: {} }],
  };
  const asked: { days: number; repository: string }[] = [];
  let mode = "workspace";
  const answer = (stats: StatsInit) => c.reply(c.GetStatsResponseSchema, c.stats(stats));
  globalThis.fetch = async (url, options = {}) => {
    const { days = 14, repository = "" } = connectRequest<{ days?: number; repository?: string }>(url, options);
    asked.push({ days, repository });
    if (mode === "workspace") return answer({ ...emptyWorkspaceStats, days });
    if (repository === "owner/quiet" || days < 30) return answer({ ...emptyWorkspaceStats, days, repository, repositories: ["owner/app", "owner/quiet"] });
    return answer({ ...zeroPRStats, days });
  };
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

  // 1. Brand-new workspace: admin and member see clean empty state with New job CTA and no empty tile wall.
  for (const role of [c.UserRole.ADMIN, c.UserRole.MEMBER]) {
    await act(async () => root.render(React.createElement(DashboardPage, { key: `ws-${role}`, role, onSignedOut: () => {} })));
    await eventually(() => expect(document.querySelector("[data-slot=empty-state]")).toBeTruthy());
    expect(document.querySelectorAll("[data-slot=stat]").length, `${c.UserRole[role]} sees no empty stat tiles`).toBe(0);
    expect(document.querySelector('[role="tablist"]')).toBe(null);
    expect(document.querySelector('[data-slot=empty-state] a[href="#/new"]'), `${c.UserRole[role]} sees New job CTA`).toBeTruthy();
  }

  // 2. Brand-new workspace: viewer sees empty state without New job CTA.
  await act(async () => root.render(React.createElement(DashboardPage, { key: "ws-viewer", role: c.UserRole.VIEWER, onSignedOut: () => {} })));
  await eventually(() => expect(document.querySelector("[data-slot=empty-state]")).toBeTruthy());
  expect(document.querySelector('a[href="#/new"]'), "viewer must not see New job CTA").toBe(null);

  // 3. Filtered empty state (jobs exist older than 14 days) offers one-click Reset filters -> switches to 30 days and shows zero-PR steward copy.
  mode = "active";
  await act(async () => root.render(React.createElement(DashboardPage, { key: "filtered", role: c.UserRole.ADMIN, onSignedOut: () => {} })));
  await eventually(() => expect(document.querySelector("[data-slot=empty-state]")?.textContent || "").toMatch(/No jobs in the last 14 days/));
  const resetBtn = found(queryAll<HTMLButtonElement>("[data-slot=empty-state] button").find(b => b.textContent?.includes("Reset filters")));
  expect(resetBtn, "expected Reset filters CTA").toBeTruthy();
  await act(async () => resetBtn.click());
  await eventually(() => expect(document.querySelector('[data-tab="overview"] > [data-slot=stat-grid]')).toBeTruthy());
  expect(asked.some(request => request.days === 30 && request.repository === ""), "Reset filters requests 30-day all-repos view").toBeTruthy();
  const handsFreeTile = queryAll('[data-tab="overview"] > [data-slot=stat-grid] [data-slot=stat]')[2];
  expect(handsFreeTile.textContent).toMatch(/Hands-free merges.*None yet.*No merged PRs/);
  expect(handsFreeTile.textContent).not.toMatch(/No conflicts or CI fixes needed/);

  // 4. Filtering to a repo with 0 jobs shows repo-specific filtered empty state and resets back cleanly.
  const repoSelect = query<HTMLSelectElement>('select[aria-label="Repository"]');
  await act(async () => {
    repoSelect.value = "owner/quiet";
    repoSelect.dispatchEvent(new window.Event("change", { bubbles: true }));
  });
  await eventually(() => expect(document.querySelector("[data-slot=empty-state]")?.textContent || "").toMatch(/No jobs match these filters.*owner\/quiet/));
  const resetRepoBtn = found(queryAll<HTMLButtonElement>("[data-slot=empty-state] button").find(b => b.textContent?.includes("Reset filters")));
  expect(resetRepoBtn).toBeTruthy();
  await act(async () => resetRepoBtn.click());
  await eventually(() => expect(document.querySelector('[data-tab="overview"] > [data-slot=stat-grid]')).toBeTruthy());
  expect(query<HTMLSelectElement>('select[aria-label="Repository"]').value).toBe("");
});

async function eventually(check: () => void, attempts = 60) {
  for (let i = 0; i < attempts; i++) {
    try { check(); return; } catch (error) { if (i === attempts - 1) throw error; }
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }
}

// selectTab picks a dashboard tab the way a pointer does: Radix tabs switch on
// mousedown, not click.
async function selectTab(name: string) {
  const tab = found(queryAll('[role="tab"]').find(element => element.textContent === name));
  await act(async () => tab.dispatchEvent(new window.MouseEvent("mousedown", { bubbles: true, button: 0 })));
}
