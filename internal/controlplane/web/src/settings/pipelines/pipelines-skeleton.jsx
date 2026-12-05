import React from "react";
import { Skeleton } from "@/components/ui/skeleton";

const frame = "min-w-0 overflow-hidden rounded-container border border-border-subtle bg-background-surface";
const title = "flex h-(--size-row-default) items-center border-b border-border-subtle px-4";

function PipelineSkeleton({ name }) {
  return <div className={frame}>
    <div className={title}><Skeleton className={name} /></div>
    <div className="flex flex-col gap-3 p-4">
      <Skeleton className="w-2/3" />
      <div className="flex items-stretch gap-2 overflow-hidden">
        {[0, 1, 2].map(node => <div key={node} data-skeleton-node className="flex min-w-36 flex-1 flex-col gap-2 rounded-element border border-border-subtle px-3 py-2">
          <Skeleton className="w-20" />
          <Skeleton className="w-14" />
          <Skeleton className="h-5 w-full" />
        </div>)}
      </div>
    </div>
  </div>;
}

// PipelinesSkeleton holds the page's layout while the factory is read: a panel
// per pipeline with its steps in a row, then the agents' rows.
export function PipelinesSkeleton() {
  return <div data-settings-skeleton role="status" aria-busy="true" className="flex flex-col gap-6">
    <span className="sr-only">Loading pipelines</span>
    <div aria-hidden="true" className="flex flex-col gap-6">
      <PipelineSkeleton name="w-24" />
      <PipelineSkeleton name="w-32" />
      <div className={frame}>
        <div className={title}><Skeleton className="w-16" /></div>
        <div className="px-4 py-4">
          {[["w-24", "w-40"], ["w-20", "w-32"], ["w-28", "w-36"]].map(([name, summary], index) => <div key={index} data-skeleton-row className="flex h-(--size-row-default) items-center justify-between gap-3 border-t border-border-subtle first:border-t-0">
            <Skeleton className={name} />
            <Skeleton className={summary} />
          </div>)}
        </div>
      </div>
    </div>
  </div>;
}
