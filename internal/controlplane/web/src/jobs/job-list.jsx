import React from "react";
import { ChevronLeft, ChevronRight } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { cn } from "@/lib/utils";
import { relativeTime } from "../display.jsx";
import { jobState } from "../jobs.js";
import { PRChip } from "../pr-chip.jsx";
import { RiskBadge } from "../risk-badge.jsx";
import { jobHref } from "../routes.js";
import { Source } from "../source-mark.jsx";
import { aboveCover, coverLink, PipelineBadge } from "./job-board.jsx";
import { JobStatus, needsPerson } from "./job-status.jsx";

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

function Updated({ ticket }) {
  return <time dateTime={ticket.updated_at} title={ticket.updated_at} className="whitespace-nowrap tabular-nums">{relativeTime(ticket.updated_at)}</time>;
}

function JobRow({ ticket, state }) {
  return <TableRow data-job-row={ticket.id} data-state={state} className={cn("relative", needsPerson(state) && "bg-(--status-attention-tint) [tbody_&]:hover:bg-(--status-attention-tint)")}>
    <TableCell data-column="status" className={column.status}><JobStatus state={state} ticket={ticket} /></TableCell>
    <TableCell data-column="title" className={cn(column.title, "max-w-0 truncate")}><a data-job-title className={coverLink} href={jobHref(ticket.id)} title={ticket.title || ticket.id}>{ticket.title || ticket.id}</a></TableCell>
    <TableCell data-column="source" className={column.source}><Source source={ticket.source} /></TableCell>
    <TableCell data-column="repo" className={cn(column.repo, "whitespace-nowrap text-text-secondary")}>{ticket.repo}</TableCell>
    <TableCell data-column="pipeline" className={column.pipeline}><PipelineBadge ticket={ticket} /></TableCell>
    <TableCell data-column="pr" className={aboveCover}><PRChip ticket={ticket} /></TableCell>
    <TableCell data-column="risk" className={column.risk}><RiskBadge ticket={ticket} /></TableCell>
    <TableCell data-column="updated" className={cn(column.updated, "text-text-secondary")}><Updated ticket={ticket} /></TableCell>
  </TableRow>;
}

// JobStack is the list on a phone: one job to a row, its title whole, then its
// state, repository and age.
function JobStack({ jobs }) {
  return <ul data-job-stack aria-label="Jobs" className="flex flex-col rounded-container border border-border-subtle bg-background-surface shadow-(--shadow-low) sm:hidden">
    {jobs.map(({ ticket, state }) => <li key={ticket.id} data-job-item={ticket.id} data-state={state} className={cn(
      "relative flex min-h-(--size-row-touch) flex-col justify-center gap-1 border-b border-border-subtle px-3 py-2 last:border-b-0",
      needsPerson(state) && "bg-(--status-attention-tint)",
    )}>
      <a className={cn(coverLink, "text-base text-pretty [overflow-wrap:anywhere]")} href={jobHref(ticket.id)}>{ticket.title || ticket.id}</a>
      <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 text-sm text-text-secondary">
        <JobStatus state={state} ticket={ticket} />
        <span className="min-w-0 [overflow-wrap:anywhere]">{ticket.repo}</span>
        <Updated ticket={ticket} />
      </div>
    </li>)}
  </ul>;
}

function Pagination({ pagination, onPrev, onNext }) {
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
export function JobList({ jobs, running, pagination, onPrev, onNext }) {
  const rows = jobs.map(ticket => ({ ticket, state: jobState(ticket, running.has(ticket.id)) }));
  const showPagination = pagination && (pagination.totalPages > 1 || pagination.hasPrev || pagination.hasNext);
  return <>
    <Table label="Jobs" className="max-sm:hidden">
      <TableHeader>
        <TableRow>{listColumns.map(item => <TableHead key={item.key} data-column={item.key} className={item.className}>{item.label}</TableHead>)}</TableRow>
      </TableHeader>
      <TableBody>{rows.map(row => <JobRow key={row.ticket.id} {...row} />)}</TableBody>
    </Table>
    <JobStack jobs={rows} />
    {showPagination && <Pagination pagination={pagination} onPrev={onPrev} onNext={onNext} />}
  </>;
}
