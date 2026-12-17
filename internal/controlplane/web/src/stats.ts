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

// A token count stays far below 2^53, so turning int64 counts into numbers loses
// nothing.
export type StatsView = Plain<GetStatsResponse>;

export type StatsDay = StatsView["daily"][number];

export type StatsGroup = StatsView["byPipeline"][number];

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

// statsView is the one place a screen meets bigint and Duration.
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

export const contextTitle = "What Jidoka gives each agent before its task: its instructions with the factory’s rules and skills index, the router skill, and the repository’s CLAUDE.md and AGENTS.md. Estimated at 4 bytes a token.";

// Such as $0.004, $0.42, $12.50 and $1,234.50.
export function formatUSD(value: Figure): string {
  if (typeof value !== "number" || !Number.isFinite(value)) return "None yet";
  if (value >= 1000) {
    return `$${new Intl.NumberFormat("en", { minimumFractionDigits: 2, maximumFractionDigits: 2 }).format(value)}`;
  }
  if (value > 0 && value < 0.01) return `$${value.toFixed(3)}`;
  return `$${value.toFixed(2)}`;
}

export type Spend = { costUsd?: number; hasCost?: boolean; costUnknown?: number; tokens?: number };

// Runs that are unmetered or whose cost is unknown are never presented as $0.00.
export function formatSpend({ costUsd = 0, hasCost = false, costUnknown: unknown = 0, tokens = 0 }: Spend = {}): string {
  const reported = hasCost || costUsd > 0;
  if (reported && costUsd > 0) return `${formatUSD(costUsd)}${unknown > 0 ? "+" : ""}`;
  if (reported && !unknown) return "$0.00";
  if (unknown > 0 || tokens > 0) return "Not reported";
  return "None yet";
}

export function formatMedianCost({ medianCostUsd, hasCost = false, costUnknown: unknown = 0 }: { medianCostUsd?: number; hasCost?: boolean; costUnknown?: number } = {}): string {
  if (typeof medianCostUsd === "number" && Number.isFinite(medianCostUsd) && (hasCost || medianCostUsd > 0)) {
    return `${formatUSD(medianCostUsd)}${unknown > 0 ? "+" : ""}`;
  }
  if (unknown > 0) return "Not reported";
  return "None yet";
}

// auto counts the merged pull requests that landed without a person's review.
export function handsFreeMerges(cycle: { merged?: number; reviewed?: number } | undefined = {}): { merged: number; auto: number; rate: number } {
  const merged = cycle?.merged || 0;
  const reviewed = Math.min(Math.max(cycle?.reviewed || 0, 0), merged);
  const auto = merged - reviewed;
  return { merged, auto, rate: merged > 0 ? auto / merged : NaN };
}

export function doneRate(group: { jobs?: { done?: number; failed?: number } } | undefined): number {
  const jobs = group?.jobs || {};
  const done = jobs.done || 0;
  const finished = done + (jobs.failed || 0);
  return finished ? done / finished : NaN;
}

export function modelLabel(entry: { model?: string; harness?: string } | undefined): string {
  return entry?.model || `${harnessLabel(entry?.harness || "")} default`;
}

// How often the merge gate's verdict matched what a person did with the pull
// request it judged. rate is NaN until a person answered a verdict.
export type AgreementFigures = { agreed: number; tooLoose: number; tooStrict: number; verdicts: number; rate: number };

export function agreementOf(counted: { agreed?: number; tooLoose?: number; tooStrict?: number } | undefined): AgreementFigures {
  const { agreed = 0, tooLoose = 0, tooStrict = 0 } = counted ?? {};
  const verdicts = agreed + tooLoose + tooStrict;
  return { agreed, tooLoose, tooStrict, verdicts, rate: verdicts ? agreed / verdicts : NaN };
}

export function verdictsLine({ agreed, verdicts }: AgreementFigures): string {
  return `${formatCount(agreed)} of ${plural(verdicts, "verdict")}`;
}

// agreementFor is a repository's agreement. A forge takes its name in any case.
export function agreementFor(groups: StatsGroup[], repository: string): AgreementFigures {
  return agreementOf(groups.find(group => group.name.toLowerCase() === repository.toLowerCase())?.agreement);
}
