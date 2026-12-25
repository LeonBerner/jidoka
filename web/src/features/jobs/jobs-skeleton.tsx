import { Skeleton } from "@/components/ui/skeleton";

const titles = ["w-2/3", "w-1/2", "w-3/4", "w-3/5", "w-2/3", "w-1/2"];
const chips = ["w-20", "w-20", "w-16", "w-20", "w-24", "w-16"];

function Rows() {
  return titles.map((title, index) => <div key={index} data-skeleton-row className="flex min-h-(--size-row-default) items-center gap-3 border-b border-border-subtle px-4">
    <Skeleton className="size-(--size-icon-md) shrink-0" />
    <div className="flex min-w-0 flex-1 flex-col gap-1"><Skeleton className={title} /><Skeleton className="h-(--text-xs--line-height) w-1/3 @max-lg:hidden" /></div>
    <Skeleton className="w-12 shrink-0" />
  </div>);
}

export function JobRowsSkeleton() {
  return <div data-job-rows-skeleton role="status" aria-busy="true">
    <span className="sr-only">Loading jobs</span>
    <div aria-hidden="true"><Rows /></div>
  </div>;
}

export function JobsSkeleton() {
  return <div data-jobs-skeleton role="status" aria-busy="true" className="flex min-h-0 flex-1 flex-col">
    <span className="sr-only">Loading jobs</span>
    <div aria-hidden="true" className="contents">
      <div className="flex items-center border-b border-border-subtle px-4 py-2"><Skeleton shape="control" className="w-full sm:w-120" /></div>
      <div className="flex flex-wrap items-center gap-2 border-b border-border-subtle px-4 py-2">
        {chips.map((width, index) => <Skeleton key={index} className={`h-(--size-element-sm) ${width}`} />)}
      </div>
      <div className="grid min-h-0 flex-1 grid-rows-1 @4xl/page:grid-cols-[minmax(0,5fr)_minmax(0,3fr)]">
        <div className="min-w-0">
          <div className="flex h-(--size-element-md) items-center border-b border-border-subtle px-4"><Skeleton className="w-24" /></div>
          <Rows />
        </div>
        <div className="hidden flex-col gap-4 border-l border-border-subtle p-6 @4xl/page:flex">
          <Skeleton className="w-1/3" />
          <Skeleton className="h-(--text-md--line-height) w-3/4" />
          <Skeleton shape="block" />
        </div>
      </div>
    </div>
  </div>;
}
