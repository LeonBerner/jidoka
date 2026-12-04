import React from "react";
import { StatusIcon } from "@/components/ui/status-icon";
import { cn, focusRing, pressable } from "@/lib/utils";
import { AgentBadges } from "../agent-badge.jsx";
import { stepAndon, stepStatusText, stepTone, stepWords } from "./states.js";

// edges are the node borders that say where the line stopped or waits. Every
// other node keeps the neutral edge: its icon and word carry its state.
const edges = {
  stopped: "border-(--status-stopped)",
  attention: "border-(--status-attention)",
  running: "border-(--status-running)",
};

// Pipeline draws a pipeline's steps left to right, in the order they run. Each
// node shows how far the latest attempt got. Choosing one opens its output
// in the step list below; a node with no output to open is not a control.
// A compact pipeline, inside a chained job, leaves the agents out.
export function Pipeline({ nodes, onChoose, now = Date.now(), compact = false, ariaLabel = "Pipeline" }) {
  return <section data-pipeline aria-label={ariaLabel} className="relative min-w-0 overflow-x-auto">
    <ol className="flex w-max min-w-full items-stretch gap-2 p-px">
      {nodes.map(step => {
        const { state, icon } = stepAndon(step.state);
        const empty = !onChoose || (!step.output && !step.error);
        const meta = stepStatusText(step, now, true);
        return <li key={step.name} data-state={step.state} className="flex min-w-36 flex-1">
          <button
            type="button"
            data-pipeline-node
            disabled={empty}
            onClick={onChoose ? () => onChoose(step.name) : undefined}
            aria-label={`${step.name}: ${stepWords[step.state] || step.state}`}
            className={cn(
              "flex w-full min-w-0 flex-col items-start gap-1 rounded-element border border-border-subtle bg-background-surface px-3 py-2 text-left",
              "enabled:hover:bg-background-hover disabled:cursor-default",
              step.state === "pending" && "border-dashed",
              edges[state],
              pressable,
              focusRing,
            )}
          >
            <span className="flex w-full min-w-0 items-center gap-2">
              <StatusIcon state={state} icon={icon} />
              <span data-pipeline-name className={cn("min-w-0 truncate font-mono text-sm", step.state === "skipped" || step.state === "pending" ? "text-text-secondary" : "font-medium text-text-primary")}>{step.name}</span>
            </span>
            <span data-pipeline-meta className={cn("pl-6 text-xs tabular-nums", stepTone(step.state))}>{meta}</span>
            {!compact && <AgentBadges agents={step.agents} step={step.name} compact className="mt-1 w-full flex-col items-start" />}
          </button>
        </li>;
      })}
    </ol>
  </section>;
}
