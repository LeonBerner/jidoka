import { expect, test } from "vitest";
import React, { act } from "react";
import { InsightsPage } from "./insights-page";
import * as c from "@/testing/fixtures";
import { mockApi, connectFailure } from "@/testing/api";
import { buttonNamed, click, eventually, found, press, query, queryAll, render, setValue, active } from "@/testing/dom";

const { InsightsService, SetupService, UserRole } = c;
type StatsInit = NonNullable<Parameters<typeof c.stats>[0]>;

const daily = (days: number, runs: (index: number) => { succeeded: number; failed: number } = () => ({ succeeded: 4, failed: 1 })) =>
  Array.from({ length: days }, (_, index) => ({ day: new Date(Date.UTC(2026, 10, 30 - (days - 1 - index))).toISOString().slice(0, 10), ...runs(index) }));

// The last 30 days, and the 60 the page reads to know the 30 before them.
const thirty: StatsInit = {
  repositories: ["acme/web", "acme/api"],
  jobs: { total: 420, active: 5, waiting: 3, done: 380, failed: 32 },
  runs: { total: 1000, succeeded: 860, failed: 140 },
  cycle: { merged: 120, reviewed: 35 },
  costUsd: 1284,
  hasCost: true,
  costPerMergedPr: 10.7,
  tokens: 9_000_000,
  daily: daily(30, index => ({ succeeded: 10 + (index % 20), failed: index % 3 })),
  models: [
    { harness: "claude", model: "claude-opus-5-5", runs: 640, steps: 900, passed: 801, failed: 99, passRate: 0.89, medianCostUsd: 1.4, hasCost: true, stepTime: { median: 1_860_000 } },
    { harness: "agy", model: "", runs: 80, steps: 120, passed: 91, failed: 29, passRate: 0.76, costUnknown: 80, tokens: 400_000, stepTime: { median: 2_640_000 } },
  ],
};
const sixty: StatsInit = {
  ...thirty,
  jobs: { total: 760, done: 700, failed: 60 },
  runs: { total: 1860, succeeded: 1690, failed: 310 },
  cycle: { merged: 220, reviewed: 70 },
  costUsd: 2684,
  daily: daily(60),
};

function serve(statsFor: (days: number, repository: string) => StatsInit | Promise<StatsInit>) {
  return mockApi()
    .on(InsightsService.method.getStats, async ({ days, repository }) => c.stats({ days, repository, ...await statsFor(days, repository) }))
    .on(SetupService.method.getSetup, () => c.getSetup({ ready: true, projects: [
      { repository: "acme/api", source: c.ProjectSource.CONFIG, autoMerge: true },
      { repository: "Acme/Web", source: c.ProjectSource.APP },
    ] }));
}

const asked = (api: ReturnType<typeof serve>) => api.calls(InsightsService.method.getStats).map(call => [call.request.days, call.request.repository]);
const figures = () => queryAll("[data-slot=stat]").map(stat => [query("dt", stat), query("dt + dd", stat), ...queryAll("dd + dd > span:not([data-slot])", stat)].map(part => part.textContent));
const range = (days: string) => click(buttonNamed(days, query('[aria-label="Range"]')));

async function showInsights(props: React.ComponentProps<typeof InsightsPage> = {}) {
  await render(React.createElement(InsightsPage, props));
  await eventually(() => expect(document.querySelector("[data-insights]:not([aria-busy]), [data-slot=empty-state]")).toBeTruthy());
}

test("Insights opens on 30 days of every project, each figure against the 30 days before", async () => {
  const api = serve(days => (days === 60 ? sixty : thirty));
  await showInsights();
  await eventually(() => expect(document.querySelectorAll("[data-change]").length).toBe(4));

  expect(asked(api), "the range, and twice the range to know the days before it").toStrictEqual([[30, ""], [60, ""]]);
  expect(query("[data-range]").textContent).toBe("Last 30 days, all projects");
  expect(figures()).toStrictEqual([
    ["Jobs finished", "412", "+18% on the 30 days before", "380 done, 32 failed"],
    ["Success rate", "86%", "+3 points on the 30 days before", "860 of 1,000 runs"],
    ["Merged without a person", "71%", "+6 points on the 30 days before", "85 of 120 merged PRs"],
    ["Spend", "$1,284.00", "−8% on the 30 days before", "$10.70 per merged PR"],
  ]);
});

test("90 days reach further back than GetStats looks, so the page reads them once and says nothing moved", async () => {
  const api = serve(() => thirty);
  await showInsights();
  await range("90 days");
  await eventually(() => expect(query("[data-range]").textContent).toBe("Last 90 days, all projects, with no earlier period to compare"));
  await eventually(() => expect(document.querySelector("[data-refresh]")).toBe(null));

  expect(asked(api).slice(2), "no read of 180 days, which the API refuses").toStrictEqual([[90, ""]]);
  expect(document.querySelector("[data-slot=error-banner]")?.textContent).toBe(undefined);
  expect(document.querySelectorAll("[data-change]").length).toBe(0);
  expect(document.querySelectorAll("[data-slot=stat] [data-slot=skeleton]").length, "nothing waits for a comparison").toBe(0);
  expect(figures()[1]).toStrictEqual(["Success rate", "86%", "860 of 1,000 runs"]);
});

test("a figure with nothing on one side says what the other side had", async () => {
  const seven: StatsInit = { jobs: { total: 4, done: 3, failed: 1 }, runs: { total: 2, cancelled: 2 }, cycle: { merged: 0 }, costUsd: 20, hasCost: true, daily: daily(7) };
  const fourteen: StatsInit = { jobs: { total: 8, done: 6, failed: 2 }, runs: { total: 14, succeeded: 10, failed: 2, cancelled: 2 }, cycle: { merged: 0 }, costUsd: 40, hasCost: true, daily: daily(14) };
  serve(days => (days === 14 ? fourteen : days === 7 ? seven : thirty));
  await showInsights();
  await range("7 days");
  await eventually(() => expect(figures()[0][1]).toBe("4"));
  await eventually(() => expect(document.querySelectorAll("[data-change]").length).toBe(4));

  expect(figures()).toStrictEqual([
    ["Jobs finished", "4", "Same as the 7 days before", "3 done, 1 failed"],
    ["Success rate", "None yet", "83% in the 7 days before", "No finished runs"],
    ["Merged without a person", "None yet", "None in the 7 days before", "No merged PRs"],
    ["Spend", "$20.00", "Same as the 7 days before", "No merged PRs"],
  ]);
});

test("a wider read for the last range is never set beside a new one: the change waits for its own", async () => {
  let release!: () => void;
  const held = new Promise<void>(resolve => { release = resolve; });
  serve(async days => {
    if (days === 14) await held;
    return days === 60 ? sixty : days === 14 ? { ...thirty, daily: daily(14) } : { ...thirty, daily: daily(days) };
  });
  await showInsights();
  await eventually(() => expect(document.querySelectorAll("[data-change]").length).toBe(4));
  await range("7 days");
  await eventually(() => expect(document.querySelectorAll('[data-chart="runs"] [data-day]').length).toBe(7));

  expect(document.querySelectorAll("[data-change]").length, "60 days do not tell the 7 days before").toBe(0);
  expect(document.querySelectorAll("[data-slot=stat] [data-slot=skeleton]").length, "each figure holds its change's place").toBe(4);
  await act(async () => release());
  await eventually(() => expect(document.querySelectorAll("[data-change]").length).toBe(4));
});

test("the chart is a column a day: failures at the foot in the stopped colour, today darker and named", async () => {
  serve(days => (days === 60 ? sixty : thirty));
  await showInsights();
  const chart = query('[data-chart="runs"]');

  expect(query("h2", chart).textContent).toBe("Runs per day");
  expect(queryAll("li", chart).map(item => item.textContent)).toStrictEqual(["Succeeded", "Failed"]);
  const days = queryAll("[data-day]", chart);
  expect(days.length).toBe(30);
  expect(days.filter(day => day.dataset.today).map(day => day.dataset.day), "only the last day is today").toStrictEqual(["2026-11-30"]);
  const segments = (day: HTMLElement) => queryAll("[data-segment]", day).map(segment => segment.dataset.segment);
  expect(segments(days[29]), "the failures sit under the runs that succeeded").toStrictEqual(["succeeded", "failed"]);
  expect(segments(days[0]), "a day with no failure has no red").toStrictEqual(["succeeded"]);
  for (const failed of queryAll('[data-segment="failed"]', chart)) expect(failed.className).toMatch(/--status-stopped/);
  for (const succeeded of queryAll('[data-segment="succeeded"]', chart)) expect(succeeded.className, "a run that succeeded is ink").not.toMatch(/--status-/);
  expect(query('[data-segment="succeeded"]', days[29]).className, "today is darker than the days before it").not.toBe(query('[data-segment="succeeded"]', days[28]).className);

  const dates = query("[data-chart-dates]", chart);
  expect(dates.className, "the dates are set in mono").toMatch(/font-mono/);
  expect(queryAll("span span", dates).map(label => label.textContent).filter(Boolean)).toStrictEqual(["Nov 5", "Nov 10", "Nov 15", "Nov 20", "Nov 25", "Today"]);
  expect(queryAll("[data-tick]", chart).map(tick => tick.textContent), "the rules run to a round top above the busiest day").toStrictEqual(["0", "10", "20", "30"]);
});

test("the chart is one tab stop: the arrow keys read each day, Escape puts the reading away", async () => {
  serve(days => (days === 60 ? sixty : thirty));
  await showInsights();
  const plot = query('[data-chart="runs"] [role="group"][tabindex="0"]');
  expect(document.querySelectorAll('[data-chart="runs"] [tabindex]').length, "its days are not tab stops of their own").toBe(1);
  const reading = () => query('[role="status"]', plot).textContent;

  await press(plot, "ArrowRight");
  expect(reading(), "the first key lands on today").toBe("Today: 19 succeeded, 2 failed");
  expect(query("[data-chart-reading]", plot).textContent).toMatch(/^Today, Nov 30Succeeded19Failed2$/);
  await press(plot, "ArrowLeft");
  expect(reading()).toBe("Nov 29: 18 succeeded, 1 failed");
  await press(plot, "Home");
  expect(reading()).toBe("Nov 1: 10 succeeded, 0 failed");
  await press(plot, "Escape");
  expect(reading()).toBe("");
  expect(plot.querySelector("[data-chart-reading]")).toBe(null);
});

test("each harness and model shows how often its steps passed, what a run spent on it and how long a step took", async () => {
  serve(days => (days === 60 ? sixty : thirty));
  await showInsights();
  const table = query('[aria-labelledby="models-table"]');

  expect(queryAll("thead th", table).map(head => head.textContent)).toStrictEqual(["Model", "Success rate", "Cost per run", "Median step time"]);
  expect(queryAll("tbody tr", table).map(row => [...row.children].map(cell => cell.textContent))).toStrictEqual([
    ["claude-opus-5-5Claude Code", "89%", "$1.40", "31m 0s"],
    ["Antigravity defaultAntigravity", "76%", "Not reported", "44m 0s"],
  ]);
  const meter = query("tbody tr [data-slot=meter]", table);
  expect(meter.title).toBe("801 steps passed, 99 failed");
  expect(query("[aria-hidden] span", meter).style.width).toBe("89%");
});

const judged: StatsInit = {
  ...thirty,
  byRepository: [
    { name: "acme/web", agreement: { agreed: 10, tooLoose: 1, tooStrict: 1 } },
    { name: "acme/docs" },
    { name: "acme/api", agreement: { agreed: 40 } },
  ],
};
const agreement = () => queryAll("[data-agreement]").map(row => queryAll("th, td", row).map(cell => cell.textContent));

test("the merge gate panel shows each project's agreement with people, and whether it auto-merges", async () => {
  serve(() => judged);
  await showInsights();
  await eventually(() => expect(queryAll('[data-agreement] a').length).toBe(2));

  expect(agreement()).toStrictEqual([
    ["acme/apiAuto-merge on", "100%40 of 40 verdicts", "0", "0"],
    ["acme/docs", "None yet", "", ""],
    ["acme/webObserve mode", "83%10 of 12 verdicts", "1", "1"],
  ]);
  expect(query('[data-agreement="acme/web"] a').getAttribute("href")).toBe("#/settings/projects");
});

test("a member sees the agreement, and the settings only an admin may read are not asked for", async () => {
  const api = serve(() => judged);
  await showInsights({ role: UserRole.MEMBER });
  expect(agreement()[2]).toStrictEqual(["acme/web", "83%10 of 12 verdicts", "1", "1"]);
  expect(api.calls(SetupService.method.getSetup).length).toBe(0);
});

test("the merge gate panel says so when no person has answered a verdict", async () => {
  serve(() => ({ ...thirty, byRepository: [{ name: "acme/web" }] }));
  await showInsights();
  expect(query('[aria-labelledby="agreement-table"] [data-chart-empty]').textContent).toBe("No person has answered a merge gate verdict from the last 30 days");
});

test("picking a project reads its range and the wider one, and the filter keeps every project", async () => {
  const api = serve(days => (days === 60 ? sixty : thirty));
  await showInsights();
  const filter = query<HTMLSelectElement>('select[aria-label="Project"]');
  expect([...filter.options].map(option => option.textContent)).toStrictEqual(["All projects", "acme/api", "acme/web"]);

  await setValue(filter, "acme/web");
  await eventually(() => expect(asked(api).slice(2)).toStrictEqual([[30, "acme/web"], [60, "acme/web"]]));
  expect(query("[data-range]").textContent).toBe("Last 30 days, acme/web");
});

test("a workspace with no jobs yet offers to start one, to anyone who may", async () => {
  serve(() => ({ repositories: [], daily: daily(30, () => ({ succeeded: 0, failed: 0 })) }));
  await showInsights({ role: UserRole.MEMBER });
  const empty = query("[data-slot=empty-state]");
  expect(query("h2", empty).textContent).toBe("No jobs yet");
  expect(query<HTMLAnchorElement>("a", empty).getAttribute("href")).toBe("#/new");
  expect(document.querySelector('[aria-label="Range"]'), "a range of nothing is no choice").toBe(null);
  expect(document.querySelector("[data-range]")).toBe(null);

  await showInsights({ role: UserRole.VIEWER });
  expect(query("[data-slot=empty-state]").querySelector('a[href="#/new"]'), "a viewer cannot start a job").toBe(null);
});

test("a project and range that matched nothing lead back to every project over 90 days", async () => {
  const api = serve((days, repository) => (repository
    ? { repositories: ["acme/api", "acme/web"], daily: daily(days, () => ({ succeeded: 0, failed: 0 })) }
    : days === 60 ? sixty : thirty));
  await showInsights();
  await setValue(query<HTMLSelectElement>('select[aria-label="Project"]'), "acme/api");
  await eventually(() => expect(document.querySelector("[data-slot=empty-state]")).toBeTruthy());
  const empty = query("[data-slot=empty-state]");
  expect(query("h2", empty).textContent).toBe("No jobs match these filters");
  expect(empty.textContent).toMatch(/No jobs ran for acme\/api in the last 30 days\./);
  await click(buttonNamed("Reset filters"));
  await eventually(() => expect(query("[data-range]").textContent).toBe("Last 90 days, all projects, with no earlier period to compare"));
  expect(found(asked(api).at(-1))).toStrictEqual([90, ""]);
  expect(query<HTMLSelectElement>('select[aria-label="Project"]').value).toBe("");
});

test("Insights says why its figures did not load, and Retry loads them", async () => {
  let calls = 0;
  mockApi()
    .on(c.InsightsService.method.getStats, () => {
      calls += 1;
      if (calls === 1) return connectFailure("internal", "stats fetch failed");
      return c.stats();
    })
    .on(c.SetupService.method.listRepositories, () => c.listRepositories());

  await render(React.createElement(InsightsPage));
  await eventually(() => expect(document.querySelector('[data-slot=error-banner][role="alert"]')?.textContent || "").toMatch(/stats fetch failed/));
  await click(query("[data-slot=error-banner] button"));
  await eventually(() => expect(document.querySelector("[data-slot=error-banner]")).toBe(null));
});

test("Insights holds its layout on a cold load, and keeps its numbers while a new range or project loads", async () => {
  const pending: { days: number; repository: string; resolve: () => void }[] = [];
  // Jobs finished, by range: the 7 and 30 days, and the 14 and 60 the page reads beside them.
  const finished: Record<number, [done: number, failed: number]> = { 7: [3, 0], 14: [5, 1], 30: [8, 1], 60: [14, 2] };
  const makeStats = (days: number, repository: string) => c.stats({
    days,
    repository,
    repositories: ["owner/app", "owner/api"],
    jobs: { total: finished[days][0] + finished[days][1], done: finished[days][0], failed: finished[days][1] },
    runs: { total: 4, succeeded: 3, failed: 1 },
    daily: [{ day: "2026-11-28", jobs: 1, succeeded: 3, failed: 1 }],
  });
  mockApi().on(InsightsService.method.getStats, ({ days, repository }) => new Promise(resolve => {
    pending.push({ days, repository, resolve: () => resolve(makeStats(days, repository)) });
  }));
  const answer = async () => {
    const asked = pending.splice(0);
    await act(async () => asked.forEach(request => request.resolve()));
    return asked.map(({ days, repository }) => [days, repository]);
  };
  const jobsFinished = () => query("[data-slot=stat] dt + dd").textContent;

  await render(React.createElement(InsightsPage));

  const busy = () => document.querySelector('[data-insights][aria-busy="true"]');
  expect(query('[role="status"]', found(busy())).textContent).toBe("Loading Insights");
  expect(document.querySelector("header [data-project-skeleton]"), "the project filter keeps its place").toBeTruthy();
  expect(document.querySelector("[data-refresh]"), "no updating mark on a cold load").toBe(null);
  expect(queryAll("[data-slot=stat] dt", found(busy())).map(label => label.textContent)).toStrictEqual(["Jobs finished", "Success rate", "Merged without a person", "Spend"]);
  expect(queryAll("[data-slot=panel][aria-busy=true] h2", found(busy())).map(title => title.textContent)).toStrictEqual(["Runs per day", "Merge gate", "Harness and model"]);

  await eventually(() => expect(pending.length).toBe(2));
  expect(await answer(), "the range, and twice the range to compare with").toStrictEqual([[30, ""], [60, ""]]);
  await eventually(() => expect(busy()).toBe(null));
  expect(document.querySelector("[data-project-skeleton]")).toBe(null);
  expect(document.querySelector('select[aria-label="Project"]')).toBeTruthy();
  expect(jobsFinished()).toBe("9");

  await click(buttonNamed("7 days", query('[aria-label="Range"]')));
  await eventually(() => expect(pending.length).toBe(2));
  expect(busy(), "a new range does not fall back to skeletons").toBe(null);
  expect(jobsFinished(), "the last numbers stay").toBe("9");
  expect(query("[data-insights]").getAttribute("data-refreshing")).toBe("true");
  expect(document.querySelector('[data-refresh][aria-label="Updating Insights"]')).toBeTruthy();
  expect(await answer()).toStrictEqual([[7, ""], [14, ""]]);
  await eventually(() => expect(jobsFinished()).toBe("3"));
  expect(document.querySelector("[data-refresh]")).toBe(null);
  expect(query("[data-insights]").getAttribute("data-refreshing")).toBe(null);

  await setValue(query<HTMLSelectElement>('select[aria-label="Project"]'), "owner/app");
  await eventually(() => expect(pending.length).toBe(2));
  expect(jobsFinished()).toBe("3");
  expect(document.querySelector('[data-refresh][aria-label="Updating Insights"]')).toBeTruthy();
  expect(await answer()).toStrictEqual([[7, "owner/app"], [14, "owner/app"]]);
  await eventually(() => expect(document.querySelector("[data-refresh]")).toBe(null));
});
