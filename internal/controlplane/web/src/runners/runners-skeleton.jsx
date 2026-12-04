import React from "react";
import { Panel } from "@/components/ui/panel";
import { Skeleton } from "@/components/ui/skeleton";
import { columns } from "./runner-layout.js";
import { RunnerHead } from "./runner-list.jsx";

// Widths vary per row, so the skeleton reads as runners and not as a grid of
// identical bars.
const rows = [["w-28", "w-16", "w-24"], ["w-36", "w-20", "w-20"], ["w-24", "w-12", "w-28"]];

// RunnersSkeleton holds the fleet's panel in the shape it will take, until the
// first runners arrive.
export function RunnersSkeleton() {
  return <div data-runners-skeleton role="status" aria-busy="true">
    <span className="sr-only">Loading runners</span>
    <div aria-hidden="true">
      <Panel>
        <RunnerHead />
        <div className="flex flex-col divide-y divide-border-subtle">
          {rows.map(([name, kind, badge], index) => <div key={index} data-skeleton-row className={columns.row}>
            <div className={columns.state}><Skeleton className="h-5 w-20" /></div>
            <div className={`${columns.runner} flex items-center gap-3`}>
              <Skeleton className={name} />
              <Skeleton className={kind} />
              <Skeleton className={`${badge} h-5 max-sm:hidden`} />
            </div>
            <span className={columns.wrap} />
            <div className={columns.slots}><Skeleton className="w-32" /></div>
            <div className={columns.contact}><Skeleton className="w-16" /></div>
            <div className={columns.actions} />
          </div>)}
        </div>
      </Panel>
    </div>
  </div>;
}
