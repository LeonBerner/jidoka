import { Skeleton } from "@/components/ui/skeleton";
import { cn } from "@/lib/utils";

// TableSkeleton holds a flush table's place while it loads: its head, then
// rows of the same height and columns, hidden on the screens the table hides
// them on. Each column is [className for the cell, className for its bar].
export function TableSkeleton({ label, columns, rows = 2 }: { label: string; columns: string[][]; rows?: number }) {
  return <div data-settings-skeleton role="status" aria-busy="true">
    <span className="sr-only">{label}</span>
    <div aria-hidden="true">
      <div className="flex h-(--size-element-md) items-center gap-6 border-b border-border-subtle px-3">
        {columns.map(([cell], index) => <span key={index} className={cn("flex-1", cell)}><Skeleton className="h-4 w-16" /></span>)}
      </div>
      {Array.from({ length: rows }, (_, row) => <div key={row} data-skeleton-row className="flex h-(--size-row-default) items-center gap-6 border-b border-border-subtle px-3 last:border-b-0">
        {columns.map(([cell, bar], index) => <span key={index} className={cn("flex flex-1 items-center", cell)}><Skeleton className={bar} /></span>)}
      </div>)}
    </div>
  </div>;
}
