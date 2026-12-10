import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Code } from "@/components/ui/code";
import type { Job } from "@/gen/jidoka/v1/jobs_pb";
import type { RunnerJob } from "@/gen/jidoka/v1/runners_pb";
import { timestampISO, timestampMillis } from "@/lib/timestamp";
import { cn, focusRing } from "@/lib/utils";
import { AgentBadges } from "../agent-badge";
import { relativeTime, useNow } from "../display";
import { boardColumns, boardDoneLimit, boardOf, formatDuration, type JobStateName } from "../jobs";
import { PRChip } from "../pr-chip";
import { RiskBadge } from "../risk-badge";
import { jobHref } from "../routes";
import { Source } from "../source-mark";
import { JobStatus, needsPerson } from "./job-status";

// A card's title link covers the whole card; the links inside it (the source,
// the pull request) sit above that cover so they can still be clicked.
export const coverLink = cn("font-medium text-text-primary underline-offset-2 after:absolute after:inset-0 after:content-[''] hover:underline", focusRing);
export const aboveCover = "[&_a]:relative [&_a]:z-10";

export function PipelineBadge({ job }: { job: Job }) {
  const name = job.pipeline;
  if (!name) return null;
  return <Badge data-pipeline className="font-mono font-normal" title={`Pipeline: ${name}`}>{name}</Badge>;
}

// NowDoing is the step a running job is on, how long it has been on it, and
// the last thing its agent did.
function NowDoing({ job, now }: { job: RunnerJob; now: number }) {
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

function JobCard({ job, state, progress, now }: { job: Job; state: JobStateName; progress?: RunnerJob; now: number }) {
  const attention = needsPerson(state);
  return <li data-job-card={job.id} data-state={state} className={cn(
    "relative flex min-w-0 flex-col gap-2 rounded-container border border-border-subtle p-3 shadow-(--shadow-low)",
    "transition-colors duration-(--duration-fast) ease-standard hover:border-border-strong",
    attention ? "bg-(--status-attention-tint)" : "bg-background-surface",
  )}>
    <div className={cn("flex min-w-0 items-center justify-between gap-3 text-xs text-text-secondary", aboveCover)}>
      <span className="flex min-w-0 items-center gap-2"><Source source={job.source} compact /><span className="truncate">{job.repository}</span></span>
      <time className="shrink-0 tabular-nums" dateTime={timestampISO(job.updatedAt)} title={timestampISO(job.updatedAt)}>{relativeTime(job.updatedAt, now)}</time>
    </div>
    <a data-job-title className={cn(coverLink, "text-base text-pretty [overflow-wrap:anywhere]")} href={jobHref(job.id)}>{job.title || job.id}</a>
    {state === "running" && progress && (progress.step || progress.action) && <NowDoing job={progress} now={now} />}
    {job.waitingForProjectCap > 0 && <p data-waiting-for-place className="text-xs text-text-secondary">Waiting for a place (cap {job.waitingForProjectCap})</p>}
    <div data-job-badges className={cn("flex min-w-0 flex-wrap items-center gap-1", aboveCover)}>
      <JobStatus state={state} job={job} />
      <PipelineBadge job={job} />
      <PRChip job={job} />
      <RiskBadge job={job} />
    </div>
  </li>;
}

// JobBoard shows the same jobs as columns, so what is waiting and what is
// running can be read at a glance. Done is capped to the 20 most recent jobs.
export function JobBoard({ jobs, progress, doneTotal, onViewList }: { jobs: Job[]; progress: Map<string, RunnerJob>; doneTotal?: number; onViewList: () => void }) {
  const board = boardOf(jobs, { doneLimit: boardDoneLimit });
  const totalDone = doneTotal !== undefined ? Math.max(doneTotal, board.done.length) : board.doneTotal;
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
          ? <ul className="flex flex-col gap-2">{cards.map(card => <JobCard key={card.job.id} {...card} progress={progress.get(card.job.id)} now={now} />)}</ul>
          : <p className="flex h-(--size-row-default) items-center rounded-container border border-dashed border-border-subtle px-3 text-sm text-text-secondary">None</p>}
        {column.key === "done" && cappedDone && <div className="flex flex-wrap items-center justify-between gap-2 text-sm text-text-secondary">
          <span data-board-summary className="tabular-nums">Showing {cards.length} of {totalDone}</span>
          <Button variant="ghost" size="sm" onClick={onViewList}>View all in List</Button>
        </div>}
      </section>;
    })}
  </div>;
}
