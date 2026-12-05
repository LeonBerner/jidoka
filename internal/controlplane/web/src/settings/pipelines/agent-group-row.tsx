import { Badge } from "@/components/ui/badge";
import { Code } from "@/components/ui/code";
import { Disclosure } from "@/components/ui/disclosure";
import type { Agent } from "@/gen/jidoka/v1/agents_pb";
import { agentSummary, harnessLabel } from "../../agents.js";
import { HarnessMark } from "../../harness-mark";
import { AgentUses } from "./agent-uses";
import { Block, FrontMatter, Lines } from "./block";
import { agentFrontMatter, type AgentGroup } from "./pipelines";

function usageLabel(pipelines: string[]) {
  if (!pipelines.length) return "No pipeline";
  return pipelines.length <= 3 ? pipelines.join(", ") : `${pipelines.length} pipelines`;
}

function RowSummary({ group }: { group: AgentGroup }) {
  const { primary, variants, pipelines, harnesses } = group;
  const multi = variants.length > 1;
  return <span className="flex min-w-0 flex-1 flex-wrap items-center gap-x-3 gap-y-1">
    <span className="flex shrink-0 items-center gap-1 text-text-primary">
      {harnesses.map(harness => <HarnessMark key={harness} harness={harness} />)}
    </span>
    <strong className="min-w-0 font-medium break-words text-text-primary">{primary.name}</strong>
    {multi && <Badge>{variants.length} variants</Badge>}
    <span className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 text-text-secondary sm:ml-auto">
      {multi
        ? <span>{variants.map(variant => variant.name).join(", ")}</span>
        : primary.model
          ? <span className="inline-flex items-center gap-1">{harnessLabel(primary.harness)} <Code>{primary.model}</Code></span>
          : <span>{agentSummary(primary)}</span>}
      <span className="text-text-tertiary">{usageLabel(pipelines)}</span>
    </span>
  </span>;
}

function Variant({ variant }: { variant: Agent }) {
  return <li data-variant={variant.name} className="flex min-w-0 flex-col gap-3 border-t border-border-subtle pt-3 first:border-t-0 first:pt-0">
    <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm">
      <HarnessMark harness={variant.harness} className="size-(--size-icon-md)" />
      <Code>factory/agents/{variant.name}.md</Code>
      <span className="text-text-secondary">{agentSummary(variant)}</span>
    </div>
    {agentFrontMatter(variant) && <Lines>{`---\n${agentFrontMatter(variant)}\n---`}</Lines>}
    {variant.uses.length > 0 && <AgentUses uses={variant.uses} fileAgentFor={() => variant} label={`Where ${variant.name} runs`} />}
  </li>;
}

function Detail({ group, fileAgentsByName }: { group: AgentGroup; fileAgentsByName: Map<string, Agent> }) {
  const { primary, variants, uses, prompt } = group;
  const multi = variants.length > 1;
  return <div className="flex flex-col gap-4 pb-4 pl-6">
    {multi
      ? <Block heading="h4" title="Variants sharing this prompt">
        <ul className="m-0 flex list-none flex-col gap-3 p-0">{variants.map(variant => <Variant key={variant.name} variant={variant} />)}</ul>
      </Block>
      : <>
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm">
          <Code>factory/agents/{primary.name}.md</Code>
          <span className="text-text-secondary">{agentSummary(primary)}</span>
        </div>
        <FrontMatter heading="h4" text={agentFrontMatter(primary)} />
        {uses.length > 0 && <Block heading="h4" title="Used by"><AgentUses uses={uses} fileAgentFor={use => fileAgentsByName.get(use.agent) || primary} label={`Where ${primary.name} runs`} /></Block>}
      </>}
    <Block heading="h4" title={multi ? "Shared prompt" : "Prompt"}>
      {prompt ? <Lines>{prompt}</Lines> : <p className="text-sm text-text-secondary">This agent has no prompt.</p>}
    </Block>
  </div>;
}

export function AgentGroupRow({ group, fileAgentsByName }: { group: AgentGroup; fileAgentsByName: Map<string, Agent> }) {
  return <li data-agent-group={group.primary.name} className="border-t border-border-subtle first:border-t-0">
    <Disclosure summary={<RowSummary group={group} />} summaryClassName="min-h-(--size-row-default) px-2 py-2 max-sm:min-h-(--size-row-touch)">
      <Detail group={group} fileAgentsByName={fileAgentsByName} />
    </Disclosure>
  </li>;
}
