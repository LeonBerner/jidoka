import { Disclosure } from "@/components/ui/disclosure";
import { Panel, PanelSection } from "@/components/ui/panel";
import type { Agent } from "@/gen/jidoka/v1/agents_pb";
import { AgentGroupRow } from "./agent-group-row";
import { agentSections, type AgentBlock, type AgentSection } from "./agent-sections";

function GroupBlock({ block, fileAgentsByName }: { block: AgentBlock; fileAgentsByName: Map<string, Agent> }) {
  return <div className="flex flex-col gap-2">
    {block.heading && <h3 className="text-xs font-medium text-text-secondary">{block.heading}</h3>}
    <ul aria-label={block.label} className="m-0 list-none p-0">
      {block.groups.map(group => <AgentGroupRow key={group.key} group={group} fileAgentsByName={fileAgentsByName} />)}
    </ul>
  </div>;
}

function Section({ section, fileAgentsByName }: { section: AgentSection; fileAgentsByName: Map<string, Agent> }) {
  const blocks = <div className="flex flex-col gap-4">{section.blocks.map(block => <GroupBlock key={block.label} block={block} fileAgentsByName={fileAgentsByName} />)}</div>;
  return <PanelSection data-agent-section={section.key}>
    {section.fold ? <Disclosure summary={section.fold}>{blocks}</Disclosure> : blocks}
  </PanelSection>;
}

export function AgentList({ agents, fileAgentsByName }: { agents: Agent[]; fileAgentsByName: Map<string, Agent> }) {
  return <Panel title="Agents" data-agents>
    {agentSections(agents).map(section => <Section key={section.key} section={section} fileAgentsByName={fileAgentsByName} />)}
  </Panel>;
}
