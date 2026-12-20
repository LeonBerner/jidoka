import type { ReactNode } from "react";
import { cn } from "@/lib/utils";
import { andon, type AndonState } from "@/components/ui/status";
import { TextLink } from "@/components/ui/text-link";

// Problem says one thing set up wrong where it shows, in the state it puts the
// line in:
//   - a branch that no check guards needs someone (attention)
//   - a repository that Jidoka cannot read stopped (stopped)
export function Problem({ state = "attention", href, fix = "Read how", className = "", children }: {
  state?: AndonState;
  href?: string;
  fix?: string;
  className?: string;
  children?: ReactNode;
}) {
  const Icon = andon[state].icon;
  return <p data-slot="problem" data-andon={state} className={cn("flex min-w-0 items-start gap-2 text-sm text-pretty", tones[state], className)}>
    <span className="flex h-(--text-sm--line-height) shrink-0 items-center"><Icon className="size-(--size-icon-sm)" aria-hidden="true" /></span>
    <span className="min-w-0">
      {children}
      {href && <> <TextLink href={href} external={!href.startsWith("#")}>{fix}</TextLink></>}
    </span>
  </p>;
}

const tones: Record<AndonState, string> = {
  stopped: "text-(--status-stopped-fg)",
  attention: "text-(--status-attention-fg)",
  running: "text-(--status-running-fg)",
  queued: "text-(--status-queued-fg)",
  done: "text-(--status-done-fg)",
  cancelled: "text-(--status-cancelled-fg)",
};
