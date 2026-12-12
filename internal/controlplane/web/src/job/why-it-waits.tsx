import React, { useId } from "react";
import { Button } from "@/components/ui/button";
import { PanelSection } from "@/components/ui/panel";
import { StatusIcon } from "@/components/ui/status-icon";
import { TextLink } from "@/components/ui/text-link";
import type { QueueWait } from "@/gen/jidoka/v1/jobs_pb";
import { cn } from "@/lib/utils";
import { clockTime, waitRows } from "./wait";

// Reasons lists what holds a queued job back, each with its fix. A reason a
// person has to clear carries the attention lamp, and one that clears by
// itself the queued one.
function Reasons({ wait, compact }: { wait?: QueueWait; compact: boolean }) {
  const rows = waitRows(wait);
  if (!rows.length) return <p data-wait-clear className={cn("text-pretty text-text-primary", compact ? "text-sm" : "text-base")}>Nothing holds it back. A runner takes it within seconds.</p>;
  return <ul className="flex min-w-0 flex-col gap-3">
    {rows.map(row => <li key={row.kind} data-wait-reason={row.kind} className="flex min-w-0 items-start gap-2">
      <span className="flex h-5 shrink-0 items-center"><StatusIcon state={row.act ? "attention" : "queued"} className={compact ? "size-(--size-icon-sm)" : undefined} /></span>
      <div className="flex min-w-0 flex-col gap-1">
        <p className={cn("text-pretty [overflow-wrap:anywhere] text-text-primary", compact ? "text-sm" : "text-base")}>{row.says}</p>
        {row.fix && <p className="text-sm text-pretty text-text-secondary">{row.fix}</p>}
      </div>
    </li>)}
  </ul>;
}

// failsAtLine says when a job no runner has taken fails, when its run has a
// queue timeout.
function failsAtLine(wait?: QueueWait): string {
  const at = clockTime(wait?.failsAt);
  return at ? `If no runner takes it by ${at}, the job fails` : "";
}

// WhyItWaits is what a queued job waits for, in the job page's decisions: one
// row for each thing that holds it back, then the way to the runners and when
// the job fails if none takes it.
export function WhyItWaits({ wait }: { wait?: QueueWait }) {
  const headingId = useId();
  const failsAt = failsAtLine(wait);
  return <section data-why-it-waits aria-labelledby={headingId} className="min-w-0 rounded-container border border-border-subtle bg-background-surface shadow-(--shadow-low)">
    <header className="flex min-h-(--size-row-default) items-center gap-2 border-b border-border-subtle px-4 py-2">
      <StatusIcon state="queued" />
      <h2 id={headingId} className="text-md font-medium text-text-primary">Why it waits</h2>
    </header>
    <PanelSection>
      <Reasons wait={wait} compact={false} />
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <Button asChild size="sm"><a href="#/runners">See runners</a></Button>
        {failsAt && <p data-wait-fails-at className="text-sm text-text-secondary">{failsAt}</p>}
      </div>
    </PanelSection>
  </section>;
}

// WhyItWaitsCompact is WhyItWaits beside the jobs list: the same reasons under
// a smaller heading, with no panel of its own.
export function WhyItWaitsCompact({ wait }: { wait?: QueueWait }) {
  const headingId = useId();
  const failsAt = failsAtLine(wait);
  return <section data-why-it-waits aria-labelledby={headingId} className="flex min-w-0 flex-col gap-2">
    <h3 id={headingId} className="text-sm font-medium text-text-primary">Why it waits</h3>
    <Reasons wait={wait} compact />
    <p className="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm text-text-secondary">
      <TextLink href="#/runners">See runners</TextLink>
      {failsAt && <span data-wait-fails-at>{failsAt}</span>}
    </p>
  </section>;
}
