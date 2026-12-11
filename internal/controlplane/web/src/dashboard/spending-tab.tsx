import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow, TableRowHead } from "@/components/ui/table";
import {
  contextPerRun, contextTitle, detailParts, formatCostPerPR, formatCount, formatMedianCost, formatSpend, formatTokens, monthLabel, plural, sortBySpend, spendShare, unreportedNote, type StatsView,
} from "../dashboard";
import { SpendGroupTable } from "./breakdown-tables";
import { ChartFrame } from "./chart-frame";
import { SpendChart } from "./charts";
import { ModelName, Rate, SpendCell, Sparkline, StatRow, type StatFigure } from "./figures";

const num = "text-right";

// emptyMonth stands in for a month with no spend, when the API sends none.
const emptyMonth = { month: "", costUsd: 0, hasCost: false, tokens: 0, runs: 0, costUnknown: 0, mergedPullRequests: 0 };

// rangeSpendOf is the range's spend as formatSpend reads it.
export function rangeSpendOf(stats: StatsView) {
  return { costUsd: stats.costUsd, hasCost: stats.hasCost || stats.costUsd > 0, costUnknown: stats.costUnknown, tokens: stats.tokens };
}

// contextFigure is the context a run starts with, beside what runs cost, so a
// factory whose rules and skills grow shows it here. Its line joins the days
// that measured it.
function contextFigure(stats: StatsView): StatFigure {
  const perRun = contextPerRun(stats.context);
  return {
    label: "Context per run",
    value: Number.isFinite(perRun) ? formatTokens(Math.round(perRun)) : "None yet",
    detail: stats.context?.runs ? detailParts("Estimated tokens", `${plural(stats.context.runs, "run")} measured`) : "No run measured it",
    title: contextTitle,
    trend: <Sparkline values={stats.daily.filter(day => day.context?.runs).map(day => contextPerRun(day.context))} />,
  };
}

// spendingStats are the four figures the Spending tab leads with. A harness
// that reports tokens and no dollars is never shown as $0.00: its figures
// fall back to tokens.
function spendingStats(stats: StatsView | null, days: number): StatFigure[] {
  if (!stats) return ["Total spend this month", `Spend (${days} days)`, "Cost per merged PR", "Context per run"].map(label => ({ label }));
  const mtd = stats.monthSpend ?? emptyMonth;
  const hasMtdCost = mtd.hasCost || mtd.costUsd > 0;
  const range = rangeSpendOf(stats);
  const merged = stats.pullRequests?.merged || 0;
  const runs = stats.runs?.total || 0;
  const unknown = stats.costUnknown;
  const tokenOnlyPerPR = stats.costPerMergedPr === undefined && stats.tokens > 0 && merged > 0;
  return [
    { label: "Total spend this month", value: formatSpend(mtd), detail: detailParts(monthLabel(mtd.month), `${formatTokens(mtd.tokens)} tokens`, hasMtdCost && unreportedNote(mtd.costUnknown)) },
    { label: `Spend (${stats.days} days)`, value: formatSpend(range), detail: detailParts(plural(runs, "run"), `${formatTokens(stats.tokens)} tokens`, range.hasCost && unreportedNote(unknown)), trend: <Sparkline values={stats.daily.map(day => day.costUsd)} /> },
    {
      label: tokenOnlyPerPR ? "Tokens per merged PR" : "Cost per merged PR",
      value: formatCostPerPR(stats.costPerMergedPr, { mergedPRs: merged, costUnknown: unknown, tokens: stats.tokens }),
      detail: tokenOnlyPerPR
        ? "Token-only harnesses: USD not reported"
        : detailParts(merged ? `${plural(merged, "merged PR")} in the last ${stats.days} days` : "No merged PRs in range", range.hasCost && unreportedNote(unknown)),
    },
    contextFigure(stats),
  ];
}

// SpendByModel is each harness and model's spend and its share of the total,
// most first.
function SpendByModel({ stats, loading }: { stats: StatsView | null; loading: boolean }) {
  const models = sortBySpend(stats?.models);
  const total = models.reduce((sum, row) => sum + row.costUsd, 0);
  const title = "Spend by model";
  return <ChartFrame id="spend-models-table" title={title} kind="table" days={stats?.days} repo={stats?.repository} loading={loading} empty={!models.length && "model spend"}>
    <Table flush label={title}>
      <TableHeader className="static">
        <TableRow>
          <TableHead>Harness &amp; model</TableHead>
          <TableHead className={num}>Steps</TableHead>
          <TableHead className={num}>Total spend</TableHead>
          <TableHead className={num}>Median cost</TableHead>
          <TableHead className={num}>Tokens</TableHead>
          <TableHead className={num}>Share of spend</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {models.map(row => <TableRow key={`${row.harness}:${row.model}`}>
          <TableRowHead className="py-1"><ModelName entry={row} /></TableRowHead>
          <TableCell className={num}>{formatCount(row.steps)}</TableCell>
          <TableCell className={num}><SpendCell entry={row} unit="step" /></TableCell>
          <TableCell className={num}>{formatMedianCost(row)}</TableCell>
          <TableCell className={num}>{formatTokens(row.tokens)}</TableCell>
          <TableCell className={num}><Rate rate={row.hasCost ? spendShare(row.costUsd, total) : NaN} /></TableCell>
        </TableRow>)}
      </TableBody>
    </Table>
  </ChartFrame>;
}

// SpendingTab is what the factory spent: this month, this range, per merged
// pull request, by day, by model, by repository and by pipeline.
export function SpendingTab({ stats, loading, days }: { stats: StatsView | null; loading: boolean; days: number }) {
  const range = { days: stats?.days, repo: stats?.repository, loading };
  return <>
    <StatRow label="Spending" loading={loading} stats={spendingStats(stats, days)} />
    <SpendChart stats={stats} loading={loading} rangeSpend={stats ? rangeSpendOf(stats) : undefined} />
    <SpendByModel stats={stats} loading={loading} />
    <div className="grid min-w-0 gap-4 lg:grid-cols-2">
      <SpendGroupTable id="spend-repos-table" title="Spend by repository" groups={stats?.byRepository} {...range} />
      <SpendGroupTable id="spend-pipelines-table" title="Spend by pipeline" groups={stats?.byPipeline} {...range} />
    </div>
  </>;
}
