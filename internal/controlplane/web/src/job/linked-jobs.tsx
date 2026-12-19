import React from "react";
import { StatusBadge } from "@/components/ui/badge";
import { Code } from "@/components/ui/code";
import { StatusIcon } from "@/components/ui/status-icon";
import { StepLamp } from "@/components/ui/step-lamp";
import { TextLink } from "@/components/ui/text-link";
import type { ChildJob, LaterJob } from "@/gen/jidoka/v1/jobs_pb";
import { cn } from "@/lib/utils";
import { childState } from "../jobs";
import { PRChip } from "../pr-chip";
import { jobHref } from "../routes";
import { stepStateName } from "../step-log";
import { jobAndon, stepAndon } from "./states";
import { checksLine, depthOf, laterLine, workCount } from "./work";

const indents = ["", "pl-6", "pl-10", "pl-14"];

function Later({ later, before }: { later: LaterJob; before: string }) {
  const line = laterLine(later, before);
  return <li data-later-job data-when={later.when} data-will-not-start={later.willNotStart ? "true" : undefined} className="flex min-w-0 flex-col gap-1">
    <p className="flex min-w-0 items-start gap-2 text-sm">
      <span className="flex h-5 shrink-0 items-center"><StatusIcon state={line.state} className="size-(--size-icon-sm)" /></span>
      <span className="flex min-w-0 flex-col">
        <span className="font-mono text-sm break-all text-text-primary">{later.repo}</span>
        {later.title && <span className="text-pretty break-words text-text-secondary">{later.title}</span>}
      </span>
    </p>
    <p className={cn("pl-6 text-xs text-pretty", later.willNotStart ? "text-text-tertiary" : "text-text-secondary")}>{line.text}</p>
  </li>;
}

function LinkedJob({ child, parentTitle, showRepo, depth }: { child: ChildJob; parentTitle: string; showRepo: boolean; depth: number }) {
  const state = childState(child);
  const { state: andon, label, icon } = jobAndon(state);
  const title = child.title && child.title !== parentTitle ? child.title : "";
  const origin = child.triggerOrigin === "on_merge" ? "On merge" : child.triggerOrigin === "on_pr" ? "On pull request" : child.triggerOrigin ? <>From <Code>{child.triggerOrigin}</Code></> : null;
  const atGate = state === "waiting";
  const elsewhere = showRepo && Boolean(child.repo);
  const name = elsewhere ? child.repo : child.pipeline || child.id;
  const checks = checksLine(child.checks);
  return <li data-linked-job={child.id} data-state={state} data-depth={depth || undefined} className={cn("flex min-w-0 flex-col gap-1 px-2 py-2", indents[Math.min(depth, indents.length - 1)])}>
    <p className="flex min-w-0 flex-wrap items-center gap-2">
      <StatusBadge state={andon} icon={icon}>{label}</StatusBadge>
      <TextLink href={jobHref(child.id)} className="min-w-0 font-mono text-sm break-all" aria-label={`Open job ${child.title || child.id}`}>{name}</TextLink>
    </p>
    {title && <p className="text-sm text-pretty break-words text-text-primary">{title}</p>}
    {(child.pullRequest || checks) && <p data-linked-pr className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 text-xs">
      {child.pullRequest && <PRChip job={child} />}
      {checks && <span data-checks={checks.state} className="flex items-center gap-1 text-text-secondary">
        <StatusIcon state={checks.state} className="size-(--size-icon-sm)" />
        {checks.text}
      </span>}
    </p>}
    {child.steps.length > 0 && <p aria-label={`Steps of ${name}`} className="flex min-w-0 flex-wrap gap-x-3 gap-y-1">
      {child.steps.map(step => <StepLamp key={step.name} state={stepAndon(stepStateName(step.state)).state} label={step.name} />)}
    </p>}
    {(origin || child.runner || elsewhere) && <p className="flex flex-wrap gap-x-3 text-xs text-text-tertiary">
      {origin && <span>{origin}</span>}
      {elsewhere && child.pipeline && <span>Runs <Code>{child.pipeline}</Code></span>}
      {child.runner && <span>On {child.runner}</span>}
    </p>}
    {atGate && <p data-linked-gate className="flex min-w-0 items-start gap-2 text-sm">
      <StatusIcon state="attention" className="mt-1 size-(--size-icon-sm)" />
      <span className="min-w-0 text-pretty text-(--status-attention-fg)">
        {child.gateStep && <>Waiting at <Code>{child.gateStep}</Code>{child.gateMessage ? ": " : ""}</>}
        {child.gateMessage || (!child.gateStep ? "Waiting for approval" : "")}
      </span>
    </p>}
    {!atGate && child.summary && <p className={cn("text-sm text-pretty break-words", state === "failed" ? "text-(--status-stopped-fg)" : "text-text-secondary")}>{child.summary}</p>}
    {child.later.length > 0 && <ul aria-label={`Jobs ${name} starts later`} className="m-0 mt-1 flex list-none flex-col gap-2 border-l border-border-subtle p-0 pl-3">
      {child.later.map((later, index) => <Later key={index} later={later} before={child.repo || name} />)}
    </ul>}
  </li>;
}

export function LinkedJobs({ parentId, children, parentTitle, jobId = "", parentRepo = "" }: { parentId: string; children: ChildJob[]; parentTitle: string; jobId?: string; parentRepo?: string }) {
  if (!parentId && !children.length) return null;
  const count = workCount(children);
  // Work across repositories names each job's repository, its own included.
  const showRepo = children.some(child => child.repo && child.repo !== parentRepo);
  return <section data-linked aria-labelledby="linked-jobs" className="flex min-w-0 flex-col gap-1">
    <div className="flex min-w-0 flex-wrap items-baseline justify-between gap-x-3 px-2">
      <h2 id="linked-jobs" className="text-xs font-medium text-text-secondary">Linked jobs</h2>
      {count && <p data-work-count className="text-xs text-text-secondary tabular-nums">{count.merged} of {count.total} merged</p>}
    </div>
    <ul className="m-0 flex list-none flex-col p-0 [&>li+li]:border-t [&>li+li]:border-border-subtle">
      {parentId && <li data-parent-job className="flex min-w-0 items-center gap-2 px-2 py-2 text-sm text-text-secondary">
        Parent job <TextLink href={jobHref(parentId)} className="font-mono">{parentId}</TextLink>
      </li>}
      {children.map(child => <LinkedJob key={child.id} child={child} parentTitle={parentTitle} showRepo={showRepo} depth={depthOf(child, children, jobId)} />)}
    </ul>
  </section>;
}
