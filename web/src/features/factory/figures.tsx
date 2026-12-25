import { useQuery } from "@connectrpc/connect-query";
import { Skeleton } from "@/components/ui/skeleton";
import { TableCell } from "@/components/ui/table";
import { InsightsService } from "@/gen/jidoka/v1/insights_pb";
import { cn } from "@/components/class-names";
import { statsView } from "@/shared/stats";
import { factoryDays } from "./factory";

export function useFigures() {
  return useQuery(InsightsService.method.getStats, { days: factoryDays }, { select: statsView });
}

export function FigureCell({ value, loading, className }: { value?: string; loading: boolean; className?: string }) {
  return <TableCell data-figure aria-busy={(value === undefined && loading) || undefined} className={cn("text-right whitespace-nowrap", className)}>
    {value ?? (loading && <Skeleton className="ml-auto w-12" />)}
  </TableCell>;
}
