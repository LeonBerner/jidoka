import { formatCount, formatMillis, formatPercent, handsFreeDetail, handsFreeMerges, jobsDetail, mergedWindow } from "../dashboard.js";
import { Source } from "../source-mark.jsx";
import { GroupTable } from "./breakdown-tables.jsx";
import { JobsChart, PullRequestsChart, RunsChart, StepsChart } from "./charts.jsx";
import { DetailedMetrics } from "./detailed-metrics.jsx";
import { Sparkline, StatRow } from "./figures.jsx";

const pair = "grid min-w-0 gap-4 lg:grid-cols-2";

// overviewStats are the four figures the Overview leads with: what merged,
// how long it took, how much needed nobody, and how many jobs ran.
function overviewStats(stats) {
  if (!stats) return ["PRs merged", "Cycle time", "Hands-free merges", "Jobs"].map(label => ({ label }));
  const merged = mergedWindow(stats.daily);
  const cycle = stats.cycle?.to_merge || {};
  return [
    { label: "PRs merged", value: formatCount(stats.prs?.merged || 0), detail: `${formatCount(merged.today)} today, ${formatCount(merged.last7d)} in the last 7 days`, trend: <Sparkline values={stats.daily.map(day => day.merged || 0)} /> },
    { label: "Cycle time", value: formatMillis(cycle.median), detail: cycle.p90 != null ? `90% under ${formatMillis(cycle.p90)}` : "No merged PRs", title: "From started to merged" },
    { label: "Hands-free merges", value: formatPercent(handsFreeMerges(stats.cycle).rate), detail: handsFreeDetail(stats.cycle, stats.steward), title: "Merged PRs that landed without a person’s review" },
    { label: "Jobs", value: formatCount(stats.jobs.total), detail: jobsDetail(stats.jobs, stats.success_rate), trend: <Sparkline values={stats.daily.map(day => day.jobs)} /> },
  ];
}

// OverviewTab is how the line runs: the four figures, the daily charts in
// pairs, the jobs by pipeline, repository and source, then the detail folded
// away. While it loads it draws the same layout as skeletons.
export function OverviewTab({ stats, loading }) {
  const range = { days: stats?.days, repo: stats?.repo, loading };
  return <>
    <StatRow label="Overview" loading={loading} stats={overviewStats(stats)} />
    <div className={pair}>
      <PullRequestsChart stats={stats} loading={loading} />
      <RunsChart stats={stats} loading={loading} />
    </div>
    <div className={pair}>
      <JobsChart stats={stats} loading={loading} />
      <StepsChart stats={stats} loading={loading} />
    </div>
    <div className={pair}>
      <GroupTable id="pipelines-table" title="By pipeline" groups={stats?.pipelines || stats?.presets} {...range} />
      <GroupTable id="repos-table" title="By repository" groups={stats?.repos} {...range} />
    </div>
    <GroupTable id="sources-table" title="By source" groups={stats?.sources} name={group => <Source source={group.name} />} {...range} />
    {stats && <DetailedMetrics stats={stats} />}
  </>;
}
