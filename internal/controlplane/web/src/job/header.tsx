import React, { type ReactNode } from "react";
import { ArrowLeft } from "lucide-react";
import { StatusBadge } from "@/components/ui/badge";
import { Code } from "@/components/ui/code";
import { CopyButton } from "@/components/ui/copy-button";
import type { Job } from "@/gen/jidoka/v1/jobs_pb";
import { cn, focusRing } from "@/lib/utils";
import type { JobStateName } from "../jobs";
import { jobAndon } from "./states";

// BackToJobs is the way back to the list, above every state of the page.
export function BackToJobs() {
  return <a href="#/jobs" className={cn("inline-flex w-fit items-center gap-1 rounded-element text-sm text-text-secondary hover:text-text-primary", "[&_svg]:size-(--size-icon-sm)", focusRing)}>
    <ArrowLeft aria-hidden="true" />Jobs
  </a>;
}

// JobHeader is the job's title, its ID to copy, its state and what a person
// may do to it. The state badge leads the actions, so a stopped job says so
// beside its title.
export function JobHeader({ job, state, children }: { job: Job; state: JobStateName; children?: ReactNode }) {
  const { state: andon, label, icon } = jobAndon(state, job);
  return <header data-job-head className="flex min-w-0 flex-col gap-3 md:flex-row md:items-start md:justify-between md:gap-6">
    <div className="flex min-w-0 flex-col gap-1">
      <h1 className="text-xl font-semibold text-balance break-words text-text-primary">{job.title || job.id}</h1>
      {job.id && <p data-job-id className="flex items-center gap-1 text-sm text-text-secondary">
        <Code>{job.id}</Code>
        <CopyButton key={job.id} value={job.id} label={`Copy job ID ${job.id}`} />
      </p>}
    </div>
    <div data-job-actions className="flex min-w-0 shrink-0 flex-wrap items-center gap-2 md:justify-end">
      <StatusBadge state={andon} icon={icon}>{label}</StatusBadge>
      {children}
    </div>
  </header>;
}
