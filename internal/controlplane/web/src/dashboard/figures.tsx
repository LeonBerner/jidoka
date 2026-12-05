import type { ReactNode } from "react";
import { Code } from "@/components/ui/code";
import { Meter } from "@/components/ui/meter";
import { Skeleton } from "@/components/ui/skeleton";
import { Stat, StatGrid } from "@/components/ui/stat";
import { harnessLabel } from "../agents.js";
import { HarnessMark } from "../harness-mark.jsx";
import { formatPercent, formatSpend, modelLabel, sparkPoints, unreportedNote, type ModelStats } from "../dashboard";

// Sparkline is a figure's last days as one quiet neutral line under its words.
// The exact numbers live in the charts and the daily table, so it is hidden
// from assistive tech.
export function Sparkline({ values }: { values: number[] }) {
  const points = sparkPoints(values, 100, 24);
  if (!points.length) return null;
  return <svg data-sparkline viewBox="0 0 100 24" preserveAspectRatio="none" aria-hidden="true" className="block h-6 w-full overflow-visible">
    <polyline points={points.map(([x, y]) => `${x},${y}`).join(" ")} fill="none" strokeWidth="1.5" strokeLinejoin="round" strokeLinecap="round" vectorEffect="non-scaling-stroke" className="stroke-text-tertiary" />
  </svg>;
}

// Rate is a share as a Meter, or "None yet" when there is nothing to divide.
export function Rate({ rate, title }: { rate: number | undefined; title?: string }) {
  if (typeof rate !== "number" || !Number.isFinite(rate)) return <span className="text-text-tertiary">None yet</span>;
  return <Meter value={rate} label={formatPercent(rate)} title={title} />;
}

// ModelName is a model as the logs name it, in mono, under its harness's mark.
export function ModelName({ entry }: { entry: Pick<ModelStats, "harness" | "model"> }) {
  return <span className="inline-flex min-w-0 items-center gap-2">
    <HarnessMark harness={entry.harness} className="size-(--size-icon-sm) shrink-0 text-text-primary" />
    <span className="flex min-w-0 flex-col">
      <Code className="bg-transparent px-0 font-medium whitespace-nowrap">{modelLabel(entry)}</Code>
      <span className="text-xs font-normal text-text-tertiary">{harnessLabel(entry.harness)}</span>
    </span>
  </span>;
}

// SpendCell is spend that never says $0.00 for a harness that does not report
// cost, with how many runs went unreported under it.
export function SpendCell({ entry, unit = "run" }: { entry: Parameters<typeof formatSpend>[0]; unit?: string }) {
  const unknown = entry?.costUnknown || 0;
  const note = unreportedNote(unknown, unit);
  return <span className="inline-flex flex-col items-end" title={unknown > 0 ? "Includes runs from harnesses that do not report USD cost" : undefined}>
    <span>{formatSpend(entry)}</span>
    {note && <span className="text-xs text-text-tertiary">{note}</span>}
  </span>;
}

// StatFigure is one figure of a StatRow. A figure with only a label is a
// placeholder for one that has not loaded.
export type StatFigure = { label: string; value?: ReactNode; detail?: ReactNode; title?: string; trend?: ReactNode };

// StatRow is a tab's leading figures. While they load, each keeps its label
// and holds its number's place, so the row does not move when they arrive.
export function StatRow({ label, loading, stats }: { label: string; loading: boolean; stats: StatFigure[] }) {
  return <StatGrid label={label}>
    {stats.map(stat => loading
      ? <Stat key={stat.label} label={stat.label} value={<Skeleton className="h-(--text-xl--line-height) w-16" />} detail={<Skeleton className="h-(--text-xs--line-height) w-3/4" />} />
      : <Stat key={stat.label} {...stat} />)}
  </StatGrid>;
}
