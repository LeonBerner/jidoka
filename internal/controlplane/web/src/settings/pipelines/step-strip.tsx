import { Code } from "@/components/ui/code";
import { PipelineNode, PipelineStrip } from "@/components/ui/pipeline-strip";
import type { Agent } from "@/gen/jidoka/v1/agents_pb";
import type { Pipeline, StepDefinition } from "@/gen/jidoka/v1/pipelines_pb";
import { durationMillis } from "@/lib/timestamp";
import { AgentBadges } from "../../agent-badge";
import { agentOverridden, durationShort, stepKind, stepNodePreview } from "./pipelines";
import { kindOf } from "./step-kinds";

function StepMeta({ step, overridden }: { step: StepDefinition; overridden: boolean }) {
  const kind = kindOf(step);
  const timeout = durationShort(durationMillis(step.timeout ?? step.gate?.timeout));
  return <span className="flex flex-wrap items-center gap-x-2">
    <span className="inline-flex items-center gap-1"><kind.icon className="size-(--size-icon-sm)" aria-hidden="true" />{kind.label}</span>
    {timeout && <span>{timeout}</span>}
    {overridden && <span>Overridden</span>}
  </span>;
}

function StepFooter({ step }: { step: StepDefinition }) {
  if (step.agents.length) return <AgentBadges agents={step.agents} step={step.name} compact className="mt-1 w-full flex-col items-start" />;
  const preview = stepNodePreview(step);
  return preview ? <Code title={preview} className="mt-1 block max-w-full truncate">{preview}</Code> : null;
}

type StepStripProps = {
  pipeline: Pipeline;
  agentsByName: Map<string, Agent>;
  openIndex: number | null;
  onOpen: (index: number) => void;
};

export function StepStrip({ pipeline, agentsByName, openIndex, onOpen }: StepStripProps) {
  return <PipelineStrip label={`Steps of ${pipeline.name}`}>
    {pipeline.steps.map((step, index) => {
      const overridden = step.agents.some(agent => agentOverridden(agent, agentsByName.get(agent.name)));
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
