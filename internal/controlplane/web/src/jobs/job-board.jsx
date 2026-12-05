import React from "react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Code } from "@/components/ui/code";
import { timestampMillis } from "@/lib/timestamp";
import { cn, focusRing } from "@/lib/utils";
import { AgentBadges } from "../agent-badge.jsx";
import { relativeTime, useNow } from "../display.jsx";
import { boardColumns, boardDoneLimit, boardOf, formatDuration } from "../jobs.js";
import { PRChip } from "../pr-chip.jsx";
import { RiskBadge } from "../risk-badge.jsx";
import { jobHref } from "../routes.js";
import { Source } from "../source-mark.jsx";
import { JobStatus, needsPerson } from "./job-status.jsx";

// A card's title link covers the whole card; the links inside it (the source,
// the pull request) sit above that cover so they can still be clicked.
export const coverLink = cn("font-medium text-text-primary underline-offset-2 after:absolute after:inset-0 after:content-[''] hover:underline", focusRing);
export const aboveCover = "[&_a]:relative [&_a]:z-10";

// pipelineOf is the pipeline a job runs, by the name it was started with.
export function pipelineOf(ticket) {
  return ticket.pipeline || ticket.preset || ticket.agent || "";
}

export function PipelineBadge({ ticket }) {
  const name = pipelineOf(ticket);
  if (!name) return null;
  return <Badge data-pipeline className="font-mono font-normal" title={`Pipeline: ${name}`}>{name}</Badge>;
}

// NowDoing is the step a running job is on, how long it has been on it, and
// the last thing its agent did.
function NowDoing({ job, now }) {
  const since = timestampMillis(job.stepStartedAt ?? job.startedAt);
  return <div data-now-doing className="flex min-w-0 flex-col gap-1 border-t border-border-subtle pt-2 text-xs text-text-secondary">
    {job.step && <p className="flex items-center gap-2">
      <Code data-step>{job.step}</Code>
      {Number.isFinite(since) && <span data-elapsed className="tabular-nums">{formatDuration(now - since)}</span>}
    </p>}
    <AgentBadges agents={job.agents} />
    {job.action && <p data-action className="truncate font-mono" title={job.action}>{job.action}</p>}
  </div>;
}

function JobCard({ ticket, state, progress, now }) {
  const attention = needsPerson(state);
  return <li data-job-card={ticket.id} data-state={state} className={cn(
    "relative flex min-w-0 flex-col gap-2 rounded-container border border-border-subtle p-3 shadow-(--shadow-low)",
    "transition-colors duration-(--duration-fast) ease-standard hover:border-border-strong",
    attention ? "bg-(--status-attention-tint)" : "bg-background-surface",
  )}>
    <div className={cn("flex min-w-0 items-center justify-between gap-3 text-xs text-text-secondary", aboveCover)}>
      <span className="flex min-w-0 items-center gap-2"><Source source={ticket.source} compact /><span className="truncate">{ticket.repo}</span></span>
      <time className="shrink-0 tabular-nums" dateTime={ticket.updated_at} title={ticket.updated_at}>{relativeTime(ticket.updated_at, now)}</time>
    </div>
    <a data-job-title className={cn(coverLink, "text-base text-pretty [overflow-wrap:anywhere]")} href={jobHref(ticket.id)}>{ticket.title || ticket.id}</a>
    {state === "running" && progress && (progress.step || progress.action) && <NowDoing job={progress} now={now} />}
    <div data-job-badges className={cn("flex min-w-0 flex-wrap items-center gap-1", aboveCover)}>
      <JobStatus state={state} ticket={ticket} />
      <PipelineBadge ticket={ticket} />
      <PRChip ticket={ticket} />
      <RiskBadge ticket={ticket} />
    </div>
  </li>;
}

// JobBoard shows the same jobs as columns, so what is waiting and what is
// running can be read at a glance. Done is capped to the 20 most recent jobs.
export function JobBoard({ tickets, running, progress, doneTotal, onViewList }) {
  const board = boardOf(tickets, running, { doneLimit: boardDoneLimit });
  const totalDone = typeof doneTotal === "number" ? Math.max(doneTotal, board.done.length) : board.doneTotal;
  const cappedDone = totalDone > board.done.length;
  const now = useNow(board.running.length > 0);
  return <div className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-4">
    {boardColumns.map(column => {
      const cards = board[column.key];
      const count = column.key === "done" ? totalDone : cards.length;
      return <section key={column.key} data-board-column={column.key} aria-labelledby={`board-${column.key}`} className="flex min-w-0 flex-col gap-2">
        <h2 id={`board-${column.key}`} className="flex h-(--size-element-md) items-center justify-between gap-2 border-b border-border-subtle text-sm font-medium text-text-primary">
          <span>{column.label}</span>
          <span data-board-count className="font-normal text-text-secondary tabular-nums">{count}</span>
        </h2>
        {cards.length
          ? <ul className="flex flex-col gap-2">{cards.map(job => <JobCard key={job.ticket.id} {...job} progress={progress.get(job.ticket.id)} now={now} />)}</ul>
          : <p className="flex h-(--size-row-default) items-center rounded-container border border-dashed border-border-subtle px-3 text-sm text-text-secondary">None</p>}
        {column.key === "done" && cappedDone && <div className="flex flex-wrap items-center justify-between gap-2 text-sm text-text-secondary">
          <span data-board-summary className="tabular-nums">Showing {cards.length} of {totalDone}</span>
          <Button variant="ghost" size="sm" onClick={onViewList}>View all in List</Button>
        </div>}
      </section>;
    })}
  </div>;
}
