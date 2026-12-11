import { Code } from "@/components/ui/code";
import { Meter } from "@/components/ui/meter";
import { Panel } from "@/components/ui/panel";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow, TableRowHead } from "@/components/ui/table";
import { cn } from "@/lib/utils";
import { HarnessMark } from "../harness-mark";
import { formatPercent } from "../stats";
import type { ModelRow } from "./insights";

const title = "Harness and model";
const num = "text-right";

// ModelsTable sets the harnesses and models side by side: how often their
// steps passed, what a run spent on them and how long a step took.
export function ModelsTable({ rows, loading, empty }: { rows: ModelRow[]; loading: boolean; empty?: string }) {
  return <Panel title={title} titleId="models-table" aria-busy={loading || undefined}>
    {loading
      ? <div aria-hidden="true" className="flex flex-col gap-2 p-4">
        {[0, 1, 2].map(row => <Skeleton key={row} className={row % 2 ? "w-4/5" : "w-full"} />)}
      </div>
      : empty
        ? <p data-chart-empty className="flex h-(--size-row-touch) items-center justify-center px-4 text-center text-sm text-text-secondary">{empty}</p>
        : <Table flush label={title}>
          <TableHeader className="static">
            <TableRow>
              <TableHead data-model-name>Model</TableHead>
              <TableHead className={num} title="Steps that passed, out of those that passed or failed">Success rate</TableHead>
              <TableHead className={num} title="The median a run spent on this model">Cost per run</TableHead>
              <TableHead className={cn(num, "max-sm:hidden")} title="The median time a step on this model ran">Median step time</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {rows.map(row => <TableRow key={row.key} data-model={row.key}>
              <TableRowHead className="py-1">
                <span className="inline-flex min-w-0 items-center gap-2">
                  <HarnessMark harness={row.harness} className="size-(--size-icon-sm) shrink-0 text-text-primary" />
                  <span className="flex min-w-0 flex-col">
                    <Code className="bg-transparent px-0 font-medium sm:whitespace-nowrap">{row.model}</Code>
                    <span className="text-xs font-normal text-text-tertiary">{row.harnessName}</span>
                  </span>
                </span>
              </TableRowHead>
              <TableCell className={num}>
                {Number.isFinite(row.successRate)
                  ? <Meter value={row.successRate} label={formatPercent(row.successRate)} title={row.successTitle} />
                  : <span className="text-text-tertiary">None yet</span>}
              </TableCell>
              <TableCell className={cn(num, "whitespace-nowrap")}>{row.costPerRun}</TableCell>
              <TableCell className={cn(num, "max-sm:hidden")}>{row.stepTime}</TableCell>
            </TableRow>)}
          </TableBody>
        </Table>}
  </Panel>;
}
