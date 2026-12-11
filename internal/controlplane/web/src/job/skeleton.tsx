import React from "react";
import { Skeleton } from "@/components/ui/skeleton";

const facts = [["w-12", "w-20"], ["w-16", "w-28"], ["w-12", "w-16"], ["w-16", "w-24"], ["w-14", "w-16"], ["w-12", "w-20"]];
const steps = ["w-20", "w-24", "w-16", "w-24"];

// JobSkeleton holds the page's place while the job loads, in the shape it
// loads into: state and ID, title, facts, then the runs column beside the
// step panel.
export function JobSkeleton() {
  return <div data-job-skeleton role="status" aria-busy="true" className="flex min-w-0 flex-col gap-6">
    <span className="sr-only">Loading job</span>
    <div aria-hidden="true" className="flex min-w-0 flex-col gap-6">
      <div className="flex min-w-0 flex-col gap-3">
        <div className="flex gap-2"><Skeleton className="h-5 w-20" /><Skeleton className="w-24" /></div>
        <Skeleton className="h-(--text-lg--line-height) w-full max-w-md" />
      </div>
      <div className="flex flex-wrap gap-x-8 gap-y-3">
        {facts.map(([term, value], index) => <div key={index} className="flex flex-col gap-1">
          <Skeleton className={`h-(--text-xs--line-height) ${term}`} />
          <Skeleton className={value} />
        </div>)}
      </div>
      <div className="flex min-w-0 flex-col gap-6 lg:flex-row">
        <div className="flex min-w-0 flex-col gap-2 lg:w-72">
          <Skeleton className="h-(--text-base--line-height) w-16" />
          {steps.map((width, index) => <div key={index} data-skeleton-step className="flex h-(--size-row-compact) items-center gap-2 px-2">
            <Skeleton className="size-(--size-icon-sm)" />
            <Skeleton className={`h-(--text-xs--line-height) ${width}`} />
          </div>)}
        </div>
        <div className="flex min-w-0 flex-1 flex-col gap-3">
          <div className="flex gap-4"><Skeleton className="h-(--size-element-md) w-12" /><Skeleton className="h-(--size-element-md) w-16" /></div>
          <Skeleton className="h-48 w-full" />
        </div>
      </div>
    </div>
  </div>;
}
