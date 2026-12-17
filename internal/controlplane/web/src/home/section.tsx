import type { ReactNode } from "react";
import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { Skeleton } from "@/components/ui/skeleton";
import type { AndonState } from "@/components/ui/status";
import type { Job } from "@/gen/jidoka/v1/jobs_pb";
import { timestampISO } from "@/lib/timestamp";
import { cn, focusRing } from "@/lib/utils";
import { relativeTime } from "../display";
import { jobHref } from "../routes";

export function HomeSection({ id, title, count, action, children }: { id: string; title: string; count?: number; action?: ReactNode; children: ReactNode }) {
  return <section aria-labelledby={id} className="flex min-w-0 flex-col gap-3">
    <div className="flex items-baseline gap-3">
      <h2 id={id} className="text-md font-medium text-balance">
        {title}
        {count !== undefined && <span className="ml-2 text-sm font-normal text-text-tertiary tabular-nums">{count}</span>}
      </h2>
      {action && <span className="ml-auto text-sm">{action}</span>}
    </div>
    {children}
  </section>;
}

export function Rows({ label, children }: { label: string; children: ReactNode }) {
  return <div role="list" aria-label={label} className="min-w-0 divide-y divide-border-subtle rounded-container border border-border-subtle bg-background-surface">{children}</div>;
}

// stretched spreads the link over its row, for a row with nothing else to
// press.
export function titleLink(stretched = false) {
  return cn("min-w-0 truncate rounded-inner font-medium text-text-primary underline-offset-2 hover:underline", stretched && "after:absolute after:inset-0", focusRing);
}

export function JobTitle({ job, id, at, now, stretched = false }: { job: Job; id?: string; at: Timestamp | undefined; now: number; stretched?: boolean }) {
  const when = timestampISO(at);
  return <div className="flex min-w-0 items-baseline gap-3">
    <a id={id} href={jobHref(job.id)} className={titleLink(stretched)}>{job.title || job.id}</a>
    {when && <time dateTime={when} title={when} className="ml-auto shrink-0 text-xs text-text-tertiary tabular-nums">{relativeTime(at, now)}</time>}
  </div>;
}

export function Meta({ children }: { children: ReactNode[] }) {
  const parts = children.filter(Boolean);
  return <p className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-xs text-text-secondary">
    {parts.map((part, index) => <span key={index} className="flex min-w-0 items-center gap-2">
      {index > 0 && <span aria-hidden="true" className="text-text-tertiary">·</span>}
      {part}
    </span>)}
  </p>;
}

const stateWords: Record<AndonState, string> = {
  stopped: "text-(--status-stopped-fg)",
  attention: "text-(--status-attention-fg)",
  running: "text-(--status-running-fg)",
  queued: "text-(--status-queued-fg)",
  done: "text-(--status-done-fg)",
  cancelled: "text-(--status-cancelled-fg)",
};

// StateWord goes with the state's icon at the start of the row.
export function StateWord({ state, children }: { state: AndonState; children: ReactNode }) {
  return <span className={stateWords[state]}>{children}</span>;
}

export function RowsSkeleton({ label, rows = 2 }: { label: string; rows?: number }) {
  return <div aria-busy="true" className="flex flex-col gap-2">
    <span className="sr-only">{label}</span>
    {Array.from({ length: rows }, (_, row) => <Skeleton key={row} shape="row" />)}
  </div>;
}
