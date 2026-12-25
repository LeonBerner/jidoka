import type { ElementType, ReactNode } from "react";
import { CodeBlock } from "@/components/ui/code";
import { cn } from "@/components/class-names";

export function Block({ title, heading: Heading = "h3", className, children }: { title: ReactNode; heading?: ElementType; className?: string; children: ReactNode }) {
  return <section className={cn("flex min-w-0 flex-col gap-2", className)}>
    <Heading className="text-xs font-medium text-text-secondary">{title}</Heading>
    {children}
  </section>;
}

export function Lines({ children }: { children: string }) {
  return <CodeBlock className="max-h-80">{children}</CodeBlock>;
}

export function FrontMatter({ text, heading }: { text: string; heading?: ElementType }) {
  if (!text) return null;
  return <Block heading={heading} title="Front matter"><Lines>{`---\n${text}\n---`}</Lines></Block>;
}
