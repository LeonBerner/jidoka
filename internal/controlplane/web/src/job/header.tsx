import React, { type ReactNode } from "react";
import { StatusBadge } from "@/components/ui/badge";
import { Code } from "@/components/ui/code";
import { CopyButton } from "@/components/ui/copy-button";
import type { Job } from "@/gen/jidoka/v1/jobs_pb";
import type { JobStateName } from "../jobs";
import { jobAndon } from "./states";

// JobHeader is the job's state, its ID to copy, what a person may do to it,
// and its title. The state leads the line, so a stopped job says so first.
export function JobHeader({ job, state, children }: { job: Job; state: JobStateName; children?: ReactNode }) {
  const { state: andon, label, icon } = jobAndon(state, job);
  return <header data-job-head className="flex min-w-0 flex-col gap-3">
    <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-2">
      <StatusBadge state={andon} icon={icon}>{label}</StatusBadge>
      {job.id && <p data-job-id className="flex items-center gap-1 text-sm text-text-secondary">
        <Code>{job.id}</Code>
        <CopyButton key={job.id} value={job.id} label={`Copy job ID ${job.id}`} />
      </p>}
      <div data-job-actions className="flex min-w-0 flex-wrap items-center gap-2 sm:ml-auto sm:justify-end">{children}</div>
    </div>
    <h1 className="text-lg font-medium text-balance break-words text-text-primary">{job.title || job.id}</h1>
  </header>;
}
