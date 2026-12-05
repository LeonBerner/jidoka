import type { ReactNode } from "react";
import { Panel } from "@/components/ui/panel";
import { Skeleton } from "@/components/ui/skeleton";
import { cn } from "@/lib/utils";
import { emptyNote } from "../dashboard";

type ChartFrameProps = {
  id: string;
  title: string;
  actions?: ReactNode;
  note?: ReactNode;
  legend?: ReactNode;
  days?: number;
  repo?: string;
  // What the frame counts, such as "runs". It shows the empty note when set.
  empty?: string | false;
  loading?: boolean;
  kind?: "plot" | "table";
  className?: string;
  children?: ReactNode;
};

// plotHeight is the height every daily chart draws in, so a chart, its
// skeleton and its empty state hold the same box and nothing jumps.
export const plotHeight = "h-48";

// ChartFrame is what every chart and table on the dashboard sits in: its title,
// a note, and one of three bodies. Loading draws a skeleton in the shape of
// the body; empty, given what the frame counts ("runs"), says the one
// sentence every frame says when its range holds nothing. kind says which
// shape: a daily plot, or a table of rows.
export function ChartFrame({ id, title, actions, note, legend, days, repo, empty, loading, kind = "plot", className, children }: ChartFrameProps) {
  const body = loading
    ? <FrameSkeleton kind={kind} />
    : empty
      ? <p data-chart-empty className={cn("flex items-center justify-center px-4 text-center text-sm text-text-secondary", kind === "plot" ? plotHeight : "h-(--size-row-touch)")}>{emptyNote(empty, { days, repo })}</p>
      : children;
  return <Panel title={title} titleId={id} actions={actions} aria-busy={loading || undefined} data-chart={id} className={cn("flex flex-col", className)}>
    {/* A plot always keeps its note row, so two plots side by side start level. */}
    {(kind === "plot" || note || legend) && <div className="flex min-h-5 flex-wrap items-baseline justify-between gap-x-4 gap-y-1 px-4 pt-3">
      {note && !loading && !empty && <p className="text-sm text-text-secondary">{note}</p>}
      {legend && !loading && !empty && legend}
    </div>}
    <div className={cn("min-w-0", kind === "plot" && "px-4 pt-3 pb-4")}>{body}</div>
  </Panel>;
}

// FrameSkeleton holds a body's place while it loads. A plot is an axis and a
// row of columns; a table is a few rows. Neither shimmers.
function FrameSkeleton({ kind }: { kind: "plot" | "table" }) {
  if (kind === "table") {
    return <div aria-hidden="true" className="flex flex-col gap-2 p-4">
      {[0, 1, 2].map(row => <Skeleton key={row} shape="text" className={row % 2 ? "w-4/5" : "w-full"} />)}
    </div>;
  }
  return <div aria-hidden="true" className={cn("flex items-end gap-2 border-b border-border-strong", plotHeight)}>
    {[5, 8, 6, 10, 7, 9, 5, 8, 11, 7, 9, 6].map((tenths, index) => <Skeleton key={index} className="w-auto flex-1 rounded-b-none" style={{ height: `${tenths * 8}%` }} />)}
  </div>;
}

// Swatch is a series' mark in a legend or a tooltip. The words beside it name
// the series, so the colour is never the only key.
export function Swatch({ color }: { color: string }) {
  return <span aria-hidden="true" className="inline-block size-2 shrink-0 rounded-inner" style={{ background: color }} />;
}

// ChartLegend names each series of a chart beside its swatch. One series needs no key.
export function ChartLegend({ series }: { series: { key: string; label: string; color: string }[] }) {
  if (series.length < 2) return null;
  return <ul className="m-0 flex list-none flex-wrap gap-x-4 gap-y-1 p-0 text-xs text-text-secondary">
    {series.map(({ key, label, color }) => <li key={key} className="inline-flex items-center gap-2"><Swatch color={color} />{label}</li>)}
  </ul>;
}
