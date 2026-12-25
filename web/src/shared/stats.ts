import { isMessage } from "@bufbuild/protobuf";
import { DurationSchema, type Duration } from "@bufbuild/protobuf/wkt";
import type { GetStatsResponse } from "@/gen/jidoka/v1/insights_pb";
import { durationMillis } from "./timestamp";
import { formatDuration } from "./jobs";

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

export function statsView(stats: GetStatsResponse): StatsView {
  return plain(stats) as StatsView;
}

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

export function formatTokens(value: number | undefined): string {
  const count = value || 0;
  if (count < 1000) return String(count);
  if (count < 1_000_000) return `${(count / 1000).toFixed(count < 10_000 ? 1 : 0)}k`;
  return `${(count / 1_000_000).toFixed(1)}M`;
}

export function formatUSD(value: Figure): string {
  if (typeof value !== "number" || !Number.isFinite(value)) return "None yet";
  if (value >= 1000) {
    return `$${new Intl.NumberFormat("en", { minimumFractionDigits: 2, maximumFractionDigits: 2 }).format(value)}`;
  }
  if (value > 0 && value < 0.01) return `$${value.toFixed(3)}`;
  return `$${value.toFixed(2)}`;
}

export type Spend = { costUsd?: number; hasCost?: boolean; costUnknown?: number; tokens?: number };

export function formatSpend({ costUsd = 0, hasCost = false, costUnknown: unknown = 0, tokens = 0 }: Spend = {}): string {
  const reported = hasCost || costUsd > 0;
  if (reported && costUsd > 0) return `${formatUSD(costUsd)}${unknown > 0 ? "+" : ""}`;
  if (reported && !unknown) return "$0.00";
  if (unknown > 0 || tokens > 0) return "Not reported";
  return "None yet";
}

// rate is NaN until a person answered a verdict.
export type AgreementFigures = { agreed: number; tooLoose: number; tooStrict: number; verdicts: number; rate: number };

export function agreementOf(counted: { agreed?: number; tooLoose?: number; tooStrict?: number } | undefined): AgreementFigures {
  const { agreed = 0, tooLoose = 0, tooStrict = 0 } = counted ?? {};
  const verdicts = agreed + tooLoose + tooStrict;
  return { agreed, tooLoose, tooStrict, verdicts, rate: verdicts ? agreed / verdicts : NaN };
}

export function verdictsLine({ agreed, verdicts }: AgreementFigures): string {
  return `${formatCount(agreed)} of ${plural(verdicts, "verdict")}`;
}
