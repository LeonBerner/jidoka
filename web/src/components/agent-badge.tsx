import type { AgentRef } from "@/gen/jidoka/v1/runners_pb";
import { Badge } from "@/components/ui/badge";
import { cn } from "./class-names";
import { HarnessMark } from "./harness-mark";
import { agentSummary, agentTitle, type AgentChoice } from "@/shared/agents";
import { useHarnesses } from "@/shared/harnesses";

export function AgentBadge({ agent, step = "", compact = false }: {
  agent: AgentChoice & Pick<AgentRef, "name">;
  step?: string;
  compact?: boolean;
}) {
  const harnesses = useHarnesses();
  const title = agentTitle(harnesses, agent);
  return <Badge data-agent-badge data-harness={agent.options?.harness} title={title}>
    <HarnessMark harness={agent.options?.harness} className="text-text-primary" />
    {agent.name !== step && <span className="text-text-primary">{agent.name}</span>}
    <span className="min-w-0 truncate font-mono font-normal">{compact ? agentSummary(harnesses, agent, "default") : agentSummary(harnesses, agent)}</span>
    <span className="sr-only">{title}</span>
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
