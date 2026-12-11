import type { ReactNode } from "react";
import { useQuery } from "@connectrpc/connect-query";
import { Skeleton } from "@/components/ui/skeleton";
import { TableCell } from "@/components/ui/table";
import { InsightsService } from "@/gen/jidoka/v1/insights_pb";
import { cn } from "@/lib/utils";
import { statsView } from "../stats";
import { factoryDays } from "./factory";

// useFigures reads what the Factory pages say about how each pipeline and
// agent did: GetStats over factoryDays, every repository.
export function useFigures() {
  return useQuery(InsightsService.method.getStats, { days: factoryDays }, { select: statsView });
}

// FactoryPage frames one of the Factory's pages: read top to bottom, so
// capped at the page's width and centred, under its title, the line that
// says what it holds, and its action.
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

// FigureCell is one figure in a table row: its words once GetStats has
// answered, a bar while it is on its way, and nothing when it failed, which
// the page's error says.
export function FigureCell({ value, loading, className }: { value?: string; loading: boolean; className?: string }) {
  return <TableCell data-figure aria-busy={(value === undefined && loading) || undefined} className={cn("text-right whitespace-nowrap", className)}>
    {value ?? (loading && <Skeleton className="ml-auto w-12" />)}
  </TableCell>;
}
