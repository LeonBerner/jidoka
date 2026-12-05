import { ChevronRight } from "lucide-react";
import { cn } from "@/lib/utils";
import { Description, DescriptionList } from "@/components/ui/description-list";
import { AgentBadges } from "../agent-badge";
import { pipelineAgents } from "../agents.js";
import { HarnessMark } from "../harness-mark";
import type { Pipeline } from "@/gen/jidoka/v1/pipelines_pb";

// PipelineSummary is what the chosen pipeline will do: its description, the
// steps the job runs down in order, and the agents that do the work. The
// Pipeline select points at it, so a screen reader hears it on choosing.
export function PipelineSummary({ id, pipeline, className }: { id: string; pipeline: Pipeline; className?: string }) {
  const agents = pipelineAgents(pipeline);
  return <div id={id} data-pipeline-summary className={cn("flex min-w-0 flex-col gap-3 rounded-container border border-border-subtle bg-background-surface px-4 py-3 shadow-(--shadow-low)", className)}>
    {pipeline.description && <p className="max-w-(--size-prose) text-sm text-pretty text-text-secondary">{pipeline.description}</p>}
    <DescriptionList label={`What ${pipeline.name} runs`}>
      <Description term="Steps">
        <ol aria-label="Steps" data-pipeline-steps className="flex min-w-0 flex-wrap items-center gap-x-1 gap-y-1">
          {pipeline.steps.map((step, index) => <li key={`${index}-${step.name}`} className="flex items-center gap-1">
            <span className="inline-flex items-center gap-1 rounded-inner bg-background-hover px-1 font-mono text-xs text-text-primary">
              {step.name}
              {step.agents.map((agent, agentIndex) => <HarnessMark key={agentIndex} harness={agent.harness} className="size-(--size-icon-sm) text-text-secondary" />)}
            </span>
            {index < pipeline.steps.length - 1 && <ChevronRight className="size-(--size-icon-sm) text-text-tertiary" aria-hidden="true" />}
          </li>)}
        </ol>
      </Description>
      {agents.length > 0 && <Description term="Agents">
        <span data-pipeline-agents className="flex min-w-0 flex-wrap gap-1"><AgentBadges agents={agents} /></span>
      </Description>}
    </DescriptionList>
  </div>;
}
