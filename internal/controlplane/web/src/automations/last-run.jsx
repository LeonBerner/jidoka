import React from "react";
import { cn, focusRing } from "@/lib/utils";
import { relativeTime } from "../display.jsx";
import { jobState } from "../jobs.js";
import { JobStatus } from "../jobs/job-status.jsx";
import { jobHref } from "../routes.js";

// LastRun is the job the automation started last: its state and age, a link to
// it, and below them what it reported, cut to a line. It has none until the
// automation has run.
export function LastRun({ automation, running, now }) {
  const last = automation.last_ticket;
  if (!last) return <span className="text-text-tertiary">Never</span>;
  const at = last.updated_at || last.created_at;
  return <div className="flex min-w-0 flex-col gap-1">
    <a data-last-run href={jobHref(last.id)} className={cn("inline-flex w-fit items-center gap-2 rounded-inner text-text-secondary hover:text-text-primary", focusRing)}>
      <JobStatus state={jobState(last, running.has(last.id))} ticket={last} />
      <time dateTime={at} title={at} className="whitespace-nowrap tabular-nums">{relativeTime(at, now)}</time>
    </a>
    {last.outcome && <span className="max-w-(--size-prose) truncate text-xs text-text-tertiary md:max-w-64" title={last.outcome}>{last.outcome}</span>}
  </div>;
}
