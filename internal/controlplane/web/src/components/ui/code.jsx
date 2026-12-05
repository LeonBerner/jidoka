import { cn } from "@/lib/utils";

// Code is an identifier set in mono: a job ID, a SHA, a step name, a model.
/** @param {{ className?: string, [prop: string]: any }} props */
export function Code({ className, ...props }) {
  return <code data-slot="code" className={cn("rounded-inner bg-background-hover px-1 font-mono text-[0.9em] text-text-primary tabular-nums", className)} {...props} />;
}

// CodeBlock is a well of mono lines: a step's log, a config snippet. Lines
// wrap so nothing is hidden past the edge.
/** @param {{ className?: string, [prop: string]: any }} props */
export function CodeBlock({ className, ...props }) {
  return <pre data-slot="code-block" className={cn("m-0 overflow-auto rounded-container border border-border-subtle bg-background-sunken p-3 font-mono text-sm break-words whitespace-pre-wrap text-text-primary", className)} {...props} />;
}
