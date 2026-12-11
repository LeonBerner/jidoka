import { useState, type KeyboardEvent } from "react";
import { Panel } from "@/components/ui/panel";
import { Skeleton } from "@/components/ui/skeleton";
import { cn, focusRing } from "@/lib/utils";
import { formatCount } from "../stats";
import type { ChartDay } from "./insights";

const title = "Runs per day";

// A run's outcome is a state, so a failed run takes the stopped solid. One that
// succeeded is ink: the line is calm until something stops. Today is in full ink.
const series = [
  { key: "succeeded", label: "Succeeded", swatch: "bg-border-control" },
  { key: "failed", label: "Failed", swatch: "bg-(--status-stopped)" },
] as const;

// ticks are the chart's rules, from 0 to a round top above the busiest day, a
// round step apart and never between whole runs.
function ticks(most: number): number[] {
  const rough = Math.max(most / 4, 1);
  const power = 10 ** Math.floor(Math.log10(rough));
  const step = [1, 2, 5, 10].map(times => times * power).find(candidate => candidate >= rough) ?? 10 * power;
  const top = Math.max(step, Math.ceil(most / step) * step);
  return Array.from({ length: top / step + 1 }, (_, index) => index * step);
}

// The day as a reader says it, in UTC like the API: "Nov 18".
function dayLabel(day: string): string {
  const date = new Date(`${day}T00:00:00Z`);
  return Number.isNaN(date.getTime()) ? day : date.toLocaleDateString("en", { month: "short", day: "numeric", timeZone: "UTC" });
}

const describe = (day: ChartDay) => `${day.today ? "Today" : dayLabel(day.day)}: ${formatCount(day.succeeded)} succeeded, ${formatCount(day.failed)} failed`;

// labelEvery spaces the dates under the plot: about seven, counted back from
// today, so today always has its label. A phone shows every other one.
const labelEvery = (count: number) => Math.max(1, Math.ceil(count / 7));

// RunsChart is the runs that ended each day of the range, a column a day with
// its failures at the foot in the stopped colour. It is 320px tall and as wide
// as its panel. The plot is one stop in the tab order: the arrow keys, Home and
// End move between days, and Escape puts the reading away.
export function RunsChart({ days, loading, empty }: { days: ChartDay[]; loading: boolean; empty?: string }) {
  return <Panel title={title} titleId="runs-chart" data-chart="runs" aria-busy={loading || undefined}
    actions={!loading && !empty && <ul className="m-0 flex list-none gap-4 p-0 text-xs text-text-secondary">
      {series.map(({ key, label, swatch }) => <li key={key} className="inline-flex items-center gap-2"><span aria-hidden="true" className={cn("size-2 rounded-inner", swatch)} />{label}</li>)}
    </ul>}>
    <div className="p-4">
      {loading
        ? <div aria-hidden="true" className="flex h-80 items-end gap-1 border-b border-border-strong">
          {[5, 7, 6, 9, 8, 4, 3, 8, 9, 7, 10, 9].map((tenths, index) => <Skeleton key={index} className="w-auto flex-1 rounded-b-none" style={{ height: `${tenths * 9}%` }} />)}
        </div>
        : empty
          ? <p data-chart-empty className="flex h-80 items-center justify-center text-center text-sm text-text-secondary">{empty}</p>
          : <Plot days={days} />}
    </div>
  </Panel>;
}

function Plot({ days }: { days: ChartDay[] }) {
  const [active, setActive] = useState(-1);
  const rules = ticks(Math.max(0, ...days.map(day => day.succeeded + day.failed)));
  const top = rules[rules.length - 1];
  const last = days.length - 1;
  const every = labelEvery(days.length);
  const shown = days[active];
  const height = (count: number) => `${(count / top) * 100}%`;

  function onKeyDown(event: KeyboardEvent) {
    const moves: Record<string, number> = { ArrowLeft: active - 1, ArrowRight: active + 1, Home: 0, End: last };
    if (event.key === "Escape" && active >= 0) {
      event.preventDefault();
      setActive(-1);
      return;
    }
    if (!(event.key in moves)) return;
    event.preventDefault();
    setActive(Math.min(Math.max(active < 0 ? last : moves[event.key], 0), last));
  }

  return <div className="grid h-80 grid-cols-[auto_minmax(0,1fr)] grid-rows-[minmax(0,1fr)_auto] gap-x-2 gap-y-2">
    <div aria-hidden="true" className="relative text-right font-mono text-xs text-text-tertiary tabular-nums">
      <span className="invisible">{formatCount(top)}</span>
      {rules.map(rule => <span key={rule} data-tick className="absolute right-0 translate-y-1/2" style={{ bottom: height(rule) }}>{formatCount(rule)}</span>)}
    </div>
    <div
      role="group"
      tabIndex={0}
      aria-label={`${title}, ${days.length} days. Use the arrow keys to read each day.`}
      onKeyDown={onKeyDown}
      onBlur={() => setActive(-1)}
      onMouseLeave={() => setActive(-1)}
      className={cn("relative min-w-0 rounded-inner", focusRing)}
    >
      <div aria-hidden="true" className="pointer-events-none absolute inset-0">
        {rules.map(rule => <span key={rule} className={cn("absolute inset-x-0 border-t", rule ? "border-border-subtle" : "border-border-strong")} style={{ bottom: height(rule) }} />)}
      </div>
      <div aria-hidden="true" className="relative flex h-full items-stretch">
        {days.map((day, index) => <div key={day.day} data-day={day.day} data-today={day.today || undefined} data-active={index === active || undefined}
          onMouseEnter={() => setActive(index)}
          className="flex min-w-0 flex-1 flex-col justify-end rounded-inner data-active:bg-background-hover">
          <div className="mx-auto flex min-h-0 w-3/4 max-w-10 flex-col gap-px" style={{ height: height(day.succeeded + day.failed) }}>
            {day.succeeded > 0 && <span data-segment="succeeded" className={cn("min-h-px basis-0 rounded-t-inner", day.today ? "bg-text-primary" : "bg-border-control")} style={{ flexGrow: day.succeeded }} />}
            {day.failed > 0 && <span data-segment="failed" className={cn("min-h-px basis-0 bg-(--status-stopped)", !day.succeeded && "rounded-t-inner")} style={{ flexGrow: day.failed }} />}
          </div>
        </div>)}
      </div>
      {shown && <Reading day={shown} index={active} count={days.length} />}
      <p role="status" className="sr-only">{shown ? describe(shown) : ""}</p>
    </div>
    <div aria-hidden="true" data-chart-dates className="col-start-2 flex h-4 font-mono text-xs whitespace-nowrap text-text-tertiary">
      {days.map((day, index) => {
        const step = (last - index) / every;
        const labelled = Number.isInteger(step);
        // A label centres on its day. Below a desk's width a day can be narrower
        // than its label, so the first and last keep inside the plot's edges.
        const place = index === last ? "max-lg:right-0 lg:left-1/2 lg:-translate-x-1/2" : index === 0 ? "max-lg:left-0 lg:left-1/2 lg:-translate-x-1/2" : "left-1/2 -translate-x-1/2";
        return <span key={day.day} className="relative min-w-0 flex-1">
          {labelled && <span className={cn("absolute top-0", place, day.today && "text-text-primary", step % 2 === 1 && "max-sm:hidden")}>{day.today ? "Today" : dayLabel(day.day)}</span>}
        </span>;
      })}
    </div>
  </div>;
}

// Reading is the day under the pointer or the keyboard: its date and its runs.
// It leans away from the plot's edges so it stays inside.
function Reading({ day, index, count }: { day: ChartDay; index: number; count: number }) {
  const centre = ((index + 0.5) / count) * 100;
  const lean = centre < 30 ? "translate-x-0" : centre > 70 ? "-translate-x-full" : "-translate-x-1/2";
  return <div aria-hidden="true" data-chart-reading style={{ left: `${centre}%` }} className={cn(
    "pointer-events-none absolute top-1 z-10 flex min-w-36 flex-col gap-1 rounded-element border border-border-subtle bg-background-overlay px-3 py-2 text-xs shadow-(--shadow-med)",
    lean,
  )}>
    <span className="font-medium text-text-primary">{day.today ? `Today, ${dayLabel(day.day)}` : dayLabel(day.day)}</span>
    {series.map(({ key, label, swatch }) => <span key={key} className="flex items-center gap-2 text-text-secondary">
      <span aria-hidden="true" className={cn("size-2 shrink-0 rounded-inner", swatch)} />{label}
      <span className="ml-auto font-medium text-text-primary tabular-nums">{formatCount(day[key])}</span>
    </span>)}
  </div>;
}
