import React from "react";
import { Badge } from "@/components/ui/badge";
import { Code } from "@/components/ui/code";
import { Description, DescriptionList } from "@/components/ui/description-list";
import { DialogContent } from "@/components/ui/dialog";
import { AgentBadge } from "../../agent-badge.jsx";
import { harnessLabel } from "../../agents.js";
import { agentFrontMatter, agentOverridden, durationShort, sortedEntries } from "../../settings.js";
import { Block, FrontMatter, Lines } from "./block.jsx";
import { kindOf, stepKinds } from "./step-kinds.js";

// uniqueAgents is each agent a step runs once: a step that runs the same
// agent on two harnesses lists both.
function uniqueAgents(step) {
  const seen = new Map();
  for (const agent of step.agents || []) seen.set(`${agent.name}\u0000${agent.harness}\u0000${agent.model || ""}`, agent);
  return [...seen.values()];
}

function StepAgent({ stepAgent, fileAgent }) {
  const overridden = agentOverridden(stepAgent, fileAgent);
  return <section data-step-agent={stepAgent.name} className="flex min-w-0 flex-col gap-4 border-t border-border-subtle pt-4">
    <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
      <Code>factory/agents/{stepAgent.name}.md</Code>
      <AgentBadge agent={stepAgent} />
      {overridden && <Badge>Overridden</Badge>}
      {overridden && fileAgent && <span className="text-sm text-text-secondary">File default: {harnessLabel(fileAgent.harness)} {fileAgent.model ? <Code>{fileAgent.model}</Code> : "default model"}</span>}
    </div>
    <FrontMatter text={agentFrontMatter(fileAgent)} />
    <Block title="Prompt">
      {fileAgent?.prompt ? <Lines>{fileAgent.prompt}</Lines> : <p className="text-sm text-text-secondary">Prompt not available.</p>}
    </Block>
  </section>;
}

function StepFacts({ step, kind }) {
  const timeout = durationShort(step.timeout_millis || step.gate?.timeout_millis);
  const idle = durationShort(step.idle_timeout_millis);
  return <DescriptionList label="Step" layout="inline">
    <Description term="Kind"><span className="inline-flex items-center gap-1"><kind.icon className="size-(--size-icon-sm)" aria-hidden="true" />{kind.label}</span></Description>
    {timeout && <Description term="Timeout">{timeout}</Description>}
    {idle && <Description term="Idle timeout">{idle}</Description>}
  </DescriptionList>;
}

function GateBlocks({ gate }) {
  return <>
    {gate.message && <Block title="Gate message"><p className="max-w-(--size-prose) text-base text-pretty whitespace-pre-wrap">{gate.message}</p></Block>}
    {gate.details && <Block title="Details file"><Code className="w-fit">{gate.details}</Code></Block>}
  </>;
}

function TriggerBlocks({ trigger }) {
  const vars = sortedEntries(trigger.vars);
  return <>
    <Block title="Target pipeline"><Code className="w-fit">{trigger.pipeline}</Code></Block>
    {vars.length > 0 && <Block title="Variables">
      <DescriptionList label="Variables">
        {vars.map(([name, value]) => <Description key={name} term={<Code>{name}</Code>}><Code>{value}</Code></Description>)}
      </DescriptionList>
    </Block>}
  </>;
}

// StepInspectorDialog is one step read in full: its command, scripts and gate
// or trigger, and each agent it runs with that agent's front matter and
// prompt. Nothing in it edits the factory.
export function StepInspectorDialog({ pipeline, step, index, agentsByName }) {
  const kind = kindOf(step);
  const scripts = step.scripts || [];
  const agents = uniqueAgents(step);
  const empty = !step.run && !step.gate && !step.trigger && !scripts.length && !agents.length;
  return <DialogContent title={`Step ${index + 1}, ${step.name}`} description={`${kind.label} step in ${pipeline.name}`} className="max-w-(--size-form)" data-step-inspector={step.name}>
    <div className="flex flex-col gap-4">
      <StepFacts step={step} kind={kind} />
      {step.gate && <GateBlocks gate={step.gate} />}
      {step.trigger && <TriggerBlocks trigger={step.trigger} />}
      {step.run && <Block title={kind === stepKinds.agent ? "Invocation" : "Command"}><Lines>{step.run}</Lines></Block>}
      {scripts.map(script => <Block key={script.path} title={<Code>factory/{script.path}</Code>}><Lines>{script.content.replace(/\n$/, "")}</Lines></Block>)}
      {agents.map(stepAgent => <StepAgent key={`${stepAgent.name}-${stepAgent.harness}-${stepAgent.model}`} stepAgent={stepAgent} fileAgent={agentsByName.get(stepAgent.name)} />)}
      {empty && <p className="text-sm text-text-secondary">This step has no command or script to show.</p>}
    </div>
  </DialogContent>;
}
