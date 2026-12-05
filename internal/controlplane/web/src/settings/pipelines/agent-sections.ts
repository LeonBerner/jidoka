import type { Agent } from "@/gen/jidoka/v1/agents_pb";
import { groupAgents, type AgentGroup } from "./pipelines";

// AgentBlock is a titled run of agent rows, and AgentSection is the blocks the
// page shows together, folded away when there is more than one kind to read.
export type AgentBlock = { heading: string; label: string; groups: AgentGroup[] };
export type AgentSection = { key: string; fold?: string; blocks: AgentBlock[] };

export function agentSections(agents: Agent[]): AgentSection[] {
  const grouped = groupAgents(agents);
  const specific = grouped.pipelineGroups.reduce((sum, entry) => sum + entry.groups.length, 0);
  const inUse = grouped.primary.length > 0 || specific > 0;
  const sections: AgentSection[] = [];

  if (grouped.primary.length) {
    sections.push({
      key: "primary",
      blocks: [{ heading: grouped.hasShared ? "Reusable roles" : "", label: grouped.hasShared ? "Reusable agents" : "Agents", groups: grouped.primary }],
    });
  }
  if (grouped.pipelineGroups.length) {
    sections.push({
      key: "pipelines",
      fold: grouped.hasShared ? `Pipeline-specific agents (${specific})` : "",
      blocks: grouped.pipelineGroups.map(({ pipeline, groups }) => ({
        heading: grouped.hasShared ? `Only in ${pipeline}` : pipeline,
        label: grouped.hasShared ? `Agents only in ${pipeline}` : `Agents in ${pipeline}`,
        groups,
      })),
    });
  }
  if (grouped.unused.length) {
    sections.push({
      key: "unused",
      fold: inUse ? `Unused agents (${grouped.unused.length})` : "",
      blocks: [{ heading: inUse ? "" : "Unused agents", label: "Unused agents", groups: grouped.unused }],
    });
  }
  return sections;
}
