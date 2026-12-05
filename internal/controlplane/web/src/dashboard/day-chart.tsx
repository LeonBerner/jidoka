import { useState, type KeyboardEvent, type ReactNode } from "react";
import { cn, focusRing } from "@/lib/utils";
import { dayLabel, formatCount, linePoints, niceMax } from "../dashboard";
import { plotHeight, Swatch } from "./chart-frame";

// DayRow is one day of a chart: its date and a number for each series' key.
export type DayRow = { day: string } & { [key: string]: unknown };

// Series is one thing a chart draws: its key in a day, its legend label and its color.
export type Series = { key: string; label: string; color: string };

// valueOf is a day's number for a series, 0 when the day has none.
const valueOf = (day: DayRow, key: string): number => (typeof day[key] === "number" ? day[key] : 0);

type Format<Day> = (value: number, day: Day) => string;

// labelEvery spaces the dates under a plot: five at most, counted back from
// the last day, so today always has its date.
const labelEvery = (days: unknown[]) => Math.max(1, Math.ceil(days.length / 5));

export function describeDay<Day extends DayRow>(day: Day, series: Series[], formatValue: Format<Day>): string {
  return `${dayLabel(day.day)}: ${series.map(({ key, label }) => `${formatValue(valueOf(day, key), day)} ${label.toLowerCase()}`).join(", ")}`;
}

type DayChartProps<Day extends DayRow> = {
  title: string;
  days: Day[];
  series: Series[];
  top: number;
  flush?: boolean;
  column?: (day: Day) => ReactNode;
  overlay?: (active: number) => ReactNode;
  formatTick?: (tick: number) => string;
  formatValue?: Format<Day>;
  tooltipExtra?: (day: Day) => ReactNode;
};

// DayChart is what every daily chart shares: the axis, its three rules, one
// column per day, the dates and the reading for one day. The plot is one stop
// in the tab order: the arrow keys, Home and End move between days, and
// Escape puts the reading away. column draws a day inside its column;
// overlay draws over all of them.
export function DayChart<Day extends DayRow>({ title, days, series, top, flush = false, column, overlay, formatTick = formatCount, formatValue = value => formatCount(value), tooltipExtra }: DayChartProps<Day>) {
  const [active, setActive] = useState(-1);
  const shown = days[active];
  const every = labelEvery(days);
  const last = days.length - 1;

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

  return <div className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-2 gap-y-2">
    <div aria-hidden="true" className={cn("flex flex-col justify-between text-right text-xs text-text-tertiary tabular-nums [&>span]:-my-2", plotHeight)}>
      {[top, top / 2, 0].map((tick, index) => <span key={index}>{formatTick(tick)}</span>)}
    </div>
    <div
      role="group"
      tabIndex={0}
      aria-label={`${title}, ${days.length} days. Use the arrow keys to read each day.`}
      onKeyDown={onKeyDown}
      onBlur={() => setActive(-1)}
      onMouseLeave={() => setActive(-1)}
      className={cn("relative min-w-0 rounded-inner", plotHeight, focusRing)}
    >
      <div aria-hidden="true" className="pointer-events-none absolute inset-0 flex flex-col justify-between">
        <span className="border-t border-border-subtle" />
        <span className="border-t border-border-subtle" />
        <span className="border-t border-border-strong" />
      </div>
      {overlay?.(active)}
      <div aria-hidden="true" className={cn("relative flex h-full items-stretch", !flush && "gap-1")}>
        {days.map((day, index) => <div key={day.day} data-day={day.day} data-active={index === active || undefined}
          onMouseEnter={() => setActive(index)}
          className="flex min-w-0 flex-1 flex-col justify-end rounded-inner data-active:bg-background-hover">
          {column?.(day)}
        </div>)}
      </div>
      {shown && <Reading day={shown} index={active} count={days.length} series={series} formatValue={formatValue} extra={tooltipExtra?.(shown)} />}
      <p role="status" className="sr-only">{shown ? describeDay(shown, series, formatValue) : ""}</p>
    </div>
    <div aria-hidden="true" data-chart-dates className={cn("col-start-2 flex h-4 text-xs whitespace-nowrap text-text-tertiary", !flush && "gap-1")}>
      {days.map((day, index) => {
        const labelled = (last - index) % every === 0;
        // The first and last dates sit inside the plot's edges; the rest centre on their day.
        const place = index === last ? "right-0" : index === 0 ? "left-0" : "left-1/2 -translate-x-1/2";
        return <span key={day.day} className="relative min-w-0 flex-1">{labelled && <span className={cn("absolute top-0", place)}>{dayLabel(day.day)}</span>}</span>;
      })}
    </div>
  </div>;
}

// Reading is the day under the pointer or the keyboard: its date and each
// series' value. It leans away from the plot's edges so it stays inside.
function Reading<Day extends DayRow>({ day, index, count, series, formatValue, extra }: { day: Day; index: number; count: number; series: Series[]; formatValue: Format<Day>; extra: ReactNode }) {
  const centre = ((index + 0.5) / count) * 100;
  const lean = centre < 30 ? "translate-x-0" : centre > 70 ? "-translate-x-full" : "-translate-x-1/2";
  return <div aria-hidden="true" data-chart-reading style={{ left: `${centre}%` }} className={cn(
    "pointer-events-none absolute top-1 z-10 flex min-w-36 flex-col gap-1 rounded-element border border-border-subtle bg-background-overlay px-3 py-2 text-xs shadow-(--shadow-med)",
    lean,
  )}>
    <span className="font-medium text-text-primary">{dayLabel(day.day)}</span>
    {series.map(({ key, label, color }) => <span key={key} className="flex items-center gap-2 text-text-secondary">
      <Swatch color={color} />{label}
      <span className="ml-auto font-medium text-text-primary tabular-nums">{formatValue(valueOf(day, key), day)}</span>
    </span>)}
    {extra}
  </div>;
}

// ReadingLine is one more fact in a day's reading, below the series.
export function ReadingLine({ label, value }: { label: string; value: string }) {
  return <span className="flex items-center gap-2 text-text-secondary">{label}<span className="ml-auto font-medium text-text-primary tabular-nums">{value}</span></span>;
}

// ColumnChart draws one column per day, each series a stacked segment.
export function ColumnChart<Day extends DayRow>({ title, days, series, formatTick, formatValue, tooltipExtra }: Pick<DayChartProps<Day>, "title" | "days" | "series" | "formatTick" | "formatValue" | "tooltipExtra">) {
  const total = (day: Day) => series.reduce((sum, { key }) => sum + valueOf(day, key), 0);
  const top = niceMax(Math.max(0, ...days.map(total)));
  return <DayChart title={title} days={days} series={series} top={top} formatTick={formatTick} formatValue={formatValue} tooltipExtra={tooltipExtra}
    column={day => <div className="mx-auto flex w-full max-w-6 min-h-0 flex-col gap-px" style={{ height: `${(total(day) / top) * 100}%` }}>
      {[...series].reverse().map(({ key, color }) => valueOf(day, key)
        ? <span key={key} className="min-h-px basis-0 first:rounded-t-inner" style={{ flexGrow: valueOf(day, key), background: color }} />
        : null)}
    </div>} />;
}

// LineChart draws one line per series on one axis. The day under the pointer
// marks each line's point.
export function LineChart<Day extends DayRow>({ title, days, series }: Pick<DayChartProps<Day>, "title" | "days" | "series">) {
  const top = niceMax(Math.max(0, ...days.flatMap(day => series.map(({ key }) => valueOf(day, key)))));
  const lines = series.map(({ key, color }) => ({ key, color, points: linePoints(days.map(day => valueOf(day, key)), top) }));
  return <DayChart title={title} days={days} series={series} top={top} flush
    overlay={(active: number) => <>
      <svg aria-hidden="true" viewBox="0 0 100 100" preserveAspectRatio="none" className="pointer-events-none absolute inset-0 size-full overflow-visible">
        {lines.map(({ key, color, points }) => <polyline key={key} points={points.map(point => point.join(",")).join(" ")} fill="none" strokeWidth="2" strokeLinejoin="round" strokeLinecap="round" vectorEffect="non-scaling-stroke" style={{ stroke: color }} />)}
      </svg>
      {active >= 0 && lines.map(({ key, color, points }) => <span key={key} aria-hidden="true" className="pointer-events-none absolute size-2 -translate-1/2 rounded-inner ring-2 ring-background-surface" style={{ left: `${points[active][0]}%`, top: `${points[active][1]}%`, background: color }} />)}
    </>} />;
}
