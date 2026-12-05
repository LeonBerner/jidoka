import type { ReactNode } from "react";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow, TableRowHead } from "@/components/ui/table";
import { cn } from "@/lib/utils";
import { doneRate, formatCostPerPR, formatCount, formatMillis, formatTokens, sortBySpend, type StatsGroup } from "../dashboard";
import { ChartFrame } from "./chart-frame";
import { Rate, SpendCell } from "./figures";

const num = "text-right";

// The range and repository a table counts, and whether its numbers are still on the way.
type TableScope = { days?: number; repo?: string; loading: boolean };

// GroupTable counts jobs by one thing, such as pipeline. name draws a group's
// name, for groups that are more than text. On a phone it keeps the name, the
// jobs, the done rate and the median run.
export function GroupTable({ id, title, groups = [], name = group => group.name, days, repo, loading }: TableScope & { id: string; title: string; groups?: StatsGroup[]; name?: (group: StatsGroup) => ReactNode }) {
  return <ChartFrame id={id} title={title} kind="table" days={days} repo={repo} loading={loading} empty={!groups.length && "jobs"}>
    <Table flush label={title}>
      <TableHeader className="static">
        <TableRow>
          <TableHead>Name</TableHead>
          <TableHead className={num}>Jobs</TableHead>
          <TableHead className={cn(num, "max-sm:hidden")}>Done</TableHead>
          <TableHead className={cn(num, "max-sm:hidden")}>Failed</TableHead>
          <TableHead className={num}>Done rate</TableHead>
          <TableHead className={num}>Median run</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {groups.map(group => <TableRow key={group.name}>
          <TableRowHead className="max-w-48 truncate">{name(group)}</TableRowHead>
          <TableCell className={num}>{formatCount(group.jobs?.total)}</TableCell>
          <TableCell className={cn(num, "max-sm:hidden")}>{formatCount(group.jobs?.done)}</TableCell>
          <TableCell className={cn(num, "max-sm:hidden")}>{formatCount(group.jobs?.failed)}</TableCell>
          <TableCell className={num}><Rate rate={doneRate(group)} /></TableCell>
          <TableCell className={num}>{formatMillis(group.runTime)}</TableCell>
        </TableRow>)}
      </TableBody>
    </Table>
  </ChartFrame>;
}

// SpendGroupTable is what each repository or pipeline spent, most first. It
// keeps every column on a phone and scrolls inside its frame instead.
export function SpendGroupTable({ id, title, groups = [], days, repo, loading }: TableScope & { id: string; title: string; groups?: StatsGroup[] }) {
  const sorted = sortBySpend(groups);
  return <ChartFrame id={id} title={title} kind="table" days={days} repo={repo} loading={loading} empty={!sorted.length && "spend"}>
    <Table flush label={title} data-spend-table>
      <TableHeader className="static">
        <TableRow>
          <TableHead>Name</TableHead>
          <TableHead className={num}>Runs</TableHead>
          <TableHead className={num}>Merged PRs</TableHead>
          <TableHead className={num}>Total spend</TableHead>
          <TableHead className={num}>Cost per PR</TableHead>
          <TableHead className={num}>Tokens</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {sorted.map(group => {
          const perPR = group.mergedPullRequests > 0 && group.hasCost ? group.costUsd / group.mergedPullRequests : null;
          return <TableRow key={group.name}>
            <TableRowHead className="max-w-48 truncate">{group.name}</TableRowHead>
            <TableCell className={num}>{formatCount(group.runs)}</TableCell>
            <TableCell className={num}>{formatCount(group.mergedPullRequests)}</TableCell>
            <TableCell className={num}><SpendCell entry={group} /></TableCell>
            <TableCell className={num}>{formatCostPerPR(perPR, { mergedPRs: group.mergedPullRequests, costUnknown: group.costUnknown, tokens: group.tokens })}</TableCell>
            <TableCell className={num}>{formatTokens(group.tokens)}</TableCell>
          </TableRow>;
        })}
      </TableBody>
    </Table>
  </ChartFrame>;
}
