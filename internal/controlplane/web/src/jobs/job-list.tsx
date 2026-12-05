import { ChevronLeft, ChevronRight } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import type { Job } from "@/gen/jidoka/v1/jobs_pb";
import { timestampISO } from "@/lib/timestamp";
import { cn } from "@/lib/utils";
import { relativeTime } from "../display";
import { jobState, paginationOf, type JobStateName } from "../jobs";
import { PRChip } from "../pr-chip";
import { RiskBadge } from "../risk-badge";
import { jobHref } from "../routes";
import { Source } from "../source-mark";
import { aboveCover, coverLink, PipelineBadge } from "./job-board";
import { JobStatus, needsPerson } from "./job-status";

// The columns of the jobs table, and from which width each shows. The state
// leads every row, so the column of badges is what the eye runs down.
export const listColumns = [
  { key: "status", label: "Status" },
  { key: "title", label: "Job", className: "w-full" },
  { key: "source", label: "Source", className: "max-lg:hidden" },
  { key: "repo", label: "Repository", className: "max-md:hidden" },
  { key: "pipeline", label: "Pipeline", className: "max-xl:hidden" },
  { key: "pr", label: "PR" },
  { key: "risk", label: "Risk", className: "max-md:hidden" },
  { key: "updated", label: "Updated", className: "text-right" },
];

const column = Object.fromEntries(listColumns.map(item => [item.key, item.className]));

function Updated({ job }: { job: Job }) {
  return <time dateTime={timestampISO(job.updatedAt)} title={timestampISO(job.updatedAt)} className="whitespace-nowrap tabular-nums">{relativeTime(job.updatedAt)}</time>;
}

type Row = { job: Job; state: JobStateName };

function JobRow({ job, state }: Row) {
  return <TableRow data-job-row={job.id} data-state={state} className={cn("relative", needsPerson(state) && "bg-(--status-attention-tint) [tbody_&]:hover:bg-(--status-attention-tint)")}>
    <TableCell data-column="status" className={column.status}><JobStatus state={state} job={job} /></TableCell>
    <TableCell data-column="title" className={cn(column.title, "max-w-0 truncate")}><a data-job-title className={coverLink} href={jobHref(job.id)} title={job.title || job.id}>{job.title || job.id}</a></TableCell>
    <TableCell data-column="source" className={column.source}><Source source={job.source} /></TableCell>
    <TableCell data-column="repo" className={cn(column.repo, "whitespace-nowrap text-text-secondary")}>{job.repository}</TableCell>
    <TableCell data-column="pipeline" className={column.pipeline}><PipelineBadge job={job} /></TableCell>
    <TableCell data-column="pr" className={aboveCover}><PRChip job={job} /></TableCell>
    <TableCell data-column="risk" className={column.risk}><RiskBadge job={job} /></TableCell>
    <TableCell data-column="updated" className={cn(column.updated, "text-text-secondary")}><Updated job={job} /></TableCell>
  </TableRow>;
}

// JobStack is the list on a phone: one job to a row, its title whole, then its
// state, repository and age.
function JobStack({ rows }: { rows: Row[] }) {
  return <ul data-job-stack aria-label="Jobs" className="flex flex-col rounded-container border border-border-subtle bg-background-surface shadow-(--shadow-low) sm:hidden">
    {rows.map(({ job, state }) => <li key={job.id} data-job-item={job.id} data-state={state} className={cn(
      "relative flex min-h-(--size-row-touch) flex-col justify-center gap-1 border-b border-border-subtle px-3 py-2 last:border-b-0",
      needsPerson(state) && "bg-(--status-attention-tint)",
    )}>
      <a className={cn(coverLink, "text-base text-pretty [overflow-wrap:anywhere]")} href={jobHref(job.id)}>{job.title || job.id}</a>
      <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 text-sm text-text-secondary">
        <JobStatus state={state} job={job} />
        <span className="min-w-0 [overflow-wrap:anywhere]">{job.repository}</span>
        <Updated job={job} />
      </div>
    </li>)}
  </ul>;
}

type PageInfo = ReturnType<typeof paginationOf>;

function Pagination({ pagination, onPrev, onNext }: { pagination: PageInfo; onPrev: () => void; onNext: () => void }) {
  return <nav aria-label="Jobs pages" className="flex flex-wrap items-center justify-between gap-3 text-sm text-text-secondary">
    <span data-pagination-summary className="tabular-nums">Showing {pagination.start} to {pagination.end} of {pagination.total}</span>
    <div className="flex items-center gap-3">
      <Button size="sm" disabled={!pagination.hasPrev} onClick={onPrev}><ChevronLeft aria-hidden="true" />Previous</Button>
      <span data-pagination-page className="whitespace-nowrap tabular-nums">Page {pagination.page} of {pagination.totalPages}</span>
      <Button size="sm" disabled={!pagination.hasNext} onClick={onNext}>Next<ChevronRight aria-hidden="true" /></Button>
    </div>
  </nav>;
}

// JobList is the jobs newest first: a table from a small tablet up, a stack of
// rows on a phone, and the pages under both.
export function JobList({ jobs, pagination, onPrev, onNext }: { jobs: Job[]; pagination: PageInfo; onPrev: () => void; onNext: () => void }) {
  const rows = jobs.map(job => ({ job, state: jobState(job) }));
  const showPagination = pagination && (pagination.totalPages > 1 || pagination.hasPrev || pagination.hasNext);
  return <>
    <Table label="Jobs" className="max-sm:hidden">
      <TableHeader>
        <TableRow>{listColumns.map(item => <TableHead key={item.key} data-column={item.key} className={item.className}>{item.label}</TableHead>)}</TableRow>
      </TableHeader>
      <TableBody>{rows.map(row => <JobRow key={row.job.id} {...row} />)}</TableBody>
    </Table>
    <JobStack rows={rows} />
    {showPagination && <Pagination pagination={pagination} onPrev={onPrev} onNext={onNext} />}
  </>;
}
