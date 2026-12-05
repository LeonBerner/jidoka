import { Skeleton } from "@/components/ui/skeleton";

// PanelSkeleton is a panel's frame while it loads: its title bar and its
// badge, a caption, then rows in the shape of its facts or of a table.
export function PanelSkeleton({ title, rows = [], badge = false, caption = false, table = false }: { title: string; rows?: string[][]; badge?: boolean; caption?: boolean; table?: boolean }) {
  return <div className="overflow-hidden rounded-container border border-border-subtle bg-background-surface">
    <div className="flex h-(--size-row-default) items-center justify-between gap-3 border-b border-border-subtle px-4">
      <Skeleton className={title} />
      {badge && <Skeleton className="h-5 w-12" />}
    </div>
    {caption && <div className="p-4"><Skeleton className="w-2/3" /></div>}
    {table && <div className="flex h-(--size-element-md) items-center border-y border-border-subtle px-3"><Skeleton className="h-4 w-20" /></div>}
    <div className={table ? "" : "px-4"}>
      {rows.map(([term, value], index) => <div key={index} data-skeleton-row className={table
        ? "flex h-(--size-row-default) items-center justify-between gap-3 border-b border-border-subtle px-3 last:border-b-0"
        : "flex flex-col gap-1 border-t border-border-subtle py-3 first:border-t-0 sm:flex-row sm:gap-6"}>
        {table ? <Skeleton className={term} /> : <div className="shrink-0 sm:w-36"><Skeleton className={term} /></div>}
        <Skeleton className={value} />
      </div>)}
    </div>
  </div>;
}
