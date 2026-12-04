import React from "react";
import { Code } from "@/components/ui/code";
import { cn, focusRing } from "@/lib/utils";
import { AgentBadges } from "../agent-badge.jsx";
import { jobHref } from "../routes.js";
import { elapsed } from "./fleet.js";

// RunnerJobs is the work a runner holds: each job, the step it is on, the
// agents that step runs and how long the job has run.
export function RunnerJobs({ runner, now }) {
  return <ul aria-label={`Jobs on ${runner.name}`} className="flex flex-col border-l border-border-subtle">
    {runner.jobs.map(job => <li key={job.run_id} data-runner-job={job.ticket_id} className="flex min-h-(--size-row-compact) flex-wrap items-center gap-x-3 gap-y-1 py-1 pl-3 text-sm">
      <a href={jobHref(job.ticket_id)} className={cn("min-w-0 flex-1 rounded-inner text-text-primary underline-offset-2 hover:underline max-sm:basis-full", focusRing)}>{job.title || job.ticket_id}</a>
      {job.step && <Code>{job.step}</Code>}
      <AgentBadges agents={job.agents} className="shrink-0" />
      <time dateTime={job.started_at} className="shrink-0 text-xs text-text-tertiary tabular-nums">{elapsed(job.started_at, now)}</time>
    </li>)}
  </ul>;
}
