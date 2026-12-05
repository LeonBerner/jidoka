import React from "react";
import { PipelineNode, PipelineStrip } from "@/components/ui/pipeline-strip";
import { StatusIcon } from "@/components/ui/status-icon";
import { AgentBadges } from "../agent-badge.jsx";
import type { PipelineNode as PipelineStepView } from "../step-log";
import { stepAndon, stepStatusText, stepTone, stepWords } from "./states";

// Pipeline draws a pipeline's steps left to right, in the order they run. Each
// node shows how far the latest attempt got. Choosing one opens its output
// in the step list below; a node with no output to open is not a control.
// A compact pipeline, inside a chained job, leaves the agents out.
export function Pipeline({ nodes, onChoose, now = Date.now(), compact = false, ariaLabel = "Pipeline" }: { nodes: PipelineStepView[]; onChoose?: (name: string) => void; now?: number; compact?: boolean; ariaLabel?: string }) {
  return <PipelineStrip label={ariaLabel}>
    {nodes.map(step => {
      const { state, icon } = stepAndon(step.state);
      const quiet = step.state === "skipped" || step.state === "pending";
      return <PipelineNode
        key={step.name}
        data-state={step.state}
        glyph={<StatusIcon state={state} icon={icon} />}
        name={step.name}
        nameClassName={quiet ? "text-text-secondary" : "font-medium text-text-primary"}
        meta={stepStatusText(step, now, true)}
        metaClassName={stepTone(step.state)}
        footer={!compact && <AgentBadges agents={step.agents} step={step.name} compact className="mt-1 w-full flex-col items-start" />}
        label={`${step.name}: ${stepWords[step.state] || step.state}`}
        edge={state}
        dashed={step.state === "pending"}
        disabled={!onChoose || (!step.output && !step.error)}
        onClick={onChoose ? () => onChoose(step.name) : undefined}
      />;
    })}
  </PipelineStrip>;
}
