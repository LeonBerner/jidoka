import React from "react";
import { Skeleton } from "@/components/ui/skeleton";
import { StepsSkeleton } from "./step.jsx";

const facts = [["w-12", "w-20"], ["w-16", "w-28"], ["w-12", "w-16"], ["w-16", "w-24"], ["w-14", "w-16"], ["w-12", "w-20"]];

// JobSkeleton holds the page's place while the job loads, in the shape it
// loads into: title, ID, facts, then an attempt's head, pipeline and steps.
export function JobSkeleton() {
  return <div data-job-skeleton role="status" aria-busy="true" className="flex min-w-0 flex-col gap-6">
    <span className="sr-only">Loading job</span>
    <div aria-hidden="true" className="flex min-w-0 flex-col gap-6">
      <div className="flex min-w-0 flex-col gap-3 md:flex-row md:items-start md:justify-between">
        <div className="flex min-w-0 flex-1 flex-col gap-2">
          <Skeleton className="h-(--text-xl--line-height) w-full max-w-md" />
          <Skeleton className="w-24" />
        </div>
        <div className="flex gap-2">
          <Skeleton className="h-5 w-20" />
          <Skeleton className="h-(--size-element-sm) w-24" />
        </div>
      </div>
      <div className="flex flex-wrap gap-x-8 gap-y-3">
        {facts.map(([term, value], index) => <div key={index} className="flex flex-col gap-1">
          <Skeleton className={`h-(--text-xs--line-height) ${term}`} />
          <Skeleton className={value} />
        </div>)}
      </div>
      <div className="flex min-w-0 flex-col gap-3">
        <div className="flex gap-4"><Skeleton className="h-(--text-md--line-height) w-24" /><Skeleton className="w-32" /></div>
        <div className="flex gap-2 overflow-hidden">
          {[0, 1, 2, 3].map(index => <div key={index} data-skeleton-node className="flex min-w-36 flex-1 flex-col gap-1 rounded-element border border-border-subtle px-3 py-2">
            <Skeleton className="w-20" />
            <Skeleton className="h-(--text-xs--line-height) w-12" />
          </div>)}
        </div>
        <StepsSkeleton count={4} standalone={false} />
      </div>
    </div>
  </div>;
}
