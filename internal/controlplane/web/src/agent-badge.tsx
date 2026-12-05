import type { AgentRef } from "@/gen/jidoka/v1/runners_pb";
import { Badge } from "@/components/ui/badge";
import { cn } from "@/lib/utils";
import { HarnessMark } from "./harness-mark";
import { agentSummary, agentTitle } from "./agents";

// AgentBadge names an agent and what runs it: the harness's mark, the agent's
// name and its model. Inside a step of the same name, the name is left out.
// A compact badge, inside a pipeline node, says "default" where the mark
// already names the harness.
export function AgentBadge({ agent, step = "", compact = false }: {
  agent: Pick<AgentRef, "name" | "harness" | "model">;
  step?: string;
  compact?: boolean;
}) {
  return <Badge data-agent-badge data-harness={agent.harness} title={agentTitle(agent)}>
    <HarnessMark harness={agent.harness} className="text-text-primary" />
    {agent.name !== step && <span className="text-text-primary">{agent.name}</span>}
    <span className="min-w-0 truncate font-mono font-normal">{compact ? agent.model || "default" : agentSummary(agent)}</span>
    <span className="sr-only">{agentTitle(agent)}</span>
  </Badge>;
}

// AgentBadges lists the agents a step runs. A step that runs none shows nothing.
export function AgentBadges({ agents = [], step = "", compact = false, className }: {
  agents?: readonly Pick<AgentRef, "name" | "harness" | "model">[];
  step?: string;
  compact?: boolean;
  className?: string;
}) {
  if (!agents?.length) return null;
  return <span className={cn("flex min-w-0 flex-wrap gap-1", className)}>{agents.map((agent, index) => <AgentBadge key={`${agent.name}-${index}`} agent={agent} step={step} compact={compact} />)}</span>;
}
