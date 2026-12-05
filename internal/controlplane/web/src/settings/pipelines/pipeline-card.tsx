import { useState } from "react";
import { GitFork } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Code } from "@/components/ui/code";
import { Dialog } from "@/components/ui/dialog";
import { Panel, PanelSection } from "@/components/ui/panel";
import type { Agent } from "@/gen/jidoka/v1/agents_pb";
import type { Pipeline } from "@/gen/jidoka/v1/pipelines_pb";
import { durationMillis } from "@/lib/timestamp";
import { harnessLabel } from "../../agents.js";
import { HarnessMark } from "../../harness-mark";
import { PipelineMeta } from "./pipeline-meta";
import { durationShort } from "./pipelines";
import { StepInspectorDialog } from "./step-inspector-dialog";
import { StepStrip } from "./step-strip";

function PipelineBadges({ pipeline, isDefault }: { pipeline: Pipeline; isDefault: boolean }) {
  const timeout = durationShort(durationMillis(pipeline.timeout));
  return <span className="flex min-w-0 flex-wrap items-center gap-2">
    {isDefault && <Badge>Default</Badge>}
    {pipeline.extends && <Badge><GitFork aria-hidden="true" />Extends <Code className="bg-transparent px-0">{pipeline.extends}</Code></Badge>}
    {(pipeline.harness || pipeline.model) && <Badge data-override>
      {pipeline.harness && <HarnessMark harness={pipeline.harness} />}
      {pipeline.harness ? harnessLabel(pipeline.harness) : "Model override"}
      {pipeline.model && <span className="min-w-0 truncate font-mono font-normal">{pipeline.model}</span>}
    </Badge>}
    {timeout && <Badge>{timeout} timeout</Badge>}
  </span>;
}

export function PipelineCard({ pipeline, isDefault, agentsByName }: { pipeline: Pipeline; isDefault: boolean; agentsByName: Map<string, Agent> }) {
  const [openIndex, setOpenIndex] = useState<number | null>(null);
  const step = openIndex === null ? null : pipeline.steps[openIndex] ?? null;
  return <Panel title={pipeline.name} actions={<PipelineBadges pipeline={pipeline} isDefault={isDefault} />} data-pipeline-card={pipeline.name}>
    <PanelSection>
      {pipeline.description && <p className="max-w-(--size-prose) text-sm text-pretty text-text-secondary">{pipeline.description}</p>}
      <StepStrip pipeline={pipeline} agentsByName={agentsByName} openIndex={openIndex} onOpen={setOpenIndex} />
    </PanelSection>
    <PipelineMeta pipeline={pipeline} />
    <Dialog open={step !== null} onOpenChange={(open: boolean) => !open && setOpenIndex(null)}>
      {step && openIndex !== null && <StepInspectorDialog pipeline={pipeline} step={step} index={openIndex} agentsByName={agentsByName} />}
    </Dialog>
  </Panel>;
}
