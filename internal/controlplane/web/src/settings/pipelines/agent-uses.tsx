import { ArrowRight } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Code } from "@/components/ui/code";
import type { Agent, AgentUse } from "@/gen/jidoka/v1/agents_pb";
import { AgentBadge } from "../../agent-badge";
import { agentOverridden } from "./pipelines";

// AgentUses is where an agent runs: each pipeline step that runs it, on the
// harness and model that step gives it. fileAgentFor is the agent file a use
// belongs to, to say when the step overrides what the file says.
export function AgentUses<Use extends AgentUse>({ uses, fileAgentFor, label }: { uses: Use[]; fileAgentFor: (use: Use) => Agent; label: string }) {
  return <ul aria-label={label} className="m-0 flex list-none flex-col gap-2 p-0 text-sm">
    {uses.map((use, index) => {
      const file = fileAgentFor(use);
      return <li key={`${use.pipeline}-${use.step}-${index}`} data-use className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <span className="inline-flex items-center gap-1 text-text-secondary">
          <Code>{use.pipeline}</Code>
          {use.step && <><ArrowRight className="size-(--size-icon-sm)" aria-hidden="true" /><Code>{use.step}</Code></>}
        </span>
        <AgentBadge agent={{ name: file.name, harness: use.harness, model: use.model }} step={use.step || file.name} />
        {agentOverridden(use, file) && <Badge>Overridden</Badge>}
      </li>;
    })}
  </ul>;
}
