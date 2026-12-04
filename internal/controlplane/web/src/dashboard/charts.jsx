import { formatPercent, formatSpend, formatTokens, formatUSD, outcomes, plural, stepDays, stepSeries, unreportedNote } from "../dashboard.js";
import { ChartFrame, ChartLegend } from "./chart-frame.jsx";
import { ColumnChart, LineChart, ReadingLine } from "./day-chart.jsx";

// One component per daily chart. Each names what it counts, so its empty
// state reads the same way as every other's, and colours a series with an
// andon token only where the series is a state: a run that succeeded, failed
// or was cancelled, a pull request that merged. Everything else is ink.

const ink = "var(--color-text-secondary)";

const runSeries = outcomes.map(([key, label]) => ({ key, label, color: { succeeded: "var(--status-done)", failed: "var(--status-stopped)", cancelled: "var(--status-cancelled)" }[key] }));

const prSeries = [
  { key: "opened", label: "Opened", color: "var(--color-text-tertiary)" },
  { key: "merged", label: "Merged", color: "var(--status-done)" },
];

// frameProps is what every chart passes its frame: the range, and a loading
// frame when there are no numbers yet.
const frameProps = (stats, loading) => ({ days: stats?.days, repo: stats?.repo, loading });

export function PullRequestsChart({ stats, loading }) {
  const prs = stats?.prs || {};
  const title = "Pull requests per day";
  const note = <>Merge rate <span className="font-medium text-text-primary tabular-nums">{formatPercent(prs.merge_rate)}</span>{prs.opened ? ` of ${plural(prs.opened, "opened PR")}` : ""}</>;
  return <ChartFrame id="prs-chart" title={title} {...frameProps(stats, loading)} empty={!(prs.opened || prs.merged) && "pull requests"}
    note={note} legend={<ChartLegend series={prSeries} />}>
    {stats && <LineChart title={title} days={stats.daily} series={prSeries} />}
  </ChartFrame>;
}

export function RunsChart({ stats, loading }) {
  const title = "Runs per day";
  return <ChartFrame id="runs-chart" title={title} {...frameProps(stats, loading)} empty={!stats?.runs?.total && "runs"} legend={<ChartLegend series={runSeries} />}>
    {stats && <ColumnChart title={title} days={stats.daily} series={runSeries} />}
  </ChartFrame>;
}

export function JobsChart({ stats, loading }) {
  const title = "Jobs started per day";
  return <ChartFrame id="jobs-chart" title={title} {...frameProps(stats, loading)} empty={!stats?.jobs?.total && "jobs started"}>
    {stats && <ColumnChart title={title} days={stats.daily} series={[{ key: "jobs", label: "Jobs", color: ink }]} />}
  </ChartFrame>;
}

export function StepsChart({ stats, loading }) {
  const title = "Step runs per day";
  const series = stepSeries(stats?.steps || []);
  return <ChartFrame id="steps-chart" title={title} {...frameProps(stats, loading)} empty={!series.length && "step runs"} legend={<ChartLegend series={series} />}>
    {stats && <ColumnChart title={title} days={stepDays(stats.daily, series)} series={series} />}
  </ChartFrame>;
}

const spendSeries = [{ key: "cost", label: "Reported spend", color: ink }];

export function SpendChart({ stats, loading, rangeSpend }) {
  const title = "Daily spend";
  const unknown = stats?.cost_unknown || 0;
  const note = stats && <>Total <span className="font-medium text-text-primary tabular-nums">{formatSpend(rangeSpend)}</span>{unknown > 0 ? `, ${unreportedNote(unknown)}` : ""}</>;
  return <ChartFrame id="spend-chart" title={title} {...frameProps(stats, loading)} empty={!(stats?.cost > 0 || stats?.tokens > 0) && "spend"} note={note}>
    {stats && <ColumnChart title={title} days={stats.daily} series={spendSeries}
      formatTick={tick => formatUSD(tick)}
      formatValue={(_, day) => formatSpend(day)}
      tooltipExtra={day => <>
        {day.tokens > 0 && <ReadingLine label="Tokens" value={formatTokens(day.tokens)} />}
        {day.cost_unknown > 0 && <ReadingLine label="Unreported" value={plural(day.cost_unknown, "run")} />}
      </>} />}
  </ChartFrame>;
}
