import React from "react";
import { ArrowRight } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Code } from "@/components/ui/code";
import { AgentBadge } from "../../agent-badge.jsx";
import { agentOverridden } from "../../settings.js";

// AgentUses lists the steps that run an agent: the pipeline and step, what
// runs it there, and whether that differs from the agent's own file.
export function AgentUses({ uses, fileAgentFor, label }) {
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
