import type { AgentRef } from "@/gen/jidoka/v1/runners_pb";
import { Badge } from "@/components/ui/badge";
import { cn } from "@/lib/utils";
import { HarnessMark } from "./harness-mark";
import { agentSummary, agentTitle, type AgentChoice } from "./agents";

// Inside a step of the same name, the agent's name is left out. A compact badge,
// inside a pipeline node, says "default" where the mark already names the harness.
export function AgentBadge({ agent, step = "", compact = false }: {
  agent: AgentChoice & Pick<AgentRef, "name">;
  step?: string;
  compact?: boolean;
}) {
  return <Badge data-agent-badge data-harness={agent.harness} title={agentTitle(agent)}>
    <HarnessMark harness={agent.harness} className="text-text-primary" />
    {agent.name !== step && <span className="text-text-primary">{agent.name}</span>}
    <span className="min-w-0 truncate font-mono font-normal">{compact ? agentSummary(agent, "default") : agentSummary(agent)}</span>
    <span className="sr-only">{agentTitle(agent)}</span>
  </Badge>;
}

export function AgentBadges({ agents = [], step = "", compact = false, className }: {
  agents?: readonly (AgentChoice & Pick<AgentRef, "name">)[];
  step?: string;
  compact?: boolean;
  className?: string;
}) {
  if (!agents?.length) return null;
  return <span className={cn("flex min-w-0 flex-wrap gap-1", className)}>{agents.map((agent, index) => <AgentBadge key={`${agent.name}-${index}`} agent={agent} step={step} compact={compact} />)}</span>;
}
