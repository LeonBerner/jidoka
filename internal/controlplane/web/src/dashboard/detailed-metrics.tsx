import type { ReactNode } from "react";
import { Disclosure } from "@/components/ui/disclosure";
import { Stat, StatGrid } from "@/components/ui/stat";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow, TableRowHead } from "@/components/ui/table";
import {
  autoMergeRate, dailyTouchTrend, dayLabel, detailParts, formatCount, formatMillis, formatPercent, formatRatio, formatSpend,
  mergeGateRiskParts, outcomes, plural, runsActiveDetail, runsOn, touchParts, type StatsDay, type StatsView,
} from "../dashboard";
import { Sparkline } from "./figures";

// Section is one group of figures inside Detailed metrics: a heading, an
// optional note beside it, and its figures.
function Section({ id, title, note, children }: { id: string; title: string; note?: ReactNode; children: ReactNode }) {
  return <section aria-labelledby={id} className="flex min-w-0 flex-col gap-3">
    <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
      <h3 id={id} className="text-base font-semibold text-balance text-text-primary">{title}</h3>
      {note && <p className="text-sm text-text-secondary">{note}</p>}
    </div>
    {children}
  </section>;
}

// Spread is a median and a 90th percentile, in milliseconds, when there is one.
type Spread = { median?: number; p90?: number } | undefined;

const ninetyUnder = (spread: Spread, none?: string) => spread?.p90 != null ? `90% under ${formatMillis(spread.p90)}` : none;

// MergeGateSection is how often the merge gate merged a change itself and how
// often it held one, by policy or by tripwire. It shows only when the gate
// judged something in the range.
function MergeGateSection({ mergeGate, days }: { mergeGate: NonNullable<StatsView["mergeGate"]>; days: number }) {
  const { evaluated, approved, autoMerged, heldPolicy, heldTripwire } = mergeGate;
  const share = (count: number) => `${formatPercent(count / evaluated)} of evaluated`;
  return <Section id="merge-gate-heading" title={`Merge gate, for pull requests evaluated in the last ${days} days`} note={mergeGateRiskParts(mergeGate)}>
    <StatGrid label="Merge gate">
      <Stat label="Auto-merge rate" value={formatPercent(autoMergeRate(mergeGate))} detail={`${formatCount(autoMerged)} of ${plural(evaluated, "evaluated PR")}`} />
      <Stat label="Approved (low risk)" value={formatCount(approved)} detail={detailParts(share(approved), approved > 0 && `${formatCount(autoMerged)} auto-merged`)} />
      <Stat label="Held by policy" value={formatCount(heldPolicy)} detail={share(heldPolicy)} />
      <Stat label="Held by tripwire" value={formatCount(heldTripwire)} detail={share(heldTripwire)} />
    </StatGrid>
  </Section>;
}

// MergeSection is where time goes before a merge, and how much of a person
// each pull request needed, from those merged in the range.
function MergeSection({ cycle, touches, days, daily }: Pick<StatsView, "cycle" | "touches" | "days" | "daily">) {
  const noMerges = "No merged pull requests";
  const reviewed = cycle?.merged ? `${formatCount(cycle.reviewed)} of ${plural(cycle.merged, "merged PR")} reviewed by a person` : noMerges;
  const whenNone = cycle?.merged ? reviewed : noMerges;
  const spread = (label: string, value: Spread, none: string, detail?: string) => <Stat label={label} value={formatMillis(value?.median)} detail={value?.p90 != null ? detail || ninetyUnder(value) : none} />;
  return <Section id="merge-heading" title={`Time to merge, for pull requests merged in the last ${days} days`}>
    <StatGrid label="Time to merge">
      {spread("Started to PR", cycle?.toPullRequest, noMerges)}
      {spread("PR to first review", cycle?.toReview, whenNone, reviewed)}
      {spread("Review to merged", cycle?.reviewToMerge, whenNone)}
      <Stat label="Human touches per PR" value={formatRatio(touches?.perPullRequest)} detail={cycle?.merged ? touchParts(touches) : noMerges} trend={<Sparkline values={dailyTouchTrend(daily)} />} />
    </StatGrid>
  </Section>;
}

// ExecutionSection is how the runners did: how many runs, how many passed,
// and how long a run took and waited.
function ExecutionSection({ stats }: { stats: StatsView }) {
  const runs = stats.runs;
  const finished = (runs?.succeeded || 0) + (runs?.failed || 0);
  return <Section id="execution-heading" title={`Execution, in the last ${stats.days} days`}>
    <StatGrid label="Execution">
      <Stat label="Runs" value={formatCount(runs?.total)} detail={runsActiveDetail(stats.jobs)} trend={<Sparkline values={stats.daily.map(runsOn)} />} />
      <Stat label="Run success" value={formatPercent(stats.successRate)} detail={finished ? `${formatCount(runs?.succeeded)} of ${formatCount(finished)} runs` : "No finished runs"} />
      <Stat label="Median run" value={formatMillis(stats.runTime?.median)} detail={ninetyUnder(stats.runTime, "No finished runs")} />
      <Stat label="Median wait" value={formatMillis(stats.waitTime?.median)} detail={ninetyUnder(stats.waitTime, "No runs started")} />
    </StatGrid>
  </Section>;
}

// DailyTable is every chart's numbers, newest day first.
function DailyTable({ days }: { days: StatsDay[] }) {
  const num = "text-right";
  return <Section id="daily-heading" title="Daily numbers">
    <Table label="Daily numbers">
      <TableHeader className="static">
        <TableRow>
          <TableHead>Day</TableHead>
          <TableHead className={num}>Jobs started</TableHead>
          {outcomes.map(([key, label]) => <TableHead key={key} className={num}>{label}</TableHead>)}
          <TableHead className={num}>PRs opened</TableHead>
          <TableHead className={num}>PRs merged</TableHead>
          <TableHead className={num}>Spend</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {[...days].reverse().map(day => <TableRow key={day.day}>
          <TableRowHead className="whitespace-nowrap font-normal">{dayLabel(day.day)}</TableRowHead>
          <TableCell className={num}>{formatCount(day.jobs)}</TableCell>
          {outcomes.map(([key]) => <TableCell key={key} className={num}>{formatCount(day[key])}</TableCell>)}
          <TableCell className={num}>{formatCount(day.opened)}</TableCell>
          <TableCell className={num}>{formatCount(day.merged)}</TableCell>
          <TableCell className={num}>{formatSpend(day)}</TableCell>
        </TableRow>)}
      </TableBody>
    </Table>
  </Section>;
}

// DetailedMetrics folds the finer telemetry away, closed until asked for.
export function DetailedMetrics({ stats }: { stats: StatsView }) {
  const { mergeGate } = stats;
  const hasMergeGate = (mergeGate?.evaluated ?? 0) > 0;
  const summary = hasMergeGate
    ? "Merge gate, time-to-merge stages, execution latency, and daily numbers"
    : "Time-to-merge stages, execution latency, and daily numbers";
  return <Disclosure title="Detailed metrics" summary={summary}>
    {mergeGate && hasMergeGate && <MergeGateSection mergeGate={mergeGate} days={stats.days} />}
    <MergeSection cycle={stats.cycle} touches={stats.touches} days={stats.days} daily={stats.daily} />
    <ExecutionSection stats={stats} />
    <DailyTable days={stats.daily} />
  </Disclosure>;
}
