import { Meter } from "@/components/ui/meter";
import { Panel } from "@/components/ui/panel";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow, TableRowHead } from "@/components/ui/table";
import { TextLink } from "@/components/ui/text-link";
import { cn } from "@/lib/utils";
import { formatCount, formatPercent, verdictsLine } from "../stats";
import type { AgreementRow } from "./insights";

const title = "Merge gate";
const num = "text-right";

// Too loose comes before too strict, because it says whether auto-merge is safe.
export function AgreementTable({ rows, loading, empty }: { rows: AgreementRow[]; loading: boolean; empty?: string }) {
  return <Panel title={title} titleId="agreement-table" aria-busy={loading || undefined}>
    {loading
      ? <div aria-hidden="true" className="flex flex-col gap-2 p-4">
        {[0, 1].map(row => <Skeleton key={row} className={row % 2 ? "w-4/5" : "w-full"} />)}
      </div>
      : empty
        ? <p data-chart-empty className="flex h-(--size-row-touch) items-center justify-center px-4 text-center text-sm text-text-secondary">{empty}</p>
        : <Table flush label={title}>
          <TableHeader className="static">
            <TableRow>
              <TableHead>Project</TableHead>
              <TableHead className={num} title="Verdicts that matched what a person did with the pull request">Agreement</TableHead>
              <TableHead className={num} title="Pull requests it would have merged that a person changed or closed">Too loose</TableHead>
              <TableHead className={cn(num, "max-sm:hidden")} title="Pull requests it held that a person merged as they were">Too strict</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {rows.map(row => <TableRow key={row.project} data-agreement={row.project}>
              <TableRowHead className="py-1">
                <span className="flex min-w-0 flex-col items-start">
                  <span className="font-medium break-words">{row.project}</span>
                  {row.autoMerge !== undefined && <TextLink href="#/settings/projects" className="text-xs font-normal">{row.autoMerge ? "Auto-merge on" : "Observe mode"}</TextLink>}
                </span>
              </TableRowHead>
              {row.verdicts
                ? <>
                  <TableCell className={num}>
                    <span className="inline-flex flex-col items-end">
                      <Meter value={row.rate} label={formatPercent(row.rate)} />
                      <span className="text-xs text-text-tertiary">{verdictsLine(row)}</span>
                    </span>
                  </TableCell>
                  <TableCell className={cn(num, "tabular-nums")}>{formatCount(row.tooLoose)}</TableCell>
                  <TableCell className={cn(num, "tabular-nums max-sm:hidden")}>{formatCount(row.tooStrict)}</TableCell>
                </>
                : <>
                  <TableCell className={cn(num, "text-text-tertiary")}>None yet</TableCell>
                  <TableCell />
                  <TableCell className="max-sm:hidden" />
                </>}
            </TableRow>)}
          </TableBody>
        </Table>}
  </Panel>;
}
