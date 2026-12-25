import React, { type ReactNode } from "react";
import { StatusBadge } from "@/components/ui/badge";
import { Notice } from "@/components/ui/notice";
import { StatusIcon } from "@/components/ui/status-icon";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow, TableRowHead } from "@/components/ui/table";
import { TextLink } from "@/components/ui/text-link";
import { PullRequestState, type ComparedJob, type Job, type PullRequest } from "@/gen/jidoka/v1/jobs_pb";
import { durationMillis } from "@/shared/timestamp";
import type { AgentChoice } from "@/shared/agents";
import { harnessLabel, useHarnesses, type Harnesses } from "@/shared/harnesses";
import { formatDuration, jobState, mergeGateRisk } from "@/shared/jobs";
import { PRChip } from "@/components/pr-chip";
import { RiskBadge } from "@/components/risk-badge";
import { jobHref } from "@/routes";
import { spend } from "@/shared/step-log";
import { Section } from "@/components/section";
import { jobAndon } from "@/components/job-states";
import { checksLine } from "./work";

const none = "None";

export function runsWith(harnesses: Harnesses, { options }: AgentChoice): string {
  return [options?.harness && harnessLabel(harnesses, options.harness), options?.model, options?.effort].filter(Boolean).join(", ") || "Pipeline default";
}

const measures: { label: string; of: (row: ComparedJob, job: Job, harnesses: Harnesses) => ReactNode }[] = [
  { label: "Runs with", of: (_, job, harnesses) => runsWith(harnesses, job) },
  {
    label: "State",
    of: (_, job) => {
      const { state, label, icon } = jobAndon(jobState(job), job);
      return <StatusBadge state={state} icon={icon}>{label}</StatusBadge>;
    },
  },
  { label: "Pull request", of: (_, job) => job.pullRequest ? <PRChip job={job} /> : none },
  { label: "Merge gate risk", of: (_, job) => mergeGateRisk(job) ? <RiskBadge job={job} /> : none },
  {
    label: "Checks",
    of: ({ checks }, job) => {
      const line = checksLine(checks);
      if (line) return <span className="inline-flex items-center gap-1"><StatusIcon state={line.state} />{line.text}</span>;
      return job.pullRequest?.state === PullRequestState.OPEN ? "Not known" : "No open pull request";
    },
  },
  { label: "Files changed", of: ({ change }) => change ? String(change.files) : none },
  { label: "Lines changed", of: ({ change }) => change ? `+${change.additions} −${change.deletions}` : none },
  { label: "Run time", of: ({ figures }) => formatDuration(durationMillis(figures?.elapsed) || undefined) || none },
  { label: "Spend", of: ({ figures }) => (figures && spend(figures)) || none },
];

export function Compared({ compared, jobId }: { compared: ComparedJob[]; jobId: string }) {
  const harnesses = useHarnesses();
  const rows = compared.flatMap(row => row.job ? [{ row, job: row.job }] : []);
  return <Section title="Jobs for the same work" data-compared>
    <Table label="Jobs for the same work">
      <TableHeader className="static">
        <TableRow>
          <TableHead><span className="sr-only">Measure</span></TableHead>
          {rows.map(({ job }) => <TableHead key={job.id} data-compared-job={job.id}>
            {job.id === jobId ? "This job" : <TextLink href={jobHref(job.id)} className="font-mono">{job.id}</TextLink>}
          </TableHead>)}
        </TableRow>
      </TableHeader>
      <TableBody>{measures.map(({ label, of }) => <TableRow key={label}>
        <TableRowHead className="font-normal whitespace-nowrap text-text-secondary">{label}</TableRowHead>
        {rows.map(({ row, job }) => <TableCell key={job.id} className="whitespace-nowrap">{of(row, job, harnesses)}</TableCell>)}
      </TableRow>)}</TableBody>
    </Table>
  </Section>;
}

export function leftOpen(compared: ComparedJob[]): { merged: PullRequest; open: PullRequest[] } | undefined {
  const pulls = compared.flatMap(({ job }) => job?.pullRequest ? [job.pullRequest] : []);
  const merged = pulls.find(pull => pull.state === PullRequestState.MERGED);
  const open = pulls.filter(pull => pull.state === PullRequestState.OPEN);
  return merged && open.length ? { merged, open } : undefined;
}

export function OtherPullRequests({ merged, open }: { merged: PullRequest; open: PullRequest[] }) {
  return <Notice state="attention" data-other-pull-request>
    Pull request #{merged.number} merged, and {open.map((pull, index) => <React.Fragment key={pull.number}>
      {index > 0 && (index === open.length - 1 ? " and " : ", ")}
      <TextLink href={pull.url} external>#{pull.number}</TextLink>
    </React.Fragment>)} for the same work {open.length === 1 ? "is" : "are"} still open. Do you still need {open.length === 1 ? "it" : "them"}? If not, close {open.length === 1 ? "it" : "them"}.
  </Notice>;
}
