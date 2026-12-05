import React from "react";
import { Disclosure } from "@/components/ui/disclosure";
import { Panel, PanelSection } from "@/components/ui/panel";
import { AgentGroupRow } from "./agent-group-row.jsx";
import { agentSections } from "./agent-sections.js";

function GroupBlock({ block, fileAgentsByName }) {
  return <div className="flex flex-col gap-2">
    {block.heading && <h3 className="text-xs font-medium text-text-secondary">{block.heading}</h3>}
    <ul aria-label={block.label} className="m-0 list-none p-0">
      {block.groups.map(group => <AgentGroupRow key={group.key} group={group} fileAgentsByName={fileAgentsByName} />)}
    </ul>
  </div>;
}

function Section({ section, fileAgentsByName }) {
  const blocks = <div className="flex flex-col gap-4">{section.blocks.map(block => <GroupBlock key={block.label} block={block} fileAgentsByName={fileAgentsByName} />)}</div>;
  return <PanelSection data-agent-section={section.key}>
    {section.fold ? <Disclosure summary={section.fold}>{blocks}</Disclosure> : blocks}
  </PanelSection>;
}

// AgentList is every agent file, grouped as agentSections lays them out.
export function AgentList({ agents, fileAgentsByName }) {
  return <Panel title="Agents" data-agents>
    {agentSections(agents).map(section => <Section key={section.key} section={section} fileAgentsByName={fileAgentsByName} />)}
  </Panel>;
}
