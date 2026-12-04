import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow, TableRowHead } from "@/components/ui/table";
import {
  detailParts, formatCostPerPR, formatCount, formatMedianCost, formatSpend, formatTokens, monthLabel, monthSpendOf, plural, spendShare, unreportedNote,
} from "../dashboard.js";
import { SpendGroupTable } from "./breakdown-tables.jsx";
import { ChartFrame } from "./chart-frame.jsx";
import { SpendChart } from "./charts.jsx";
import { ModelName, Rate, SpendCell, Sparkline, StatRow } from "./figures.jsx";

const num = "text-right";

// rangeSpendOf is the range's spend as formatSpend reads it.
export function rangeSpendOf(stats) {
  return { cost: stats.cost, has_cost: Boolean(stats.has_cost || stats.cost > 0), cost_unknown: stats.cost_unknown || 0, tokens: stats.tokens };
}

// spendingStats are the four figures the Spending tab leads with. A harness
// that reports tokens and no dollars is never shown as $0.00: its figures
// fall back to tokens.
function spendingStats(stats, days) {
  if (!stats) return ["Total spend this month", `Spend (${days} days)`, "Cost per merged PR", `Tokens (${days} days)`].map(label => ({ label }));
  const mtd = monthSpendOf(stats);
  const hasMtdCost = Boolean(mtd.has_cost || mtd.cost > 0);
  const range = rangeSpendOf(stats);
  const merged = stats.prs?.merged || 0;
  const runs = stats.runs?.total || 0;
  const unknown = stats.cost_unknown || 0;
  const tokenOnlyPerPR = !Number.isFinite(stats.cost_per_merged_pr) && (stats.tokens || 0) > 0 && merged > 0;
  const tokensDetail = unknown > 0
    ? (range.has_cost ? `${plural(unknown, "run")} with unreported cost` : `${plural(runs || unknown, "run")} in the last ${stats.days} days`)
    : runs > 0 ? "All runs reported cost" : "No runs in range";
  return [
    { label: "Total spend this month", value: formatSpend(mtd), detail: detailParts(monthLabel(mtd.month), `${formatTokens(mtd.tokens)} tokens`, hasMtdCost && unreportedNote(mtd.cost_unknown)) },
    { label: `Spend (${stats.days} days)`, value: formatSpend(range), detail: detailParts(plural(runs, "run"), `${formatTokens(stats.tokens)} tokens`, range.has_cost && unreportedNote(unknown)), trend: <Sparkline values={stats.daily.map(day => day.cost || 0)} /> },
    {
      label: tokenOnlyPerPR ? "Tokens per merged PR" : "Cost per merged PR",
      value: formatCostPerPR(stats.cost_per_merged_pr, { mergedPRs: merged, costUnknown: unknown, tokens: stats.tokens || 0 }),
      detail: tokenOnlyPerPR
        ? "Token-only harnesses: USD not reported"
        : detailParts(merged ? `${plural(merged, "merged PR")} in the last ${stats.days} days` : "No merged PRs in range", range.has_cost && unreportedNote(unknown)),
    },
    { label: `Tokens (${stats.days} days)`, value: formatTokens(stats.tokens), detail: tokensDetail },
  ];
}

// SpendByModel is each harness and model's spend and its share of the total,
// most first.
function SpendByModel({ stats, loading }) {
  const models = [...(stats?.models || [])].sort((a, b) => (b.cost || 0) - (a.cost || 0) || (b.tokens || 0) - (a.tokens || 0));
  const total = models.reduce((sum, row) => sum + (row.cost || 0), 0);
  const title = "Spend by model";
  return <ChartFrame id="spend-models-table" title={title} kind="table" days={stats?.days} repo={stats?.repo} loading={loading} empty={!models.length && "model spend"}>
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
          <TableCell className={num}><Rate rate={row.has_cost ? spendShare(row.cost, total) : NaN} /></TableCell>
        </TableRow>)}
      </TableBody>
    </Table>
  </ChartFrame>;
}

// SpendingTab is what the factory spent: this month, this range, per merged
// pull request, by day, by model, by repository and by pipeline.
export function SpendingTab({ stats, loading, days }) {
  const range = { days: stats?.days, repo: stats?.repo, loading };
  return <>
    <StatRow label="Spending" loading={loading} stats={spendingStats(stats, days)} />
    <SpendChart stats={stats} loading={loading} rangeSpend={stats ? rangeSpendOf(stats) : null} />
    <SpendByModel stats={stats} loading={loading} />
    <div className="grid min-w-0 gap-4 lg:grid-cols-2">
      <SpendGroupTable id="spend-repos-table" title="Spend by repository" groups={stats?.repos} {...range} />
      <SpendGroupTable id="spend-pipelines-table" title="Spend by pipeline" groups={stats?.pipelines || stats?.presets} {...range} />
    </div>
  </>;
}
