import { contextPerRun, formatPercent, formatSpend, formatTokens, formatUSD, outcomes, plural, stepDays, stepSeries, unreportedNote, type StatsView } from "../dashboard";
import { ChartFrame, ChartLegend } from "./chart-frame";
import { ColumnChart, LineChart, ReadingLine } from "./day-chart";

// One component per daily chart. Each names what it counts, so its empty
// state reads the same way as every other's, and colours a series with an
// andon token only where the series is a state: a run that succeeded, failed
// or was cancelled, a pull request that merged. Everything else is ink.

const ink = "var(--color-text-tertiary)";

const outcomeColors = { succeeded: "var(--status-done)", failed: "var(--status-stopped)", cancelled: "var(--status-cancelled)" };
const runSeries = outcomes.map(([key, label]) => ({ key, label, color: outcomeColors[key] }));

// ChartProps is what every chart takes: the stats, once they have arrived, and
// whether they are still loading.
type ChartProps = { stats: StatsView | null; loading: boolean };

const prSeries = [
  { key: "opened", label: "Opened", color: "var(--color-text-tertiary)" },
  { key: "merged", label: "Merged", color: "var(--status-done)" },
];

// frameProps is what every chart passes its frame: the range, and a loading
// frame when there are no numbers yet.
const frameProps = (stats: StatsView | null, loading: boolean) => ({ days: stats?.days, repo: stats?.repository, loading });

export function PullRequestsChart({ stats, loading }: ChartProps) {
  const prs = stats?.pullRequests;
  const title = "Pull requests per day";
  const note = <>Merge rate <span className="font-medium text-text-primary tabular-nums">{formatPercent(prs?.mergeRate)}</span>{prs?.opened ? ` of ${plural(prs.opened, "opened PR")}` : ""}</>;
  return <ChartFrame id="prs-chart" title={title} {...frameProps(stats, loading)} empty={!(prs?.opened || prs?.merged) && "pull requests"}
    note={note} legend={<ChartLegend series={prSeries} />}>
    {stats && <LineChart title={title} days={stats.daily} series={prSeries} />}
  </ChartFrame>;
}

export function RunsChart({ stats, loading }: ChartProps) {
  const title = "Runs per day";
  return <ChartFrame id="runs-chart" title={title} {...frameProps(stats, loading)} empty={!stats?.runs?.total && "runs"} legend={<ChartLegend series={runSeries} />}>
    {stats && <ColumnChart title={title} days={stats.daily} series={runSeries} />}
  </ChartFrame>;
}

export function JobsChart({ stats, loading }: ChartProps) {
  const title = "Jobs started per day";
  return <ChartFrame id="jobs-chart" title={title} {...frameProps(stats, loading)} empty={!stats?.jobs?.total && "jobs started"}>
    {stats && <ColumnChart title={title} days={stats.daily} series={[{ key: "jobs", label: "Jobs", color: ink }]} />}
  </ChartFrame>;
}

export function StepsChart({ stats, loading }: ChartProps) {
  const title = "Step runs per day";
  const series = stepSeries(stats?.steps || []);
  return <ChartFrame id="steps-chart" title={title} {...frameProps(stats, loading)} empty={!series.length && "step runs"} legend={<ChartLegend series={series} />}>
    {stats && <ColumnChart title={title} days={stepDays(stats.daily, series)} series={series} />}
  </ChartFrame>;
}

const spendSeries = [{ key: "costUsd", label: "Reported spend", color: ink }];

export function SpendChart({ stats, loading, rangeSpend }: ChartProps & { rangeSpend: Parameters<typeof formatSpend>[0] }) {
  const title = "Daily spend";
  const unknown = stats?.costUnknown || 0;
  const note = stats && <>Total <span className="font-medium text-text-primary tabular-nums">{formatSpend(rangeSpend)}</span>{unknown > 0 ? `, ${unreportedNote(unknown)}` : ""}</>;
  return <ChartFrame id="spend-chart" title={title} {...frameProps(stats, loading)} empty={!((stats?.costUsd ?? 0) > 0 || (stats?.tokens ?? 0) > 0) && "spend"} note={note}>
    {stats && <ColumnChart title={title} days={stats.daily} series={spendSeries}
      formatTick={tick => formatUSD(tick)}
      formatValue={(_, day) => formatSpend(day)}
      tooltipExtra={day => <>
        {day.tokens > 0 && <ReadingLine label="Tokens" value={formatTokens(day.tokens)} />}
        {day.costUnknown > 0 && <ReadingLine label="Unreported" value={plural(day.costUnknown, "run")} />}
        {(day.context?.runs ?? 0) > 0 && <ReadingLine label="Context per run" value={`~${formatTokens(Math.round(contextPerRun(day.context)))}`} />}
      </>} />}
  </ChartFrame>;
}
