import type { ReactNode } from "react";
import { useQuery } from "@connectrpc/connect-query";
import { Skeleton } from "@/components/ui/skeleton";
import { TableCell } from "@/components/ui/table";
import { InsightsService } from "@/gen/jidoka/v1/insights_pb";
import { cn } from "@/lib/utils";
import { statsView } from "../stats";
import { factoryDays } from "./factory";

export function useFigures() {
  return useQuery(InsightsService.method.getStats, { days: factoryDays }, { select: statsView });
}

// The page is read top to bottom, so it is capped at the page's width and
// centred.
export function FactoryPage({ page, title, sub, action, children }: { page: string; title: ReactNode; sub?: ReactNode; action?: ReactNode; children: ReactNode }) {
  return <div data-page={page} className="mx-auto flex w-full max-w-(--size-page) min-w-0 flex-col gap-6 px-4 pt-6 pb-12 md:px-8">
    <header className="flex min-w-0 flex-wrap items-start justify-between gap-x-4 gap-y-3">
      <div className="flex min-w-0 flex-col gap-1">
        <h1 className="text-lg font-medium text-balance [overflow-wrap:anywhere]">{title}</h1>
        {sub && <div className="max-w-(--size-prose) text-sm text-pretty text-text-secondary">{sub}</div>}
      </div>
      {action}
    </header>
    {children}
  </div>;
}

// A figure that failed to load shows nothing, since the page's error says so.
export function FigureCell({ value, loading, className }: { value?: string; loading: boolean; className?: string }) {
  return <TableCell data-figure aria-busy={(value === undefined && loading) || undefined} className={cn("text-right whitespace-nowrap", className)}>
    {value ?? (loading && <Skeleton className="ml-auto w-12" />)}
  </TableCell>;
}
