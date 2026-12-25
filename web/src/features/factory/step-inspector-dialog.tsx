import { Badge } from "@/components/ui/badge";
import { Code } from "@/components/ui/code";
import { Description, DescriptionList } from "@/components/ui/description-list";
import { DialogContent } from "@/components/ui/dialog";
import type { Agent } from "@/gen/jidoka/v1/agents_pb";
import type { Pipeline, PipelineTrigger, StepDefinition, StepGate } from "@/gen/jidoka/v1/pipelines_pb";
import type { AgentRef } from "@/gen/jidoka/v1/runners_pb";
import { durationMillis } from "@/shared/timestamp";
import { AgentBadge } from "@/components/agent-badge";
import { agentKey, agentOptions } from "@/shared/agents";
import { harnessLabel, useHarnesses } from "@/shared/harnesses";
import { agentFrontMatter, agentOverridden, durationShort, sortedEntries } from "./factory";
import { Block, FrontMatter, Lines } from "./block";
import { kindOf, stepKinds } from "./step-kinds";

function distinctAgentRuns(step: StepDefinition): AgentRef[] {
  const seen = new Map<string, AgentRef>();
  for (const agent of step.agents) seen.set(agentKey(agent), agent);
  return [...seen.values()];
}

function StepAgent({ stepAgent, fileAgent }: { stepAgent: AgentRef; fileAgent: Agent | undefined }) {
  const harnesses = useHarnesses();
  const overridden = agentOverridden(stepAgent, fileAgent);
  return <section data-step-agent={stepAgent.name} className="flex min-w-0 flex-col gap-4 border-t border-border-subtle pt-4">
    <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
      <Code>factory/agents/{stepAgent.name}.md</Code>
      <AgentBadge agent={stepAgent} />
      {overridden && <Badge>Overridden</Badge>}
      {overridden && fileAgent && <span className="text-sm text-text-secondary">File default: {harnessLabel(harnesses, fileAgent.options?.harness)} {fileAgent.options?.model ? <Code>{fileAgent.options.model}</Code> : "default model"}{agentOptions(fileAgent.options).map(option => `, ${option}`)}</span>}
    </div>
    <FrontMatter text={agentFrontMatter(fileAgent)} />
    <Block title="Prompt">
      {fileAgent?.prompt ? <Lines>{fileAgent.prompt}</Lines> : <p className="text-sm text-text-secondary">Prompt not available.</p>}
    </Block>
  </section>;
}

function StepFacts({ step, kind }: { step: StepDefinition; kind: ReturnType<typeof kindOf> }) {
  const timeout = durationShort(durationMillis(step.timeout ?? step.gate?.timeout));
  const idle = durationShort(durationMillis(step.idleTimeout));
  return <DescriptionList label="Step" layout="inline">
    <Description term="Kind"><span className="inline-flex items-center gap-1"><kind.icon className="size-(--size-icon-sm)" aria-hidden="true" />{kind.label}</span></Description>
    {timeout && <Description term="Timeout">{timeout}</Description>}
    {idle && <Description term="Idle timeout">{idle}</Description>}
  </DescriptionList>;
}

function GateBlocks({ gate }: { gate: StepGate }) {
  return <>
    {gate.message && <Block title="Gate message"><p className="max-w-(--size-prose) text-base text-pretty whitespace-pre-wrap">{gate.message}</p></Block>}
    {gate.details && <Block title="Details file"><Code className="w-fit">{gate.details}</Code></Block>}
    {gate.sendBackTo && <Block title="Sends back to"><Code className="w-fit">{gate.sendBackTo}</Code></Block>}
  </>;
}

function TriggerBlocks({ trigger }: { trigger: PipelineTrigger }) {
  const inputs = sortedEntries(trigger.inputs);
  if (trigger.from) return <>
    <Block title="Jobs file"><p className="text-base text-pretty">Starts one job for each entry of <Code>{trigger.from}</Code>, at most {trigger.max}.</p></Block>
    <Block title="Pipelines an entry may use"><div className="flex flex-wrap gap-2">{trigger.pipelines.map(name => <Code key={name}>{name}</Code>)}</div></Block>
  </>;
  return <>
    <Block title="Target pipeline"><Code className="w-fit">{trigger.pipeline}</Code></Block>
    {inputs.length > 0 && <Block title="Inputs">
      <DescriptionList label="Inputs">
        {inputs.map(([name, value]) => <Description key={name} term={<Code>{name}</Code>}><Code>{value}</Code></Description>)}
      </DescriptionList>
    </Block>}
  </>;
}

export function StepInspectorDialog({ pipeline, step, index, agentsByName }: { pipeline: Pipeline; step: StepDefinition; index: number; agentsByName: Map<string, Agent> }) {
  const kind = kindOf(step);
  const agents = distinctAgentRuns(step);
  const empty = !step.run && !step.gate && !step.trigger && !step.scripts.length && !agents.length;
  return <DialogContent title={`Step ${index + 1}, ${step.name}`} description={`${kind.label} step in ${pipeline.name}`} className="max-w-(--size-form)" data-step-inspector={step.name}>
    <div className="flex flex-col gap-4">
      <StepFacts step={step} kind={kind} />
      {step.gate && <GateBlocks gate={step.gate} />}
      {step.trigger && <TriggerBlocks trigger={step.trigger} />}
      {step.run && <Block title={kind === stepKinds.agent ? "Invocation" : "Command"}><Lines>{step.run}</Lines></Block>}
      {step.scripts.map(script => <Block key={script.path} title={<Code>factory/{script.path}</Code>}><Lines>{script.content.replace(/\n$/, "")}</Lines></Block>)}
      {agents.map(stepAgent => <StepAgent key={agentKey(stepAgent)} stepAgent={stepAgent} fileAgent={agentsByName.get(stepAgent.name)} />)}
      {empty && <p className="text-sm text-text-secondary">This step has no command or script to show.</p>}
    </div>
  </DialogContent>;
}
