import React from "react";
import { Code } from "@/components/ui/code";
import { PipelineNode, PipelineStrip } from "@/components/ui/pipeline-strip";
import { AgentBadges } from "../../agent-badge.jsx";
import { agentOverridden, durationShort, stepKind, stepNodePreview } from "../../settings.js";
import { kindOf } from "./step-kinds.js";

function StepMeta({ step, overridden }) {
  const kind = kindOf(step);
  const timeout = durationShort(step.timeout_millis || step.gate?.timeout_millis);
  return <span className="flex flex-wrap items-center gap-x-2">
    <span className="inline-flex items-center gap-1"><kind.icon className="size-(--size-icon-sm)" aria-hidden="true" />{kind.label}</span>
    {timeout && <span>{timeout}</span>}
    {overridden && <span>Overridden</span>}
  </span>;
}

function StepFooter({ step }) {
  if (step.agents?.length) return <AgentBadges agents={step.agents} step={step.name} compact className="mt-1 w-full flex-col items-start" />;
  const preview = stepNodePreview(step);
  return preview ? <Code title={preview} className="mt-1 block max-w-full truncate">{preview}</Code> : null;
}

// StepStrip is a pipeline's steps in the order they run, as the strip Job
// detail draws. Each step opens its details, and the open one is selected.
export function StepStrip({ pipeline, agentsByName, openIndex, onOpen }) {
  return <PipelineStrip label={`Steps of ${pipeline.name}`}>
    {pipeline.steps.map((step, index) => {
      const overridden = (step.agents || []).some(agent => agentOverridden(agent, agentsByName.get(agent.name)));
      return <PipelineNode
        key={`${step.name}-${index}`}
        data-kind={stepKind(step)}
        data-step={step.name}
        glyph={<span aria-hidden="true" className="size-(--size-icon-md) shrink-0 text-center text-xs text-text-tertiary tabular-nums">{index + 1}</span>}
        name={step.name}
        nameClassName="font-medium text-text-primary"
        meta={<StepMeta step={step} overridden={overridden} />}
        metaClassName="text-text-secondary"
        footer={<StepFooter step={step} />}
        label={`Inspect step ${index + 1}, ${step.name} (${kindOf(step).label})`}
        popup="dialog"
        selected={openIndex === index}
        onClick={() => onOpen(index)}
      />;
    })}
  </PipelineStrip>;
}
