// What the Insights page shows, worked out from GetStats for a range and for
// twice the range.
import { harnessLabel } from "../agents";
import { agreementOf, formatCount, formatMedianCost, formatMillis, formatPercent, formatSpend, formatTokens, formatUSD, modelLabel, plural, type AgreementFigures, type ModelStats, type StatsView } from "../stats";

// In days.
export const ranges = [7, 30, 90] as const;
export type Range = (typeof ranges)[number];
export const firstRange: Range = 30;

// GetStats looks back 90 days at most (maxStatsDays in internal/controlplane).
const furthestBack = 90;

// widerDays is twice the range, or undefined when that reaches further back
// than GetStats.
export function widerDays(days: number): number | undefined {
  return days * 2 <= furthestBack ? days * 2 : undefined;
}

// Tallies subtract, so the days before a range are its wider range less the
// range.
type Tally = {
  // The jobs started in the window that ended so.
  jobsDone: number;
  jobsFailed: number;
  // The runs that ended in the window.
  runsSucceeded: number;
  runsFailed: number;
  // The pull requests merged in the window, and those of them a person
  // reviewed.
  merged: number;
  reviewed: number;
  costUsd: number;
};

function tally(stats: StatsView): Tally {
  return {
    jobsDone: stats.jobs?.done ?? 0,
    jobsFailed: stats.jobs?.failed ?? 0,
    runsSucceeded: stats.runs?.succeeded ?? 0,
    runsFailed: stats.runs?.failed ?? 0,
    merged: stats.cycle?.merged ?? 0,
    reviewed: stats.cycle?.reviewed ?? 0,
    costUsd: stats.costUsd,
  };
}

// Spend is rounded to a millionth of a dollar, so two sums of the same runs
// leave no float dust behind.
function less(wider: Tally, range: Tally): Tally {
  const before = { ...wider };
  for (const key of Object.keys(before) as (keyof Tally)[]) before[key] = Math.max(0, Math.round((wider[key] - range[key]) * 1e6) / 1e6);
  return before;
}

const share = (part: number, whole: number) => (whole > 0 ? part / whole : NaN);

// A figure moves by a share of itself when it is a count or a spend, and by
// points when it is a share.
type Kind = "count" | "share" | "spend";

const formats: Record<Kind, (value: number) => string> = { count: formatCount, share: formatPercent, spend: formatUSD };

// A figure's number is NaN when there is nothing to count.
type FigureSpec = {
  label: string;
  title: string;
  kind: Kind;
  of: (tally: Tally) => number;
  value?: (stats: StatsView) => string;
  basis: (tally: Tally, stats: StatsView) => string;
};

const figureSpecs: FigureSpec[] = [
  {
    label: "Jobs finished",
    title: "Jobs started in the range that ended done or failed",
    kind: "count",
    of: t => t.jobsDone + t.jobsFailed,
    basis: t => `${formatCount(t.jobsDone)} done, ${formatCount(t.jobsFailed)} failed`,
  },
  {
    label: "Success rate",
    title: "Runs that succeeded, out of those that succeeded or failed",
    kind: "share",
    of: t => share(t.runsSucceeded, t.runsSucceeded + t.runsFailed),
    basis: t => (t.runsSucceeded + t.runsFailed ? `${formatCount(t.runsSucceeded)} of ${plural(t.runsSucceeded + t.runsFailed, "run")}` : "No finished runs"),
  },
  {
    label: "Merged without a person",
    title: "Merged pull requests that no person reviewed",
    kind: "share",
    of: t => share(t.merged - t.reviewed, t.merged),
    basis: t => (t.merged ? `${formatCount(t.merged - t.reviewed)} of ${plural(t.merged, "merged PR")}` : "No merged PRs"),
  },
  {
    label: "Spend",
    title: "What the runs that ended cost, as their harnesses reported it",
    kind: "spend",
    of: t => (t.costUsd > 0 ? t.costUsd : NaN),
    value: stats => formatSpend(stats),
    basis: (t, stats) => {
      if (stats.costPerMergedPr !== undefined) return `${formatUSD(stats.costPerMergedPr)} per merged PR`;
      if (!(stats.costUsd > 0) && stats.tokens > 0) return `${formatTokens(stats.tokens)} tokens`;
      return t.merged ? "No cost reported" : "No merged PRs";
    },
  },
];

// When only one side has a number, change says what the other had.
function change(kind: Kind, now: number, before: number, days: number): string {
  const since = `the ${days} days before`;
  const has = (value: number) => Number.isFinite(value) && (kind === "share" || value > 0);
  if (!has(before)) return `None in ${since}`;
  if (!Number.isFinite(now)) return `${formats[kind](before)} in ${since}`;
  const step = kind === "share" ? Math.round((now - before) * 100) : Math.round(((now - before) / before) * 100);
  if (step === 0) return `Same as ${since}`;
  const size = Math.abs(step);
  const unit = kind === "share" ? ` ${size === 1 ? "point" : "points"}` : "%";
  return `${step > 0 ? "+" : "−"}${size}${unit} on ${since}`;
}

// change is there once the days before the range are known.
type Figure = { label: string; title: string; value: string; basis: string; change?: string };

// The days before the range are "none" when twice the range is further back
// than GetStats looks, or the wider range failed to load.
type Comparison = "pending" | "known" | "none";

export type ChartDay = { day: string; succeeded: number; failed: number; today: boolean };

export type ModelRow = {
  key: string;
  harness: string;
  harnessName: string;
  model: string;
  successRate: number;
  successTitle: string;
  costPerRun: string;
  stepTime: string;
};

// autoMerge is undefined for someone who may not see the project's settings.
export type AgreementRow = AgreementFigures & { project: string; autoMerge?: boolean };

// agreementRows has a row for each project with jobs in the range, by name.
// settings are the projects' own, which only an admin may read.
export function agreementRows(stats: StatsView, settings: { repository: string; autoMerge: boolean }[] = []): AgreementRow[] {
  const autoMerge = new Map(settings.map(project => [project.repository.toLowerCase(), project.autoMerge]));
  return stats.byRepository
    .map(group => ({ ...agreementOf(group.agreement), project: group.name, autoMerge: autoMerge.get(group.name.toLowerCase()) }))
    .sort((a, b) => a.project.localeCompare(b.project));
}

// "workspace" is that no job ran yet. "filtered" is that the range and project
// matched nothing.
export type Empty = "workspace" | "filtered";

export type InsightsView = {
  days: number;
  comparison: Comparison;
  figures: Figure[];
  chart: ChartDay[];
  models: ModelRow[];
  empty?: Empty;
};

function emptyOf(stats: StatsView): Empty | undefined {
  const active = (stats.jobs?.total ?? 0) + (stats.runs?.total ?? 0) + (stats.pullRequests?.opened ?? 0) + (stats.pullRequests?.merged ?? 0) > 0;
  if (active) return undefined;
  const history = Boolean(stats.repository) || stats.repositories.length > 0 || (stats.monthSpend?.runs ?? 0) > 0;
  return history ? "filtered" : "workspace";
}

function modelRow(model: ModelStats): ModelRow {
  return {
    key: `${model.harness}:${model.model}`,
    harness: model.harness,
    harnessName: harnessLabel(model.harness),
    model: modelLabel(model),
    successRate: model.passRate ?? NaN,
    successTitle: `${plural(model.passed, "step")} passed, ${formatCount(model.failed)} failed`,
    costPerRun: formatMedianCost(model),
    stepTime: formatMillis(model.stepTime?.median),
  };
}

// wider is undefined while it loads and null when there is none to compare
// with. A wider range for another range or project, as the last one shown while
// the next loads, is not compared with.
export function insightsView(stats: StatsView, wider: StatsView | null | undefined): InsightsView {
  const now = tally(stats);
  const paired = wider && wider.days === stats.days * 2 && wider.repository === stats.repository;
  const before = paired ? less(tally(wider), now) : undefined;
  return {
    days: stats.days,
    comparison: wider === null ? "none" : before ? "known" : "pending",
    figures: figureSpecs.map(spec => ({
      label: spec.label,
      title: spec.title,
      value: spec.value?.(stats) ?? formats[spec.kind](spec.of(now)),
      basis: spec.basis(now, stats),
      change: before && change(spec.kind, spec.of(now), spec.of(before), stats.days),
    })),
    chart: stats.daily.map((day, index) => ({ day: day.day, succeeded: day.succeeded, failed: day.failed, today: index === stats.daily.length - 1 })),
    models: stats.models.map(modelRow),
    empty: emptyOf(stats),
  };
}

// The page holds the figures' places by these while it loads.
export const figureLabels = figureSpecs.map(spec => spec.label);

// The chosen project stays on offer even when the range holds nothing for it.
export function projects(stats: Pick<StatsView, "repositories"> | undefined, chosen: string): string[] {
  const names = new Set(stats?.repositories ?? []);
  if (chosen) names.add(chosen);
  return [...names].filter(Boolean).sort((a, b) => a.localeCompare(b));
}
