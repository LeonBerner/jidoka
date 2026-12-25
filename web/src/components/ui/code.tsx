import type { ComponentProps } from "react";
import { cn } from "@/components/class-names";

export function Code({ className, ...props }: ComponentProps<"code">) {
  return <code data-slot="code" className={cn("rounded-inner bg-background-hover px-1 font-mono text-[0.9em] text-text-primary tabular-nums", className)} {...props} />;
}

export function CodeBlock({ className, ...props }: ComponentProps<"pre">) {
  return <pre data-slot="code-block" className={cn("m-0 overflow-auto rounded-container border border-border-subtle bg-background-sunken p-3 text-left font-mono text-sm break-words whitespace-pre-wrap text-text-primary", className)} {...props} />;
}
