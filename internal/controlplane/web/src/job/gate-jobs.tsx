import React from "react";
import { Code } from "@/components/ui/code";
import { StatusIcon } from "@/components/ui/status-icon";
import type { GateTrigger, PlannedJob } from "@/gen/jidoka/v1/jobs_pb";
import { cn, focusRing } from "@/lib/utils";

function countJobs(jobs: PlannedJob[]): number {
  return jobs.reduce((total, job) => total + 1 + countJobs(job.onPr) + countJobs(job.onMerge), 0);
}

function Planned({ job, path }: { job: PlannedJob; path: string }) {
  const vars = Object.entries(job.vars).sort(([a], [b]) => a.localeCompare(b));
  return <li data-planned-job={path} className="flex min-w-0 flex-col gap-2">
    <p className="flex min-w-0 flex-wrap items-baseline gap-x-3 gap-y-1">
      <span className="font-mono text-sm font-medium break-all text-text-primary">{job.repo}</span>
      {job.pipeline && <span className="text-xs text-text-secondary">Runs <Code>{job.pipeline}</Code></span>}
    </p>
    {job.title && <p className="text-sm font-medium text-pretty break-words text-text-primary">{job.title}</p>}
    {vars.length > 0 && <p className="flex min-w-0 flex-wrap gap-2 text-xs">
      {vars.map(([name, value]) => <Code key={name} className="break-all">{name}={value}</Code>)}
    </p>}
    <div data-planned-prompt tabIndex={0} aria-label={`Prompt for ${job.repo}`} className={cn("max-h-48 min-w-0 overflow-y-auto rounded-element border border-border-subtle bg-background-sunken px-3 py-2 text-sm text-pretty break-words whitespace-pre-wrap text-text-primary", focusRing)}>{job.prompt}</div>
    <Later title="When its pull request opens" jobs={job.onPr} path={`${path}.on_pr`} />
    <Later title="When its pull request merges" jobs={job.onMerge} path={`${path}.on_merge`} />
  </li>;
}

function Later({ title, jobs, path }: { title: string; jobs: PlannedJob[]; path: string }) {
  if (!jobs.length) return null;
  return <div className="flex min-w-0 flex-col gap-2 border-l border-border-subtle pl-3">
    <p className="text-xs font-medium text-text-secondary">{title}</p>
    <ol className="m-0 flex list-none flex-col gap-3 p-0">
      {jobs.map((job, index) => <Planned key={index} job={job} path={`${path}.${index + 1}`} />)}
    </ol>
  </div>;
}

// GateJobs shows the jobs each trigger step after the gate would start. It reads
// them from the file as it stood when the run paused, so a person approves what
// will start.
export function GateJobs({ triggers }: { triggers: GateTrigger[] }) {
  if (!triggers.length) return null;
  return <div data-gate-jobs className="flex min-w-0 flex-col gap-4">
    {triggers.map(trigger => {
      const count = countJobs(trigger.jobs);
      return <section key={trigger.step} data-gate-trigger={trigger.step} aria-labelledby={`gate-trigger-${trigger.step}`} className="flex min-w-0 flex-col gap-3">
        <h3 id={`gate-trigger-${trigger.step}`} className="text-sm font-medium text-text-primary">
          {trigger.missing || trigger.invalid
            ? <>Jobs <Code>{trigger.step}</Code> starts</>
            : <>Approving starts {count === 1 ? "1 job" : `${count} jobs`} from <Code>{trigger.from}</Code></>}
        </h3>
        {trigger.missing && <p className="flex min-w-0 items-start gap-2 text-sm text-pretty text-(--status-attention-fg)">
          <span className="flex h-5 shrink-0 items-center"><StatusIcon state="attention" className="size-(--size-icon-sm)" /></span>
          <span>No step has written <Code>{trigger.from}</Code> yet, so this gate cannot show the jobs <Code>{trigger.step}</Code> starts after it.</span>
        </p>}
        {trigger.invalid && <p className="flex min-w-0 items-start gap-2 text-sm text-pretty text-(--status-stopped-fg)">
          <span className="flex h-5 shrink-0 items-center"><StatusIcon state="stopped" className="size-(--size-icon-sm)" /></span>
          <span><Code>{trigger.step}</Code> will fail and start no job. {trigger.invalid}</span>
        </p>}
        {!trigger.missing && !trigger.invalid && !count && <p className="text-sm text-text-secondary"><Code>{trigger.from}</Code> lists no jobs, so <Code>{trigger.step}</Code> starts none</p>}
        {count > 0 && <ol className="m-0 flex list-none flex-col gap-4 p-0 [&>li+li]:border-t [&>li+li]:border-border-subtle [&>li+li]:pt-4">
          {trigger.jobs.map((job, index) => <Planned key={index} job={job} path={`${index + 1}`} />)}
        </ol>}
      </section>;
    })}
  </div>;
}
