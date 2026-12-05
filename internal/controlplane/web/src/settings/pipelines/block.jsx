import React from "react";
import { CodeBlock } from "@/components/ui/code";
import { cn } from "@/lib/utils";

export function Block({ title, className, children }) {
  return <section className={cn("flex min-w-0 flex-col gap-2", className)}>
    <h3 className="text-xs font-medium text-text-secondary">{title}</h3>
    {children}
  </section>;
}

export function Lines({ children, ...props }) {
  return <CodeBlock className="max-h-80" {...props}>{children}</CodeBlock>;
}

export function FrontMatter({ text }) {
  if (!text) return null;
  return <Block title="Front matter"><Lines>{`---\n${text}\n---`}</Lines></Block>;
}
