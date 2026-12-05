import React from "react";
import { Badge, StatusBadge } from "@/components/ui/badge";
import { Code } from "@/components/ui/code";
import { Panel, PanelSection } from "@/components/ui/panel";
import { StatusIcon } from "@/components/ui/status-icon";
import { TextLink } from "@/components/ui/text-link";
import type { ChildJob } from "@/gen/jidoka/v1/jobs_pb";
import { durationMillis } from "@/lib/timestamp";
import { cn } from "@/lib/utils";
import { childState } from "../jobs";
import { jobHref } from "../routes.js";
import { blankStep, stepStateName, type PipelineNode } from "../step-log";
import { Pipeline } from "./pipeline";
import { jobAndon } from "./states";

function ChainedJob({ child, parentTitle }: { child: ChildJob; parentTitle: string }) {
  const state = childState(child);
  const { state: andon, label, icon } = jobAndon(state);
  const name = child.pipeline;
  const steps: PipelineNode[] = child.steps.map(step => ({ ...blankStep(step.name, stepStateName(step.state), { durationMillis: durationMillis(step.duration), error: step.error }), agents: [] }));
  const origin = child.triggerOrigin === "on_merge"
    ? "On merge"
    : child.triggerOrigin ? <>From <Code>{child.triggerOrigin}</Code></> : null;
  const atGate = state === "waiting";
  const title = child.title && child.title !== parentTitle ? child.title : "";
  return <PanelSection data-chained-job={child.id} data-state={state}>
    <div className="flex min-w-0 flex-wrap items-center justify-between gap-x-4 gap-y-2">
      <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 text-sm text-text-secondary">
        {name && <Badge data-chained-pipeline className="font-mono">{name}</Badge>}
        <StatusBadge state={andon} icon={icon}>{label}</StatusBadge>
        {origin && <span>{origin}</span>}
        {child.runner && <span>On {child.runner}</span>}
      </div>
      <TextLink href={jobHref(child.id)} className="text-sm" aria-label={`Open job ${child.title || child.id}`}>Open job</TextLink>
    </div>
    {title && <p className="text-base font-medium text-pretty break-words">{title}</p>}
    {steps.length > 0 && <Pipeline nodes={steps} compact ariaLabel={`${name || child.id} pipeline`} />}
    {atGate && <p data-chained-gate className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 text-sm">
      <StatusIcon state="attention" className="size-(--size-icon-sm)" />
      <span className="min-w-0 flex-1 text-pretty text-(--status-attention-fg)">
        {child.gateStep && <>Waiting at <Code>{child.gateStep}</Code>{child.gateMessage ? ": " : ""}</>}
        {child.gateMessage || (!child.gateStep ? "Waiting for approval" : "")}
      </span>
      <TextLink href={jobHref(child.id)}>Review gate</TextLink>
    </p>}
    {!atGate && child.summary && <p className={cn("max-w-(--size-prose) text-sm text-pretty break-words", state === "failed" ? "text-(--status-stopped-fg)" : "text-text-secondary")}>{child.summary}</p>}
  </PanelSection>;
}

// ChainedPipelines are the jobs this one started: each child's pipeline, its
// state and runner, and its summary or the question its gate asks.
export function ChainedPipelines({ children = [], parentTitle = "" }: { children?: ChildJob[]; parentTitle?: string }) {
  if (!children.length) return null;
  return <Panel data-chained title="Chained pipelines">
    {children.map(child => <ChainedJob key={child.id} child={child} parentTitle={parentTitle} />)}
  </Panel>;
}
