import type { Runner } from "@/gen/jidoka/v1/runners_pb";
import { Code } from "@/components/ui/code";
import { timestampISO } from "@/lib/timestamp";
import { cn, focusRing } from "@/lib/utils";
import { AgentBadges } from "../agent-badge";
import { jobHref } from "../routes";
import { elapsed } from "./fleet";

// RunnerJobs is the work a runner holds: each job, the step it is on, the
// agents that step runs and how long the job has run.
export function RunnerJobs({ runner, now }: { runner: Runner; now?: number }) {
  return <ul aria-label={`Jobs on ${runner.name}`} className="flex flex-col border-l border-border-subtle">
    {runner.jobs.map(job => <li key={job.runId} data-runner-job={job.jobId} className="flex min-h-(--size-row-compact) flex-wrap items-center gap-x-3 gap-y-1 py-1 pl-3 text-sm">
      <a href={jobHref(job.jobId)} className={cn("min-w-0 flex-1 rounded-inner text-text-primary underline-offset-2 hover:underline max-sm:basis-full", focusRing)}>{job.title || job.jobId}</a>
      {job.step && <Code>{job.step}</Code>}
      <AgentBadges agents={job.agents} className="shrink-0" />
      <time dateTime={timestampISO(job.startedAt)} className="shrink-0 text-xs text-text-tertiary tabular-nums">{elapsed(job.startedAt, now)}</time>
    </li>)}
  </ul>;
}
