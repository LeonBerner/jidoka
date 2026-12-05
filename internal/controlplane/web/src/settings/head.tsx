import type { ReactNode } from "react";
import { RefreshCw } from "lucide-react";
import { Skeleton } from "@/components/ui/skeleton";

// SettingsHead is a Settings page's title, the one line under it that says
// where things stand, and the page's actions. The line keeps its height while
// the page loads and has nothing to say yet, so nothing below it moves.
// Refreshing shows a still icon: only a running job moves.
export function SettingsHead({ title, sub, loading = false, refreshing = false, actions = null }: { title: string; sub?: string | false | null; loading?: boolean; refreshing?: boolean; actions?: ReactNode }) {
  return <header className="flex min-w-0 flex-wrap items-start justify-between gap-x-4 gap-y-2">
    <div className="flex min-w-0 flex-col gap-1">
      <div className="flex items-center gap-2">
        <h1 className="text-lg font-semibold text-balance text-text-primary">{title}</h1>
        {refreshing && <span data-settings-refresh role="status" aria-label={`Refreshing ${title}`} className="inline-flex text-text-tertiary">
          <RefreshCw className="size-(--size-icon-sm)" aria-hidden="true" />
        </span>}
      </div>
      <p data-settings-sub aria-hidden={sub ? undefined : true} className="min-h-(--text-sm--line-height) text-sm text-pretty text-text-secondary">
        {sub || (loading && <Skeleton className="w-56 max-w-full" />)}
      </p>
    </div>
    {!loading && actions && <div className="flex min-w-0 flex-wrap items-center gap-2">{actions}</div>}
  </header>;
}
