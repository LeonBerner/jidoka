import React from "react";
import { StatusBadge } from "@/components/ui/badge";
import { Code } from "@/components/ui/code";
import { StatusIcon } from "@/components/ui/status-icon";
import { StepLamp } from "@/components/ui/step-lamp";
import { TextLink } from "@/components/ui/text-link";
import type { ChildJob } from "@/gen/jidoka/v1/jobs_pb";
import { cn } from "@/lib/utils";
import { childState } from "../jobs";
import { jobHref } from "../routes";
import { stepStateName } from "../step-log";
import { jobAndon, stepAndon } from "./states";

// LinkedJob is a job this one started: its state, pipeline and title, a lamp
// for each of its steps, and the question its gate asks or what it said.
function LinkedJob({ child, parentTitle }: { child: ChildJob; parentTitle: string }) {
  const state = childState(child);
  const { state: andon, label, icon } = jobAndon(state);
  const title = child.title && child.title !== parentTitle ? child.title : "";
  const origin = child.triggerOrigin === "on_merge" ? "On merge" : child.triggerOrigin ? <>From <Code>{child.triggerOrigin}</Code></> : null;
  const atGate = state === "waiting";
  return <li data-linked-job={child.id} data-state={state} className="flex min-w-0 flex-col gap-1 px-2 py-2">
    <p className="flex min-w-0 flex-wrap items-center gap-2">
      <StatusBadge state={andon} icon={icon}>{label}</StatusBadge>
      <TextLink href={jobHref(child.id)} className="min-w-0 truncate font-mono text-sm" aria-label={`Open job ${child.title || child.id}`}>{child.pipeline || child.id}</TextLink>
    </p>
    {title && <p className="text-sm text-pretty break-words text-text-primary">{title}</p>}
    {child.steps.length > 0 && <p aria-label={`Steps of ${child.pipeline || child.id}`} className="flex min-w-0 flex-wrap gap-x-3 gap-y-1">
      {child.steps.map(step => <StepLamp key={step.name} state={stepAndon(stepStateName(step.state)).state} label={step.name} />)}
    </p>}
    {(origin || child.runner) && <p className="flex flex-wrap gap-x-3 text-xs text-text-tertiary">
      {origin && <span>{origin}</span>}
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
  </li>;
}

// LinkedJobs are the job that started this one and the jobs it started, under
// its runs.
export function LinkedJobs({ parentId, children, parentTitle }: { parentId: string; children: ChildJob[]; parentTitle: string }) {
  if (!parentId && !children.length) return null;
  return <section data-linked aria-labelledby="linked-jobs" className="flex min-w-0 flex-col gap-1">
    <h2 id="linked-jobs" className="px-2 text-xs font-medium text-text-secondary">Linked jobs</h2>
    <ul className="m-0 flex list-none flex-col p-0 [&>li+li]:border-t [&>li+li]:border-border-subtle">
      {parentId && <li data-parent-job className="flex min-w-0 items-center gap-2 px-2 py-2 text-sm text-text-secondary">
        Parent job <TextLink href={jobHref(parentId)} className="font-mono">{parentId}</TextLink>
      </li>}
      {children.map(child => <LinkedJob key={child.id} child={child} parentTitle={parentTitle} />)}
    </ul>
  </section>;
}
