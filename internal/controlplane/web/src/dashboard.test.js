import assert from "node:assert/strict";
import test from "node:test";
import React, { act } from "react";
import { JSDOM } from "jsdom";
import { testVite } from "./test-vite.js";
import { connectRequest, contract, isInsightsCall } from "./test-fixtures.js";

const c = await contract();
// dashboard.ts imports TypeScript, so it loads through Vite.
const {
  autoMergeRate, availableRepos, dailyTouchTrend, dashboardEmptyState, dayLabel, detailParts, doneRate, emptyNote, formatCostPerPR,
  formatMedianCost, formatMillis, formatPercent, formatRatio, formatSpend, formatTokens, formatUSD,
  handsFreeDetail, handsFreeMerges, hasDashboardActivity, jobsDetail, linePoints, mergeGateRiskParts, mergedWindow, modelLabel, monthLabel, niceMax,
  runsActiveDetail, runsOn, sortBySpend, sparkPoints, spendShare, statsView, stepDays, stepSeries,
  touchParts, unreportedNote,
} = await (await testVite()).ssrLoadModule("/src/dashboard.ts");

test("chart tops are round numbers above the data", () => {
  assert.equal(niceMax(0), 1);
  assert.equal(niceMax(1), 1);
  assert.equal(niceMax(3), 5);
  assert.equal(niceMax(7), 10);
  assert.equal(niceMax(12), 20);
  assert.equal(niceMax(240), 500);
  assert.equal(niceMax(0.35), 0.5);
  assert.equal(niceMax(1.4), 2);
});

test("numbers read plainly, and missing ones say so", () => {
  assert.equal(formatPercent(0.876), "88%");
  assert.equal(formatPercent(null), "None yet");
  assert.equal(formatMillis(125_000), "2m 5s");
  assert.equal(formatMillis(null), "None yet");
  assert.equal(formatTokens(950), "950");
  assert.equal(formatTokens(12_345), "12k");
  assert.equal(formatTokens(4_100_000), "4.1M");
});

test("spend formatting never presents unknown-cost harnesses as $0.00", () => {
  assert.equal(formatUSD(0.004), "$0.004");
  assert.equal(formatUSD(0.42), "$0.42");
  assert.equal(formatUSD(1234.5), "$1,234.50");
  assert.equal(formatUSD(null), "None yet");

  assert.equal(formatSpend({ costUsd: 12.5, hasCost: true, costUnknown: 0 }), "$12.50");
  assert.equal(formatSpend({ costUsd: 12.5, hasCost: true, costUnknown: 2 }), "$12.50+");
  assert.equal(formatSpend({ costUsd: 0, hasCost: false, costUnknown: 3, tokens: 45_000 }), "Not reported");
  assert.equal(formatSpend({ costUsd: 0, hasCost: false, costUnknown: 0, tokens: 12_000 }), "Not reported");
  assert.equal(formatSpend({ costUsd: 0, hasCost: false, costUnknown: 0, tokens: 0 }), "None yet");

  assert.equal(formatMedianCost({ medianCostUsd: 0.25, hasCost: true, costUnknown: 0 }), "$0.25");
  assert.equal(formatMedianCost({ medianCostUsd: 0.25, hasCost: true, costUnknown: 1 }), "$0.25+");
  assert.equal(formatMedianCost({ hasCost: false, costUnknown: 2 }), "Not reported");
  assert.equal(formatMedianCost({ hasCost: false, costUnknown: 0 }), "None yet");

  assert.equal(formatCostPerPR(1.5, { mergedPRs: 2, costUnknown: 0 }), "$1.50");
  assert.equal(formatCostPerPR(1.5, { mergedPRs: 2, costUnknown: 1 }), "$1.50+");
  assert.equal(formatCostPerPR(null, { mergedPRs: 2, costUnknown: 2 }), "Not reported");
  assert.equal(formatCostPerPR(null, { mergedPRs: 3, costUnknown: 3, tokens: 15_300_000 }), "5.1M / PR");
  assert.equal(formatCostPerPR(null, { mergedPRs: 3, costUnknown: 3, tokens: 1_000 }), "333 / PR");
  assert.equal(formatCostPerPR(null, { mergedPRs: 0, costUnknown: 2, tokens: 50_000 }), "None yet");

  assert.equal(unreportedNote(0), "");
  assert.equal(unreportedNote(1), "1 run unreported");
  assert.equal(unreportedNote(3, "step"), "3 steps unreported");
});

test("overview factory output helpers compute today/7d merges, hands-free detail, and empty states", () => {
  assert.deepEqual(mergedWindow([]), { today: 0, last7d: 0 });
  assert.deepEqual(mergedWindow([{ merged: 2 }, { merged: 1 }]), { today: 1, last7d: 3 });
  assert.deepEqual(
    mergedWindow([
      { merged: 5 }, // 8 days ago (excluded from last 7d)
      { merged: 1 }, { merged: 0 }, { merged: 2 }, { merged: 1 }, { merged: 0 }, { merged: 3 }, { merged: 2 },
    ]),
    { today: 2, last7d: 9 },
  );

  assert.deepEqual(handsFreeMerges({ merged: 4, reviewed: 1 }), { merged: 4, auto: 3, rate: 0.75 });
  assert.deepEqual(handsFreeMerges({ merged: 3, reviewed: 0 }), { merged: 3, auto: 3, rate: 1 });
  const noMerges = handsFreeMerges({ merged: 0, reviewed: 0 });
  assert.equal(noMerges.merged, 0);
  assert.equal(noMerges.auto, 0);
  assert.ok(Number.isNaN(noMerges.rate));

  assert.equal(handsFreeDetail({ merged: 3, reviewed: 2 }, { rescued: 2 }), "1 of 3 merged PRs, 2 PR Steward saves");
  assert.equal(handsFreeDetail({ merged: 1, reviewed: 0 }, { rescued: 1 }), "1 of 1 merged PR, 1 PR Steward save");
  assert.equal(handsFreeDetail({ merged: 2, reviewed: 1 }, { rescued: 0 }), "1 of 2 merged PRs, 0 PR Steward saves");
  assert.equal(handsFreeDetail({ merged: 0, reviewed: 0 }, { rescued: 1 }), "No merged PRs, 1 PR Steward save");
  assert.equal(handsFreeDetail({ merged: 0, reviewed: 0 }, { rescued: 0 }), "No merged PRs");

  assert.equal(hasDashboardActivity({ jobs: { total: 0 }, runs: { total: 0 }, pullRequests: { opened: 0, merged: 0 } }), false);
  assert.equal(hasDashboardActivity({ jobs: { total: 1 }, runs: { total: 0 }, pullRequests: { opened: 0, merged: 0 } }), true);
  assert.equal(dashboardEmptyState({ jobs: { total: 0 }, runs: { total: 0 }, pullRequests: { opened: 0, merged: 0 }, repositories: [] }), "workspace");
  assert.equal(dashboardEmptyState({ jobs: { total: 0 }, runs: { total: 0 }, pullRequests: { opened: 0, merged: 0 }, repositories: ["owner/app"] }), "filtered");
  assert.equal(dashboardEmptyState({ jobs: { total: 0 }, runs: { total: 0 }, pullRequests: { opened: 0, merged: 0 }, repositories: [] }, { repo: "owner/app" }), "filtered");
  assert.equal(dashboardEmptyState({ jobs: { total: 2 }, runs: { total: 2 }, pullRequests: { opened: 1, merged: 1 }, repositories: ["owner/app"] }), null);
});

test("model, month, repo and spend helpers handle defaults cleanly", () => {
  assert.equal(monthLabel("2026-11"), "Nov 2026");
  assert.equal(monthLabel(""), "This month");
  assert.equal(modelLabel({ harness: "claude", model: "claude-opus-5-5" }), "claude-opus-5-5");
  assert.equal(modelLabel({ harness: "agy", model: "" }), "Antigravity default");
  assert.equal(spendShare(2, 8), 0.25);
  assert.ok(Number.isNaN(spendShare(0, 0)));
  assert.deepEqual(
    sortBySpend([{ name: "a", costUsd: 1, tokens: 50 }, { name: "b", costUsd: 4, tokens: 10 }, { name: "c", costUsd: 0, tokens: 90 }]).map(x => x.name),
    ["b", "a", "c"],
  );
  assert.deepEqual(dailyTouchTrend([{ merged: 2, touches: 3 }, { merged: 0, touches: 0 }, { merged: 1, touches: 2 }]), [1.5, 0, 2]);
  assert.deepEqual(availableRepos({ repositories: ["owner/b", "owner/a"] }, ""), ["owner/a", "owner/b"]);
  assert.deepEqual(availableRepos({ repositories: ["owner/only"] }, "owner/selected"), ["owner/only", "owner/selected"]);
});

test("a day's runs add up its outcomes", () => {
  assert.equal(runsOn({ succeeded: 3, failed: 1, cancelled: 2 }), 6);
  assert.equal(dayLabel("2026-11-18"), "Nov 18");
});

test("done rate leaves out jobs still running or waiting at a gate", () => {
  assert.equal(doneRate({ jobs: { total: 6, active: 2, waiting: 1, done: 2, failed: 1 } }), 2 / 3);
  assert.ok(Number.isNaN(doneRate({ jobs: { total: 2, active: 1, waiting: 1 } })));
});

test("jobsDetail and runsActiveDetail surface waiting counts only when waiting jobs exist", () => {
  assert.equal(jobsDetail({ done: 5, active: 1, waiting: 0, failed: 2 }, 0.875), "1 active, 88% run success");
  assert.equal(jobsDetail({ done: 5, active: 1, failed: 2 }, 1), "1 active, 100% run success");
  assert.equal(jobsDetail({ done: 5, active: 1, waiting: 3, failed: 2 }, 0.8), "1 active, 3 waiting, 80% run success");
  assert.equal(jobsDetail({ done: 0, active: 2, waiting: 0, failed: 0 }, null), "2 active, No finished runs");
  assert.equal(runsActiveDetail({ active: 2, waiting: 0 }), "2 jobs active");
  assert.equal(runsActiveDetail({ active: 2 }), "2 jobs active");
  assert.equal(runsActiveDetail({ active: 2, waiting: 3 }), "2 jobs active, 3 waiting");
});

test("a sparkline spans its box, with the largest day at the top", () => {
  assert.deepEqual(sparkPoints([0, 5, 10], 100, 32), [[0, 32], [50, 16], [100, 0]]);
  assert.deepEqual(sparkPoints([0, 0], 100, 32), [[0, 32], [100, 32]], "an empty range lies flat on the floor");
  assert.deepEqual(sparkPoints([4], 100, 32), [], "one day has no shape to draw");
});

test("touches per pull request read as a short number", () => {
  assert.equal(formatRatio(0), "0");
  assert.equal(formatRatio(1.25), "1.3");
  assert.equal(formatRatio(3), "3");
  assert.equal(formatRatio(12.4), "12");
  assert.equal(formatRatio(null), "None yet");
  assert.equal(touchParts({ replies: 1, reruns: 2, reviews: 0 }), "1 reply, 2 reruns, 0 reviews");
});

test("each known step keeps its color, whichever ran most", () => {
  const busy = stepSeries(["review", "implement"]);
  const quiet = stepSeries(["implement", "review", "publish"]);
  assert.deepEqual(busy.map(({ label }) => label), ["Implement", "Review"]);
  assert.equal(busy[0].color, quiet[0].color);
  assert.equal(busy[1].color, quiet[1].color);
  assert.equal(quiet[2].color, "var(--color-border-strong)");
});

test("steps are not states, so their shades are neutral ink, never an andon hue", () => {
  const series = stepSeries(["implement", "plan", "test", "lint", "docs"]);
  for (const { color } of series) assert.match(color, /^var\(--color-(text|border)-/);
});

test("every chart and table says the same sentence when its range is empty", () => {
  assert.equal(emptyNote("runs", { days: 14 }), "No runs in the last 14 days");
  assert.equal(emptyNote("model spend", { days: 7, repo: "acme/api" }), "No model spend for acme/api in the last 7 days");
  assert.equal(detailParts("3 runs", "", false, "12k tokens"), "3 runs, 12k tokens");
});

test("other steps take the free colors and the rest fold into Other", () => {
  const series = stepSeries(["implement", "plan", "test", "lint", "docs"]);
  assert.deepEqual(series.map(({ label }) => label), ["Implement", "Plan", "Test", "Lint", "Other"]);
  assert.equal(new Set(series.map(({ color }) => color)).size, 5);
  assert.deepEqual(series.at(-1).names, ["docs"]);
  const days = stepDays([{ day: "2026-11-18", steps: { implement: 2, docs: 1 } }, { day: "2026-11-19", steps: {} }], series);
  assert.deepEqual(days[0], { day: "2026-11-18", "step:implement": 2, "step:plan": 0, "step:test": 0, "step:lint": 0, "step:other": 1 });
  assert.equal(days[1]["step:implement"], 0);
  assert.deepEqual(stepSeries([]), []);
});

test("a line chart's points sit mid-column, with the top at the chart's top", () => {
  assert.deepEqual(linePoints([0, 5, 10], 10), [[16.67, 100], [50, 50], [83.33, 0]]);
  assert.deepEqual(linePoints([0, 0], 0), [[25, 100], [75, 100]], "an empty range lies on the floor");
});

test("merge gate helpers compute auto-merge rate and risk summary", () => {
  assert.equal(autoMergeRate({ evaluated: 8, autoMerged: 4 }), 0.5);
  assert.equal(autoMergeRate({ evaluated: 4, autoMerged: 0 }), 0);
  assert.ok(Number.isNaN(autoMergeRate({ evaluated: 0, autoMerged: 0 })));
  assert.ok(Number.isNaN(autoMergeRate(null)));

  assert.equal(mergeGateRiskParts({ evaluated: 8, lowRisk: 5, mediumRisk: 2, highRisk: 1 }), "5 low, 2 medium, 1 high risk");
  assert.equal(mergeGateRiskParts({ evaluated: 0, lowRisk: 0, mediumRisk: 0, highRisk: 0 }), "");
  assert.equal(mergeGateRiskParts(null), "");
});

test("Dashboard tabs show Overview, Models (with By step & costUnknown), Spending, and filter by repo", { timeout: 30000 }, async context => {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/dashboard", pretendToBeVisual: true });
  const previous = new Map();
  for (const name of ["window", "document", "navigator", "Node", "Event", "MouseEvent", "KeyboardEvent", "HTMLElement", "getComputedStyle", "requestAnimationFrame", "cancelAnimationFrame", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }
  const asked = [];
  const makeStats = (days, repo) => {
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
      cycle: { merged: 3, reviewed: 2, toMerge: { median: 3_600_000, p90: 7_200_000 }, toPullRequest: { median: 600_000, p90: 1_200_000 }, toReview: { median: 1_800_000, p90: 2_400_000 }, review_toMerge: { median: 1_200_000, p90: 1_800_000 } },
      touches: { replies: 2, reruns: 1, reviews: 3, perPullRequest: 2 },
      steward: { retries: 3, rescued: 2 },
      steps: ["implement", "review"],
    };
  };

  globalThis.fetch = async (url, options = {}) => {
    assert.ok(isInsightsCall(url, "GetStats"), `unexpected ${url}`);
    const { days = 14, repository = "" } = connectRequest(url, options);
    asked.push({ days, repository });
    return c.reply(c.GetStatsResponseSchema, c.stats(makeStats(days, repository)));
  };
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;

  const server = await testVite();
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(document.getElementById("root"));
  context.after(async () => {
    await act(async () => root.unmount());
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else delete globalThis[name];
    }
  });

  const { DashboardPage } = await server.ssrLoadModule("/src/dashboard/dashboard-page.tsx");
  await act(async () => root.render(React.createElement(DashboardPage, { onSignedOut: () => {} })));

  // 1. Overview tab: 4 KPI tiles, charts immediately below, breakdown tables, and collapsible detailed telemetry.
  await eventually(() => assert.ok(document.querySelector('[role="tabpanel"][data-tab="overview"]:not([aria-busy]) [data-slot=stat-grid]')));
  assert.deepEqual([...document.querySelectorAll('[role="tab"]')].map(el => el.textContent), ["Overview", "Models", "Spending"]);
  const heroTiles = [...document.querySelectorAll('[data-tab="overview"] > [data-slot=stat-grid] [data-slot=stat]')];
  assert.equal(heroTiles.length, 4);
  assert.match(heroTiles[0].textContent, /PRs merged.*3.*1 today, 3 in the last 7 days/);
  assert.ok(heroTiles[0].querySelector("svg[data-sparkline]"), "PRs merged renders a daily sparkline");
  assert.match(heroTiles[1].textContent, /Cycle time.*1h 0m.*90% under 2h 0m/);
  assert.match(heroTiles[2].textContent, /Hands-free merges.*33%.*1 of 3 merged PRs, 2 PR Steward saves/);
  assert.match(heroTiles[3].textContent, /Jobs.*6.*0 active, 88% run success/);
  assert.ok(heroTiles[3].querySelector("svg[data-sparkline]"), "Jobs renders a daily sparkline");
  assert.doesNotMatch(document.querySelector('[data-tab="overview"]').textContent, /Spend this month/);

  const detailsPanel = document.querySelector('[data-tab="overview"] > details[data-slot=disclosure]');
  assert.ok(detailsPanel, "expected collapsible Detailed metrics section");
  assert.equal(detailsPanel.open, false, "Detailed metrics starts collapsed");

  const mergeTiles = [...detailsPanel.querySelectorAll('[aria-labelledby="merge-heading"] [data-slot=stat]')];
  assert.equal(mergeTiles.length, 4);
  assert.ok(mergeTiles[3].querySelector("svg[data-sparkline]"), "Human touches per PR renders a daily sparkline");

  // Sparklines are one neutral line under a figure's words, never behind them, and hidden from assistive tech.
  const sparklineTiles = [...document.querySelectorAll('[data-tab="overview"] [data-slot=stat]')].filter(tile => tile.querySelector("svg[data-sparkline]"));
  assert.equal(sparklineTiles.length, 4, "PRs merged, Jobs, Human touches per PR, and Runs each render a sparkline");
  for (const tile of sparklineTiles) {
    const sparkline = tile.querySelector("svg[data-sparkline]");
    assert.equal(sparkline.closest("[aria-hidden]")?.getAttribute("aria-hidden"), "true");
    assert.equal(sparkline.getAttribute("preserveAspectRatio"), "none");
    assert.equal(sparkline.querySelector("polyline")?.getAttribute("vector-effect"), "non-scaling-stroke");
    assert.equal(sparkline.querySelector("polygon"), null, "no gradient wash under the line");
    assert.match(sparkline.querySelector("polyline").getAttribute("class"), /stroke-text-tertiary/, "the line is neutral ink");
    const label = tile.querySelector("dt");
    assert.ok(label.compareDocumentPosition(sparkline) & dom.window.Node.DOCUMENT_POSITION_FOLLOWING, "the sparkline comes after the words");
  }

  const mergeGateSection = document.querySelector('[aria-labelledby="merge-gate-heading"]');
  assert.ok(mergeGateSection, "Merge gate section renders when verdicts exist");
  assert.match(mergeGateSection.textContent, /Merge gate, for pull requests evaluated in the last 14 days/);
  assert.match(mergeGateSection.textContent, /5 low, 2 medium, 1 high risk/);
  const gateTiles = [...mergeGateSection.querySelectorAll("[data-slot=stat]")];
  assert.equal(gateTiles.length, 4);
  assert.match(gateTiles[0].textContent, /Auto-merge rate.*50%.*4 of 8 evaluated PRs/);
  assert.match(gateTiles[1].textContent, /Approved \(low risk\).*5.*63% of evaluated, 4 auto-merged/);
  assert.match(gateTiles[2].textContent, /Held by policy.*2.*25% of evaluated/);
  assert.match(gateTiles[3].textContent, /Held by tripwire.*1.*13% of evaluated/);

  const execText = document.querySelector('[aria-labelledby="execution-heading"]').textContent;
  assert.match(execText, /Run success.*88%.*7 of 8 runs/);
  assert.match(execText, /Median run.*1m 20s/);
  assert.match(execText, /Median wait.*3s/);

  // 2. Models tab: compares claude-opus-5-5 vs gemini-4-neon-high, costUnknown never shows $0.00.
  await selectTab("Models");
  await eventually(() => assert.ok(document.querySelector('[role="tabpanel"][data-tab="models"]')));
  const modelRows = [...document.querySelectorAll('[data-tab="models"] tbody tr')];
  assert.equal(modelRows.length, 2);
  assert.match(modelRows[0].textContent, /claude-opus-5-5.*Claude Code.*5 \/ 6.*83%.*75%.*1m 30s.*\$0\.95.*\$6\.00.*120k.*1\.5.*25% rework/);
  assert.match(modelRows[1].textContent, /gemini-4-neon-high.*Antigravity.*3 \/ 4.*100%.*100%.*45s.*Not reported.*Not reported.*4 steps unreported.*240k.*0\.5/);
  assert.doesNotMatch(modelRows[1].textContent, /\$0\.00/, "unmetered harness must never display $0.00");

  // Toggle "By step" and filter to "review".
  await act(async () => [...document.querySelectorAll('[aria-label="Group models by"] button')].find(b => b.textContent === "By step").click());
  await eventually(() => assert.equal(document.querySelectorAll('[data-tab="models"] tbody tr').length, 3));
  assert.ok(document.querySelector('[data-tab="models"] thead th[data-model-name]')?.textContent === "Harness & model");
  await act(async () => [...document.querySelectorAll('[aria-label="Filter by step"] button')].find(b => b.textContent === "review").click());
  await eventually(() => assert.equal(document.querySelectorAll('[data-tab="models"] tbody tr').length, 1));
  assert.match(document.querySelector('[data-tab="models"] tbody tr').textContent, /review.*gemini-4-neon-high/);

  // 3. Spending tab: MTD, rolling-range, Cost per merged PR, Daily spend chart, Model/Repo/Pipeline tables.
  await selectTab("Spending");
  await eventually(() => assert.ok(document.querySelector('[role="tabpanel"][data-tab="spending"]')));
  const spendText = document.querySelector('[data-tab="spending"]').textContent;
  assert.match(spendText, /Total spend this month.*\$18\.50\+.*Nov 2026/);
  assert.match(spendText, /Spend \(14 days\).*\$6\.00\+/);
  assert.match(spendText, /Cost per merged PR.*\$2\.00\+/);
  assert.ok(document.querySelector('[aria-labelledby="spend-chart"]'));
  assert.ok(document.querySelector('[aria-labelledby="spend-models-table"]'));
  assert.ok(document.querySelector('[aria-labelledby="spend-repos-table"]')?.querySelector("[data-spend-table]"));
  assert.ok(document.querySelector('[aria-labelledby="spend-pipelines-table"]')?.querySelector("[data-spend-table]"));
  assert.equal(document.querySelector("#spend-pipelines-table")?.textContent, "Spend by pipeline");

  // Hovering the last column of Daily spend shows reported spend + unreported runs.
  const spendCols = document.querySelectorAll('[aria-labelledby="spend-chart"] [data-day]');
  await act(async () => spendCols[spendCols.length - 1].dispatchEvent(new window.MouseEvent("mouseover", { bubbles: true })));
  await eventually(() => assert.match(document.querySelector('[aria-labelledby="spend-chart"] [data-chart-reading]')?.textContent || "", /\$3\.50\+.*Tokens\s*20k.*Unreported\s*1 run/));

  // 4. Repository filter sends ?repo= and purely unmetered repo shows token/PR fallback and never displays $0.00.
  const repoSelect = document.querySelector('select[aria-label="Repository"]');
  assert.deepEqual([...repoSelect.options].map(o => o.value), ["", "owner/app", "owner/unmetered"]);
  await act(async () => {
    repoSelect.value = "owner/unmetered";
    repoSelect.dispatchEvent(new window.Event("change", { bubbles: true }));
  });
  await eventually(() => assert.ok(asked.some(request => request.days === 14 && request.repository === "owner/unmetered")));
  await eventually(() => assert.match(document.querySelector('[data-tab="spending"] [data-slot=stat-grid]').textContent, /Tokens per merged PR.*80k \/ PR.*Token-only harnesses: USD not reported/));
  const unmeteredSpendTiles = document.querySelector('[data-tab="spending"] [data-slot=stat-grid]').textContent;
  assert.match(unmeteredSpendTiles, /Not reported/);
  assert.doesNotMatch(unmeteredSpendTiles, /\$0\.00/);
  assert.doesNotMatch(unmeteredSpendTiles, /runs unreported/, "token-only summary avoids repeating unreported run notes across tiles");
  assert.deepEqual([...document.querySelector('select[aria-label="Repository"]').options].map(o => o.value), ["", "owner/app", "owner/unmetered"]);

  // Switching back to Overview for a repo with zero merge-gate evaluations hides the Merge gate section.
  await selectTab("Overview");
  await eventually(() => assert.ok(document.querySelector('[role="tabpanel"][data-tab="overview"]:not([aria-busy]) [data-slot=stat-grid]')));
  assert.equal(document.querySelector('[aria-labelledby="merge-gate-heading"]'), null);
});

test("Dashboard Overview surfaces waiting gate counts in Jobs and Runs tiles when waiting jobs exist", { timeout: 30000 }, async context => {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/dashboard", pretendToBeVisual: true });
  const previous = new Map();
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
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;

  const server = await testVite();
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(document.getElementById("root"));
  context.after(async () => {
    await act(async () => root.unmount());
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else delete globalThis[name];
    }
  });

  const { DashboardPage } = await server.ssrLoadModule("/src/dashboard/dashboard-page.tsx");
  await act(async () => root.render(React.createElement(DashboardPage, { onSignedOut: () => {} })));
  await eventually(() => assert.ok(document.querySelector('[role="tabpanel"][data-tab="overview"]:not([aria-busy]) [data-slot=stat-grid]')));

  const heroTiles = [...document.querySelectorAll('[data-tab="overview"] > [data-slot=stat-grid] [data-slot=stat]')];
  assert.match(heroTiles[3].textContent, /Jobs.*9.*1 active, 2 waiting, 89% run success/);

  const execTiles = [...document.querySelectorAll('[aria-labelledby="execution-heading"] [data-slot=stat]')];
  assert.match(execTiles[0].textContent, /Runs.*10.*1 jobs active, 2 waiting/);
});

test("Dashboard renders role-aware empty state for zero jobs, one-click reset for empty filters, and zero-PR steward copy", { timeout: 30000 }, async context => {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/dashboard", pretendToBeVisual: true });
  const previous = new Map();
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
  const asked = [];
  let mode = "workspace";
  const answer = stats => c.reply(c.GetStatsResponseSchema, c.stats(stats));
  globalThis.fetch = async (url, options = {}) => {
    const { days = 14, repository = "" } = connectRequest(url, options);
    asked.push({ days, repository });
    if (mode === "workspace") return answer({ ...emptyWorkspaceStats, days });
    if (repository === "owner/quiet" || days < 30) return answer({ ...emptyWorkspaceStats, days, repository, repositories: ["owner/app", "owner/quiet"] });
    return answer({ ...zeroPRStats, days });
  };
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;

  const server = await testVite();
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(document.getElementById("root"));
  context.after(async () => {
    await act(async () => root.unmount());
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else delete globalThis[name];
    }
  });

  const { DashboardPage } = await server.ssrLoadModule("/src/dashboard/dashboard-page.tsx");

  // 1. Brand-new workspace: admin and member see clean empty state with New job CTA and no empty tile wall.
  for (const role of [c.UserRole.ADMIN, c.UserRole.MEMBER]) {
    await act(async () => root.render(React.createElement(DashboardPage, { key: `ws-${role}`, role, onSignedOut: () => {} })));
    await eventually(() => assert.ok(document.querySelector("[data-slot=empty-state]")));
    assert.equal(document.querySelectorAll("[data-slot=stat]").length, 0, `${c.UserRole[role]} sees no empty stat tiles`);
    assert.equal(document.querySelector('[role="tablist"]'), null);
    assert.ok(document.querySelector('[data-slot=empty-state] a[href="#/new"]'), `${c.UserRole[role]} sees New job CTA`);
  }

  // 2. Brand-new workspace: viewer sees empty state without New job CTA.
  await act(async () => root.render(React.createElement(DashboardPage, { key: "ws-viewer", role: c.UserRole.VIEWER, onSignedOut: () => {} })));
  await eventually(() => assert.ok(document.querySelector("[data-slot=empty-state]")));
  assert.equal(document.querySelector('a[href="#/new"]'), null, "viewer must not see New job CTA");

  // 3. Filtered empty state (jobs exist older than 14 days) offers one-click Reset filters -> switches to 30 days and shows zero-PR steward copy.
  mode = "active";
  await act(async () => root.render(React.createElement(DashboardPage, { key: "filtered", role: c.UserRole.ADMIN, onSignedOut: () => {} })));
  await eventually(() => assert.match(document.querySelector("[data-slot=empty-state]")?.textContent || "", /No jobs in the last 14 days/));
  const resetBtn = [...document.querySelectorAll("[data-slot=empty-state] button")].find(b => b.textContent.includes("Reset filters"));
  assert.ok(resetBtn, "expected Reset filters CTA");
  await act(async () => resetBtn.click());
  await eventually(() => assert.ok(document.querySelector('[data-tab="overview"] > [data-slot=stat-grid]')));
  assert.ok(asked.some(request => request.days === 30 && request.repository === ""), "Reset filters requests 30-day all-repos view");
  const handsFreeTile = [...document.querySelectorAll('[data-tab="overview"] > [data-slot=stat-grid] [data-slot=stat]')][2];
  assert.match(handsFreeTile.textContent, /Hands-free merges.*None yet.*No merged PRs/);
  assert.doesNotMatch(handsFreeTile.textContent, /No conflicts or CI fixes needed/);

  // 4. Filtering to a repo with 0 jobs shows repo-specific filtered empty state and resets back cleanly.
  const repoSelect = document.querySelector('select[aria-label="Repository"]');
  await act(async () => {
    repoSelect.value = "owner/quiet";
    repoSelect.dispatchEvent(new window.Event("change", { bubbles: true }));
  });
  await eventually(() => assert.match(document.querySelector("[data-slot=empty-state]")?.textContent || "", /No jobs match these filters.*owner\/quiet/));
  const resetRepoBtn = [...document.querySelectorAll("[data-slot=empty-state] button")].find(b => b.textContent.includes("Reset filters"));
  assert.ok(resetRepoBtn);
  await act(async () => resetRepoBtn.click());
  await eventually(() => assert.ok(document.querySelector('[data-tab="overview"] > [data-slot=stat-grid]')));
  assert.equal(document.querySelector('select[aria-label="Repository"]').value, "");
});

async function eventually(check, attempts = 60) {
  for (let i = 0; i < attempts; i++) {
    try { check(); return; } catch (error) { if (i === attempts - 1) throw error; }
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }
}

// selectTab picks a dashboard tab the way a pointer does: Radix tabs switch on
// mousedown, not click.
async function selectTab(name) {
  const tab = [...document.querySelectorAll('[role="tab"]')].find(element => element.textContent === name);
  await act(async () => tab.dispatchEvent(new window.MouseEvent("mousedown", { bubbles: true, button: 0 })));
}
