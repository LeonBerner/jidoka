import { Skeleton } from "@/components/ui/skeleton";
import { cardGrid } from "./runner-card";

// Widths and slot counts vary per card, so the skeleton reads as runners and
// not as a grid of identical boxes.
const cards = [["w-28", "w-40", 2], ["w-36", "w-32", 1], ["w-24", "w-44", 3]] as const;

// RunnersSkeleton holds the fleet's cards in the shape they will take, until
// the first runners arrive.
export function RunnersSkeleton() {
  return <div data-runners-skeleton role="status" aria-busy="true">
    <span className="sr-only">Loading runners</span>
    <div aria-hidden="true" className={cardGrid}>
      {cards.map(([name, facts, slots], index) => <div key={index} data-skeleton-card className="flex flex-col gap-3 rounded-container border border-border-subtle bg-background-surface p-4">
        <div className="flex items-center gap-3">
          <Skeleton className={name} />
          <Skeleton className="ml-auto h-5 w-20" />
        </div>
        <div className="flex flex-col gap-1">
          {Array.from({ length: slots }, (_, slot) => <Skeleton key={slot} className="h-(--size-row-compact) w-full" />)}
        </div>
        <Skeleton className={facts} />
        <Skeleton className="w-24" />
      </div>)}
    </div>
  </div>;
}
