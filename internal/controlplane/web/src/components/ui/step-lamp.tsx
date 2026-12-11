import type { ReactNode } from "react";
import { andon, type AndonState } from "@/components/ui/status";
import { cn } from "@/lib/utils";

// lamps fill each state's lamp with its solid. A queued step has not started,
// so its lamp stays dark: a hairline outline.
const lamps: Record<AndonState, string> = {
  stopped: "bg-(--status-stopped)",
  attention: "bg-(--status-attention)",
  running: "bg-(--status-running)",
  queued: "inset-ring inset-ring-border-strong",
  done: "bg-(--status-done)",
  cancelled: "bg-(--status-cancelled)",
};

// labels colour the words beside a lamp: the state's text colour where a
// person should look, the secondary ink for finished work, and the tertiary
// ink for work that waits or was stopped on purpose.
const labels: Record<AndonState, string> = {
  stopped: "text-(--status-stopped-fg)",
  attention: "text-(--status-attention-fg)",
  running: "text-(--status-running-fg)",
  queued: "text-text-tertiary",
  done: "text-text-secondary",
  cancelled: "text-text-tertiary",
};

// StepLamp is a step's state as a small square lamp, lit in the state's solid
// or dark while the step is queued. label, such as the step's name, sits
// beside it in mono. A lamp is colour alone, so it always says its state's
// word to a screen reader.
export function StepLamp({ state, label, className }: { state: AndonState; label?: ReactNode; className?: string }) {
  return <span data-slot="step-lamp" data-andon={state} data-lit={state !== "queued"} className={cn("inline-flex min-w-0 items-center gap-2 font-mono text-xs", labels[state], className)}>
    <span aria-hidden="true" className={cn("size-2 shrink-0 rounded-inner", lamps[state])} />
    {label}
    <span className="sr-only">{label ? `, ${andon[state].label}` : andon[state].label}</span>
  </span>;
}

// UnlitLamp is a step of a pipeline, before any job runs it: a dark lamp, its
// outline in the attention solid for a gate, which will stop a job for a
// person. A pipeline's step has no state, so a screen reader hears only that
// it is a gate.
export function UnlitLamp({ label, gate = false, className }: { label: ReactNode; gate?: boolean; className?: string }) {
  return <span data-slot="unlit-lamp" data-gate={gate || undefined} className={cn("inline-flex min-w-0 items-center gap-2 font-mono text-xs text-text-secondary", className)}>
    <span aria-hidden="true" className={cn("size-2 shrink-0 rounded-inner inset-ring", gate ? "inset-ring-(--status-attention)" : "inset-ring-border-strong")} />
    {label}
    {gate && <span className="sr-only">, gate</span>}
  </span>;
}
