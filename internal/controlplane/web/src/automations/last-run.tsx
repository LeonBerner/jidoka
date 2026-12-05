import { cn, focusRing } from "@/lib/utils";
import type { Automation } from "@/gen/jidoka/v1/automations_pb";
import { timestampISO } from "@/lib/timestamp";
import { relativeTime } from "../display";
import { jobState } from "../jobs";
import { JobStatus } from "../jobs/job-status";
import { jobHref } from "../routes";

// LastRun is the job the automation started last: its state and age, a link to
// it, and below them what it reported, cut to a line. It has none until the
// automation has run.
export function LastRun({ automation, now }: { automation: Automation; now?: number }) {
  const last = automation.lastJob;
  if (!last?.job) return <span className="text-text-tertiary">Never</span>;
  const { job, outcome } = last;
  const at = job.updatedAt ?? job.createdAt;
  return <div className="flex min-w-0 flex-col gap-1">
    <a data-last-run href={jobHref(job.id)} className={cn("inline-flex w-fit items-center gap-2 rounded-inner text-text-secondary hover:text-text-primary", focusRing)}>
      <JobStatus state={jobState(job)} job={job} />
      <time dateTime={timestampISO(at)} title={timestampISO(at)} className="whitespace-nowrap tabular-nums">{relativeTime(at, now)}</time>
    </a>
    {outcome && <span className="max-w-(--size-prose) truncate text-xs text-text-tertiary md:max-w-64" title={outcome}>{outcome}</span>}
  </div>;
}
