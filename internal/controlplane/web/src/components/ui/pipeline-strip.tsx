import type { ComponentProps, ReactNode } from "react";
import { cn, focusRing, pressable } from "@/lib/utils";
import type { AndonState } from "@/components/ui/status";

const edges: Partial<Record<AndonState, string>> = {
  stopped: "border-(--status-stopped)",
  attention: "border-(--status-attention)",
  running: "border-(--status-running)",
};

// PipelineStrip draws a pipeline's steps left to right, in the order they run,
// in a labelled region that scrolls sideways before it ever widens the page.
// Its children are PipelineNodes.
export function PipelineStrip({ label, className, children, ...props }: Omit<ComponentProps<"section">, "aria-label"> & { label: string }) {
  return <section data-pipeline aria-label={label} className={cn("relative min-w-0 overflow-x-auto", className)} {...props}>
    <ol className="flex w-max min-w-full items-stretch gap-2 p-px">{children}</ol>
  </section>;
}

// PipelineNode is one step: a glyph and a name, a line of meta under them,
// and a footer such as the agents the step runs. It is a button when it
// opens something and a plain tile when it does not (disabled). edge colours
// the border for a step that stopped, waits or runs; selected is the step
// whose dialog is open; dashed is a step that has not run. The rest of the
// props go to the list item, such as the step's data-state.
export function PipelineNode({ glyph, name, nameClassName, meta, metaClassName, footer, label, edge, dashed = false, selected = false, popup, disabled = false, onClick, ...props }: Omit<ComponentProps<"li">, "className" | "onClick" | "children"> & {
  glyph: ReactNode;
  name: ReactNode;
  nameClassName?: string;
  meta?: ReactNode;
  metaClassName?: string;
  footer?: ReactNode;
  label?: string;
  edge?: AndonState;
  dashed?: boolean;
  selected?: boolean;
  popup?: ComponentProps<"button">["aria-haspopup"];
  disabled?: boolean;
  onClick?: ComponentProps<"button">["onClick"];
}) {
  return <li {...props} className="flex min-w-36 flex-1">
    <button
      type="button"
      data-pipeline-node
      disabled={disabled}
      onClick={onClick}
      aria-label={label}
      aria-haspopup={popup}
      aria-expanded={popup ? selected : undefined}
      data-selected={selected || undefined}
      className={cn(
        "flex w-full min-w-0 flex-col items-start gap-1 rounded-element border border-border-subtle bg-background-surface px-3 py-2 text-left",
        "enabled:hover:bg-background-hover disabled:cursor-default",
        dashed && "border-dashed",
        edge && edges[edge],
        selected && "border-accent bg-background-hover",
        pressable,
        focusRing,
      )}
    >
      <span className="flex w-full min-w-0 items-center gap-2">
        <span className="flex size-(--size-icon-md) shrink-0 items-center justify-center">{glyph}</span>
        <span data-pipeline-name className={cn("min-w-0 truncate font-mono text-sm", nameClassName)}>{name}</span>
      </span>
      <span data-pipeline-meta className={cn("pl-6 text-xs tabular-nums", metaClassName)}>{meta}</span>
      {footer}
    </button>
  </li>;
}
