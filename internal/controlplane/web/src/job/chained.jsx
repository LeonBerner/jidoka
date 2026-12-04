import React from "react";
import { Badge, StatusBadge } from "@/components/ui/badge";
import { Code } from "@/components/ui/code";
import { Panel, PanelSection } from "@/components/ui/panel";
import { StatusIcon } from "@/components/ui/status-icon";
import { TextLink } from "@/components/ui/text-link";
import { cn } from "@/lib/utils";
import { jobState, stateLabels } from "../jobs.js";
import { jobHref } from "../routes.js";
import { Pipeline } from "./pipeline.jsx";
import { jobAndon } from "./states.js";

function ChainedJob({ child, parentTitle }) {
  const state = stateLabels[child.state] ? child.state : jobState(child);
  const { state: andon, label, icon } = jobAndon(state, child);
  const name = child.pipeline || child.preset;
  const steps = Array.isArray(child.steps) ? child.steps : [];
  const origin = child.trigger_origin === "on_merge"
    ? "On merge"
    : child.trigger_origin ? <>From <Code>{child.trigger_origin}</Code></> : null;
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
        {child.gate_step && <>Waiting at <Code>{child.gate_step}</Code>{child.gate_message ? ": " : ""}</>}
        {child.gate_message || (!child.gate_step ? "Waiting for approval" : "")}
      </span>
      <TextLink href={jobHref(child.id)}>Review gate</TextLink>
    </p>}
    {!atGate && child.summary && <p className={cn("max-w-(--size-prose) text-sm text-pretty break-words", state === "failed" ? "text-(--status-stopped-fg)" : "text-text-secondary")}>{child.summary}</p>}
  </PanelSection>;
}

// ChainedPipelines are the jobs this one started: each child's pipeline, its
// state and runner, and its summary or the question its gate asks.
export function ChainedPipelines({ children = [], parentTitle = "" }) {
  if (!children.length) return null;
  return <Panel data-chained aria-label="Chained pipelines" title="Chained pipelines">
    {children.map(child => <ChainedJob key={child.id} child={child} parentTitle={parentTitle} />)}
  </Panel>;
}
