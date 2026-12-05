import React from "react";
import { Skeleton } from "@/components/ui/skeleton";
import { Panel } from "@/components/ui/panel";
import { Table, TableBody, TableCell, TableRow } from "@/components/ui/table";
import { columnClass, columns, rowClass } from "./automation-columns.js";
import { AutomationHead } from "./automation-list.jsx";

// Row widths vary, so the skeleton reads as automations and not as a grid of
// identical bars. Each row is a name, a repository, a pipeline, a schedule, a
// next due and a last run.
const rows = [
  ["w-32", "w-24", "w-16", "w-28", "w-12", "w-24"],
  ["w-40", "w-28", "w-20", "w-24", "w-16", "w-20"],
  ["w-28", "w-20", "w-16", "w-32", "w-12", "w-24"],
  ["w-36", "w-24", "w-20", "w-24", "w-16", "w-20"],
];

// The schedule and the last run take two lines, as they do once loaded, so the
// rows are as tall as the real ones and nothing below them moves.
const twoLines = new Set(["schedule", "last"]);

function Lines({ width, two }) {
  return <div className="flex flex-col gap-1">
    <Skeleton className={width} />
    {two && <Skeleton className="w-16" />}
  </div>;
}

// AutomationsSkeleton holds the table, or the stack on a phone, in the shape it
// will take until the first automations arrive.
export function AutomationsSkeleton() {
  return <div data-automations-skeleton role="status" aria-busy="true">
    <span className="sr-only">Loading automations</span>
    <div aria-hidden="true">
      <Table label="Loading automations" className="max-md:hidden">
        <AutomationHead />
        <TableBody>
          {rows.map((widths, index) => <TableRow key={index} data-skeleton-row className={rowClass}>
            {columns.map((item, column) => <TableCell key={item.key} className={columnClass[item.key]}>
              {item.key === "actions" ? <Skeleton shape="control" className="ml-auto w-28" /> : <Lines width={widths[column]} two={twoLines.has(item.key)} />}
            </TableCell>)}
          </TableRow>)}
        </TableBody>
      </Table>
      <Panel className="md:hidden">
        <div className="flex flex-col divide-y divide-border-subtle">
          {rows.map(([name, , , schedule, , last], index) => <div key={index} data-skeleton-row className="flex flex-col gap-2 px-3 py-3">
            <Skeleton className={name} />
            <Skeleton className={schedule} />
            <Skeleton className={last} />
            <Skeleton shape="control" className="ml-auto h-(--size-hit-target) w-16" />
          </div>)}
        </div>
      </Panel>
    </div>
  </div>;
}
