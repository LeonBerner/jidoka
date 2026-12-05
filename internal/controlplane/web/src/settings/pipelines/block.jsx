import React from "react";
import { CodeBlock } from "@/components/ui/code";
import { cn } from "@/lib/utils";

// Block is one labelled piece of an inspector: what it is, then its content.
export function Block({ title, className, children }) {
  return <section className={cn("flex min-w-0 flex-col gap-2", className)}>
    <h3 className="text-xs font-medium text-text-secondary">{title}</h3>
    {children}
  </section>;
}

// Lines is a script, command or prompt in a well that scrolls before it grows
// past a screen.
export function Lines({ children, ...props }) {
  return <CodeBlock className="max-h-80" {...props}>{children}</CodeBlock>;
}

// FrontMatter is an agent file's front matter as it reads in the file.
export function FrontMatter({ text }) {
  if (!text) return null;
  return <Block title="Front matter"><Lines>{`---\n${text}\n---`}</Lines></Block>;
}
