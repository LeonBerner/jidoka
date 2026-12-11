// How the web app writes the figures InsightsService.GetStats reports: the
// reply in plain numbers, and the formats for counts, shares, durations, tokens
// and spend that Insights, Home and the job page share.
import { isMessage } from "@bufbuild/protobuf";
import { DurationSchema, type Duration } from "@bufbuild/protobuf/wkt";
import type { GetStatsResponse } from "@/gen/jidoka/v1/insights_pb";
import { durationMillis } from "@/lib/timestamp";
import { harnessLabel } from "./agents";
import { formatDuration } from "./jobs";

// Plain is a generated message as a screen reads it: int64 counts are numbers,
// durations are milliseconds, and the generated bookkeeping is gone.
type Plain<T> = T extends bigint ? number
  : T extends Duration ? number
  : T extends readonly (infer Item)[] ? Plain<Item>[]
  : T extends object ? { [Key in keyof T as Key extends `$${string}` ? never : Key]: Plain<T[Key]> }
  : T;

// StatsView is a GetStatsResponse with its int64 token counts as numbers and
// its Durations as milliseconds. A token count stays far below 2^53, so the
// conversion loses nothing.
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

// statsView is the one place a screen meets bigint and Duration: it turns a
// GetStatsResponse into the StatsView its figures read.
export function statsView(stats: GetStatsResponse): StatsView {
  return plain(stats) as StatsView;
}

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

export function plural(count: number, one: string, many = `${one}s`): string {
  return `${formatCount(count)} ${count === 1 ? one : many}`;
}

// A compact token count: 950, 12.3k, 4.1M.
export function formatTokens(value: number | undefined): string {
  const count = value || 0;
  if (count < 1000) return String(count);
  if (count < 1_000_000) return `${(count / 1000).toFixed(count < 10_000 ? 1 : 0)}k`;
  return `${(count / 1_000_000).toFixed(1)}M`;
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

// Spend is what formatSpend reads: a day, a group, a model or the range.
export type Spend = { costUsd?: number; hasCost?: boolean; costUnknown?: number; tokens?: number };

// formatSpend displays reported USD spend while never presenting unmetered or
// unknown-cost runs as $0.00.
export function formatSpend({ costUsd = 0, hasCost = false, costUnknown: unknown = 0, tokens = 0 }: Spend = {}): string {
  const reported = hasCost || costUsd > 0;
  if (reported && costUsd > 0) return `${formatUSD(costUsd)}${unknown > 0 ? "+" : ""}`;
  if (reported && !unknown) return "$0.00";
  if (unknown > 0 || tokens > 0) return "Not reported";
  return "None yet";
}

// formatMedianCost displays a median cost, or "Not reported" when a harness
// does not report USD cost.
export function formatMedianCost({ medianCostUsd, hasCost = false, costUnknown: unknown = 0 }: { medianCostUsd?: number; hasCost?: boolean; costUnknown?: number } = {}): string {
  if (typeof medianCostUsd === "number" && Number.isFinite(medianCostUsd) && (hasCost || medianCostUsd > 0)) {
    return `${formatUSD(medianCostUsd)}${unknown > 0 ? "+" : ""}`;
  }
  if (unknown > 0) return "Not reported";
  return "None yet";
}

// handsFreeMerges is the share and count of merged pull requests that landed
// without a person's review.
export function handsFreeMerges(cycle: { merged?: number; reviewed?: number } | undefined = {}): { merged: number; auto: number; rate: number } {
  const merged = cycle?.merged || 0;
  const reviewed = Math.min(Math.max(cycle?.reviewed || 0, 0), merged);
  const auto = merged - reviewed;
  return { merged, auto, rate: merged > 0 ? auto / merged : NaN };
}

// The share of a group's finished jobs that ended done.
export function doneRate(group: { jobs?: { done?: number; failed?: number } } | undefined): number {
  const jobs = group?.jobs || {};
  const done = jobs.done || 0;
  const finished = done + (jobs.failed || 0);
  return finished ? done / finished : NaN;
}

// modelLabel names a model, or "<Harness> default" when the agent uses the
// harness's default model.
export function modelLabel(entry: { model?: string; harness?: string } | undefined): string {
  return entry?.model || `${harnessLabel(entry?.harness || "")} default`;
}
