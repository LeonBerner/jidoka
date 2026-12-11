// Helpers for the dashboard. They take the InsightsService.GetStats reply as
// statsView turns it.
import { isMessage } from "@bufbuild/protobuf";
import { DurationSchema, type Duration } from "@bufbuild/protobuf/wkt";
import type { GetStatsResponse } from "@/gen/jidoka/v1/insights_pb";
import { durationMillis } from "@/lib/timestamp";
import { harnessLabel } from "./agents";
import { formatDuration } from "./jobs";

// Plain is a generated message as the dashboard reads it: int64 counts are
// numbers, durations are milliseconds, and the generated bookkeeping is gone.
type Plain<T> = T extends bigint ? number
  : T extends Duration ? number
  : T extends readonly (infer Item)[] ? Plain<Item>[]
  : T extends object ? { [Key in keyof T as Key extends `$${string}` ? never : Key]: Plain<T[Key]> }
  : T;

// StatsView is a GetStatsResponse with its int64 token counts as numbers and
// its Durations as milliseconds. The charts add these up and divide them, and a
// token count stays far below 2^53, so the conversion loses nothing.
export type StatsView = Plain<GetStatsResponse>;

// StatsDay is one day of the range.
export type StatsDay = StatsView["daily"][number];

// StatsGroup is the jobs, time and spend of one pipeline, repository or source.
export type StatsGroup = StatsView["byPipeline"][number];

// ModelStats is how one harness and model did, over the range or in one step.
export type ModelStats = StatsView["models"][number];

function plain(value: unknown): unknown {
  if (typeof value === "bigint") return Number(value);
  if (Array.isArray(value)) return value.map(plain);
  if (isMessage(value, DurationSchema)) return durationMillis(value);
  if (value && typeof value === "object") {
    return Object.fromEntries(Object.entries(value).filter(([key]) => !key.startsWith("$")).map(([key, item]) => [key, plain(item)]));
  }
  return value;
}

// statsView is the one place the dashboard meets bigint and Duration: it turns
// a GetStatsResponse into the StatsView every chart and table reads.
export function statsView(stats: GetStatsResponse): StatsView {
  return plain(stats) as StatsView;
}

export const ranges = [7, 14, 30];

export const tabs: [string, string][] = [
  ["overview", "Overview"],
  ["models", "Models"],
  ["spending", "Spending"],
];

// A reported figure, or nothing when the API had none to report.
type Figure = number | null | undefined;

export function formatPercent(rate: Figure): string {
  return Number.isFinite(rate) ? `${Math.round((rate as number) * 100)}%` : "None yet";
}

export function formatMillis(milliseconds: Figure): string {
  return Number.isFinite(milliseconds) ? formatDuration(milliseconds as number) : "None yet";
}

export function formatCount(value: number | undefined): string {
  return new Intl.NumberFormat("en").format(value || 0);
}

// A compact token count: 950, 12.3k, 4.1M.
export function formatTokens(value: number | undefined): string {
  const count = value || 0;
  if (count < 1000) return String(count);
  if (count < 1_000_000) return `${(count / 1000).toFixed(count < 10_000 ? 1 : 0)}k`;
  return `${(count / 1_000_000).toFixed(1)}M`;
}

// contextPerRun is the context a run's agents started with, on average: the
// estimated tokens over the runs that measured them. It is NaN when none did.
export function contextPerRun(context: { tokens: number; runs: number } | undefined): number {
  return context?.runs ? context.tokens / context.runs : NaN;
}

// contextTitle says what a context figure counts and that it is an estimate.
export const contextTitle = "What Jidoka gives each agent before its task: its instructions with the factory’s rules and skills index, the router skill, and the repository’s CLAUDE.md and AGENTS.md. Estimated at 4 bytes a token.";

// formatUSD formats a reported dollar amount: $0.004, $0.42, $12.50, $1,234.50.
export function formatUSD(value: Figure): string {
  if (typeof value !== "number" || !Number.isFinite(value)) return "None yet";
  if (value >= 1000) {
    return `$${new Intl.NumberFormat("en", { minimumFractionDigits: 2, maximumFractionDigits: 2 }).format(value)}`;
  }
  if (value > 0 && value < 0.01) return `$${value.toFixed(3)}`;
  return `$${value.toFixed(2)}`;
}

// Spend is what formatSpend reads: a day, a group, a model, a month or the range.
type Spend = { costUsd?: number; hasCost?: boolean; costUnknown?: number; tokens?: number };

// formatSpend displays reported USD spend while never presenting unmetered or
// unknown-cost runs as $0.00.
export function formatSpend({ costUsd = 0, hasCost = false, costUnknown: unknown = 0, tokens = 0 }: Spend = {}): string {
  const reported = hasCost || costUsd > 0;
  if (reported && costUsd > 0) return `${formatUSD(costUsd)}${unknown > 0 ? "+" : ""}`;
  if (reported && !unknown) return "$0.00";
  if (unknown > 0 || tokens > 0) return "Not reported";
  return "None yet";
}

// formatMedianCost displays median per-step cost, or "Not reported" when a
// harness does not report USD cost.
export function formatMedianCost({ medianCostUsd, hasCost = false, costUnknown: unknown = 0 }: { medianCostUsd?: number; hasCost?: boolean; costUnknown?: number } = {}): string {
  if (typeof medianCostUsd === "number" && Number.isFinite(medianCostUsd) && (hasCost || medianCostUsd > 0)) {
    return `${formatUSD(medianCostUsd)}${unknown > 0 ? "+" : ""}`;
  }
  if (unknown > 0) return "Not reported";
  return "None yet";
}

// formatCostPerPR formats cost per merged PR without claiming $0.00 when runs
// had unreported cost. When USD cost is unreported and tokens were recorded,
// it falls back to tokens per merged PR.
export function formatCostPerPR(value: Figure, { mergedPRs = 0, costUnknown = 0, tokens = 0 }: { mergedPRs?: number; costUnknown?: number; tokens?: number } = {}): string {
  if (typeof value === "number" && Number.isFinite(value)) return `${formatUSD(value)}${costUnknown > 0 ? "+" : ""}`;
  if (mergedPRs > 0 && tokens > 0) return `${formatTokens(Math.round(tokens / mergedPRs))} / PR`;
  if (mergedPRs > 0 && costUnknown > 0) return "Not reported";
  return "None yet";
}

// mergedWindow returns merged PR counts for today (the last UTC day in daily)
// and the trailing up-to-7 UTC days.
export function mergedWindow(daily: { merged?: number }[] = []): { today: number; last7d: number } {
  const today = daily.length ? (daily[daily.length - 1]?.merged || 0) : 0;
  const last7d = daily.slice(-7).reduce((sum, day) => sum + (day?.merged || 0), 0);
  return { today, last7d };
}

type Cycle = { merged?: number; reviewed?: number };

// handsFreeMerges computes the share and count of merged PRs that landed
// without a human review.
export function handsFreeMerges(cycle: Cycle | undefined = {}): { merged: number; auto: number; rate: number } {
  const merged = cycle?.merged || 0;
  const reviewed = Math.min(Math.max(cycle?.reviewed || 0, 0), merged);
  const auto = merged - reviewed;
  return { merged, auto, rate: merged > 0 ? auto / merged : NaN };
}

// handsFreeDetail pairs the hands-free merge count with PR Steward saves
// for the Overview Hands-free merges KPI tile.
export function handsFreeDetail(cycle: Cycle | undefined = {}, steward: { rescued?: number } | undefined = {}): string {
  const { merged, auto } = handsFreeMerges(cycle);
  const rescued = steward?.rescued || 0;
  if (merged > 0) {
    return `${formatCount(auto)} of ${plural(merged, "merged PR")}, ${plural(rescued, "PR Steward save")}`;
  }
  if (rescued > 0) return `No merged PRs, ${plural(rescued, "PR Steward save")}`;
  return "No merged PRs";
}

// hasDashboardActivity reports whether the stats contain any jobs, runs, or
// pull requests in the selected range.
export function hasDashboardActivity(stats: StatsView | null | undefined): boolean {
  if (!stats) return false;
  return (stats.jobs?.total || 0) > 0
    || (stats.runs?.total || 0) > 0
    || (stats.pullRequests?.opened || 0) > 0
    || (stats.pullRequests?.merged || 0) > 0;
}

// dashboardEmptyState distinguishes a brand-new workspace with no jobs yet
// ("workspace") from an active workspace whose current repo/range filter
// matched nothing ("filtered"), or null when the range has data.
export function dashboardEmptyState(stats: StatsView | null | undefined, { repo = "" } = {}): "workspace" | "filtered" | null {
  if (!stats || hasDashboardActivity(stats)) return null;
  const hasWorkspaceHistory = Boolean(repo)
    || (stats.repositories?.length || 0) > 0
    || (stats.monthSpend?.runs || 0) > 0;
  return hasWorkspaceHistory ? "filtered" : "workspace";
}

type JobCounts = { active?: number; waiting?: number };

// jobsDetail summarises active/waiting job counts and run success rate for
// the Overview Jobs KPI tile.
export function jobsDetail(jobs: JobCounts | undefined = {}, successRate: Figure = null): string {
  const parts = [`${formatCount(jobs?.active)} active`];
  if ((jobs?.waiting || 0) > 0) parts.push(`${formatCount(jobs?.waiting)} waiting`);
  parts.push(Number.isFinite(successRate) ? `${formatPercent(successRate)} run success` : "No finished runs");
  return parts.join(", ");
}

// runsActiveDetail summarises active and waiting jobs for the Overview Runs stat tile.
export function runsActiveDetail(jobs: JobCounts | undefined = {}): string {
  const base = `${formatCount(jobs?.active)} jobs active`;
  return (jobs?.waiting || 0) > 0 ? `${base}, ${formatCount(jobs?.waiting)} waiting` : base;
}

export function unreportedNote(count: number | undefined, unit = "run"): string {
  if (!(count && count > 0)) return "";
  return `${plural(count, unit)} unreported`;
}

// monthLabel formats a UTC YYYY-MM string as "Nov 2026".
export function monthLabel(month: string | undefined): string {
  if (!month) return "This month";
  const date = new Date(`${month}-01T00:00:00Z`);
  return Number.isNaN(date.getTime()) ? month : date.toLocaleDateString("en", { month: "short", year: "numeric", timeZone: "UTC" });
}

// modelLabel names a model, or "<Harness> default" when the agent uses the
// harness's default model.
export function modelLabel(entry: { model?: string; harness?: string } | undefined): string {
  return entry?.model || `${harnessLabel(entry?.harness || "")} default`;
}

export function spendShare(part: number | undefined, total: number): number {
  return total > 0 && typeof part === "number" && Number.isFinite(part) ? part / total : NaN;
}

export function sortBySpend<Row extends { name?: string } & Spend>(rows: Row[] = []): Row[] {
  return [...rows].sort((a, b) => (b.costUsd || 0) - (a.costUsd || 0) || (b.tokens || 0) - (a.tokens || 0) || (a.name || "").localeCompare(b.name || ""));
}

export function dailyTouchTrend(daily: { merged?: number; touches?: number }[] = []): number[] {
  return daily.map(day => ((day.merged || 0) > 0 ? (day.touches || 0) / (day.merged as number) : 0));
}

// availableRepos is the repositories the filter offers: every one the API
// lists, and the one selected even if the range holds nothing for it.
export function availableRepos(stats: Pick<StatsView, "repositories"> | null | undefined, selectedRepo = ""): string[] {
  const names = new Set(stats?.repositories ?? []);
  if (selectedRepo) names.add(selectedRepo);
  return [...names].filter(Boolean).sort((a, b) => a.localeCompare(b));
}

// niceMax rounds a chart's top up to 1, 2 or 5 times a power of ten, so the
// gridlines land on round numbers.
export function niceMax(value: number): number {
  if (!(value > 0)) return 1;
  const power = 10 ** Math.floor(Math.log10(value));
  for (const step of [1, 2, 5, 10]) {
    const candidate = Math.round(step * power * 1e6) / 1e6;
    if (candidate >= value) return candidate;
  }
  return Math.round(10 * power * 1e6) / 1e6;
}

export const outcomes = [
  ["succeeded", "Succeeded"],
  ["failed", "Failed"],
  ["cancelled", "Cancelled"],
] as const;

export function runsOn(day: Pick<StatsDay, "succeeded" | "failed" | "cancelled">): number {
  return outcomes.reduce((total, [key]) => total + (day[key] || 0), 0);
}

// The day as a reader says it, in UTC like the API: "Nov 18".
export function dayLabel(day: string): string {
  const date = new Date(`${day}T00:00:00Z`);
  return Number.isNaN(date.getTime()) ? day : date.toLocaleDateString("en", { month: "short", day: "numeric", timeZone: "UTC" });
}

// The share of a group's finished jobs that ended done.
export function doneRate(group: { jobs?: { done?: number; failed?: number } } | undefined): number {
  const jobs = group?.jobs || {};
  const done = jobs.done || 0;
  const finished = done + (jobs.failed || 0);
  return finished ? done / finished : NaN;
}

// sparkPoints places a series in a width by height box for a sparkline: the
// first value at the left edge, the last at the right, the top at the largest.
export function sparkPoints(values: number[], width: number, height: number): [number, number][] {
  if (values.length < 2) return [];
  const top = Math.max(...values) || 1;
  return values.map((value, index) => [
    Math.round((index / (values.length - 1)) * width * 100) / 100,
    Math.round((height - (value / top) * height) * 100) / 100,
  ]);
}

// A ratio such as touches per pull request: 0, 1.5, 12.
export function formatRatio(value: Figure): string {
  if (typeof value !== "number" || !Number.isFinite(value)) return "None yet";
  return value >= 10 || Number.isInteger(value) ? String(Math.round(value)) : value.toFixed(1);
}

export function plural(count: number, one: string, many = `${one}s`): string {
  return `${formatCount(count)} ${count === 1 ? one : many}`;
}

// The kinds of human touch, in the order the dashboard names them.
export function touchParts(touches: { replies?: number; reruns?: number; reviews?: number } | undefined): string {
  return [
    plural(touches?.replies || 0, "reply", "replies"),
    plural(touches?.reruns || 0, "rerun"),
    plural(touches?.reviews || 0, "review"),
  ].join(", ");
}

// autoMergeRate returns the share of merge-gate evaluated jobs that
// auto-merged with zero human reviews, or NaN when none were evaluated.
export function autoMergeRate(mergeGate: { evaluated?: number; autoMerged?: number } | null | undefined): number {
  const evaluated = mergeGate?.evaluated || 0;
  return evaluated > 0 ? (mergeGate?.autoMerged || 0) / evaluated : NaN;
}

// mergeGateRiskParts summarises evaluated jobs by risk level.
export function mergeGateRiskParts(mergeGate: { evaluated?: number; lowRisk?: number; mediumRisk?: number; highRisk?: number } | null | undefined): string {
  if (!mergeGate || !((mergeGate.evaluated || 0) > 0)) return "";
  return [
    `${formatCount(mergeGate.lowRisk || 0)} low`,
    `${formatCount(mergeGate.mediumRisk || 0)} medium`,
    `${formatCount(mergeGate.highRisk || 0)} high risk`,
  ].join(", ");
}

// A step series: its key in a day's counts, its legend label, its color and
// the step names it adds up.
export type StepSeries = { key: string; label: string; color: string; names: string[] };

// The steps a factory's pipelines name. Each keeps its shade whatever the
// range, so a step never changes shade when another is run more. A step is not
// a state, so the shades are neutral steps of ink, never andon hues.
const knownSteps = ["implement", "review", "revise", "publish"];
const stepColors = ["var(--color-text-primary)", "var(--color-text-secondary)", "var(--color-border-control)", "var(--color-border-strong)"];
const otherStep = { key: "step:other", label: "Other", color: "var(--color-text-tertiary)" };

// stepSeries gives each step that ran a series for the steps chart. The known
// steps keep their own color; other steps take the free colors, most run
// first, and any left over fold into Other. steps is most run first.
export function stepSeries(steps: string[]): StepSeries[] {
  const series: (StepSeries & { order: number })[] = [];
  const free = stepColors.filter((_, index) => !steps.includes(knownSteps[index]));
  const folded: string[] = [];
  for (const name of steps) {
    const known = knownSteps.indexOf(name);
    if (known >= 0) series.push({ key: `step:${name}`, label: label(name), color: stepColors[known], names: [name], order: known });
    else if (free.length) series.push({ key: `step:${name}`, label: label(name), color: free.shift() as string, names: [name], order: stepColors.length + series.length });
    else folded.push(name);
  }
  series.sort((a, b) => a.order - b.order);
  const shown = series.map(({ order: _order, ...rest }) => rest);
  return folded.length ? [...shown, { ...otherStep, names: folded }] : shown;
}

function label(name: string): string {
  return name ? name[0].toUpperCase() + name.slice(1) : name;
}

// stepDays turns each day's step counts into the keys of stepSeries.
export function stepDays(daily: Pick<StatsDay, "day" | "steps">[], series: StepSeries[]): ({ day: string } & Record<string, number | string>)[] {
  return daily.map(day => {
    const counts: { day: string } & Record<string, number | string> = { day: day.day };
    for (const { key, names } of series) counts[key] = names.reduce((sum, name) => sum + (day.steps?.[name] || 0), 0);
    return counts;
  });
}

// linePoints places a daily series on a 0 to 100 box for a line chart. Each
// day sits at the middle of its column, so the line meets the hover columns.
export function linePoints(values: (number | undefined)[], top: number): [number, number][] {
  const most = top > 0 ? top : 1;
  return values.map((value, index) => [
    Math.round(((index + 0.5) / values.length) * 10000) / 100,
    Math.round((100 - ((value || 0) / most) * 100) * 100) / 100,
  ]);
}

// emptyNote is the one sentence every chart and table on the dashboard shows
// when its range holds nothing: what is missing, and for which range.
export function emptyNote(subject: string, { days, repo = "" }: { days?: number; repo?: string } = {}): string {
  return `No ${subject}${repo ? ` for ${repo}` : ""} in the last ${days} days`;
}

// detailParts joins the facts under a figure into one line, without empty ones.
export function detailParts(...parts: (string | false | null | undefined)[]): string {
  return parts.filter(Boolean).join(", ");
}
