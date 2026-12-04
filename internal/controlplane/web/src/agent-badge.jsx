import React from "react";
import { Badge } from "@/components/ui/badge";
import { HarnessMark } from "./harness-mark.jsx";
import { agentSummary, agentTitle } from "./agents.js";

// AgentBadge names an agent and what runs it: the harness's mark, the agent's
// name and its model. Inside a step of the same name, the name is left out.
// A compact badge, inside a pipeline node, says "default" where the mark
// already names the harness.
export function AgentBadge({ agent, step = "", compact = false }) {
  return <Badge className="agent-badge" data-harness={agent.harness} title={agentTitle(agent)}>
    <HarnessMark harness={agent.harness} className="text-text-primary" />
    {agent.name !== step && <span className="agent-badge-name text-text-primary">{agent.name}</span>}
    <span className="agent-badge-model min-w-0 truncate font-mono font-normal">{compact ? agent.model || "default" : agentSummary(agent)}</span>
    <span className="sr-only">{agentTitle(agent)}</span>
  </Badge>;
}

// AgentBadges lists the agents a step runs. A step that runs none shows nothing.
export function AgentBadges({ agents = [], step = "", compact = false, className = "" }) {
  if (!agents?.length) return null;
  return <span className={`agent-badges ${className}`.trim()}>{agents.map((agent, index) => <AgentBadge key={`${agent.name}-${index}`} agent={agent} step={step} compact={compact} />)}</span>;
}
