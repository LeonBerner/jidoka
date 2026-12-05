import React, { useState } from "react";
import { GitFork } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Code } from "@/components/ui/code";
import { Dialog } from "@/components/ui/dialog";
import { Panel, PanelSection } from "@/components/ui/panel";
import { harnessLabel } from "../../agents.js";
import { HarnessMark } from "../../harness-mark.jsx";
import { durationShort } from "../../settings.js";
import { PipelineMeta } from "./pipeline-meta.jsx";
import { StepInspectorDialog } from "./step-inspector-dialog.jsx";
import { StepStrip } from "./step-strip.jsx";

// PipelineBadges say what sets a pipeline apart: that it is the default, what
// it extends, the harness or model it overrides, and how long it may run.
function PipelineBadges({ pipeline, isDefault }) {
  const timeout = durationShort(pipeline.timeout_millis);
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

// PipelineCard is one pipeline: its steps as the strip Job detail draws, the
// details around them, and a dialog for the step that was chosen.
export function PipelineCard({ pipeline, isDefault, agentsByName }) {
  const [openIndex, setOpenIndex] = useState(null);
  const step = openIndex === null ? null : pipeline.steps[openIndex];
  return <Panel title={pipeline.name} actions={<PipelineBadges pipeline={pipeline} isDefault={isDefault} />} data-pipeline-card={pipeline.name}>
    <PanelSection>
      {pipeline.description && <p className="max-w-(--size-prose) text-sm text-pretty text-text-secondary">{pipeline.description}</p>}
      <StepStrip pipeline={pipeline} agentsByName={agentsByName} openIndex={openIndex} onOpen={setOpenIndex} />
    </PanelSection>
    <PipelineMeta pipeline={pipeline} />
    <Dialog open={step !== null} onOpenChange={open => !open && setOpenIndex(null)}>
      {step && <StepInspectorDialog pipeline={pipeline} step={step} index={openIndex} agentsByName={agentsByName} />}
    </Dialog>
  </Panel>;
}
