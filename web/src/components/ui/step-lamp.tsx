import type { ReactNode } from "react";
import { andon, type AndonState } from "@/components/ui/status";
import { cn } from "@/components/class-names";

const lamps: Record<AndonState, string> = {
  stopped: "bg-(--status-stopped)",
  attention: "bg-(--status-attention)",
  running: "bg-(--status-running)",
  queued: "inset-ring inset-ring-border-strong",
  done: "bg-(--status-done)",
  cancelled: "bg-(--status-cancelled)",
};

const labels: Record<AndonState, string> = {
  stopped: "text-(--status-stopped-fg)",
  attention: "text-(--status-attention-fg)",
  running: "text-(--status-running-fg)",
  queued: "text-text-tertiary",
  done: "text-text-secondary",
  cancelled: "text-text-tertiary",
};

export function StepLamp({ state, label, className }: { state: AndonState; label?: ReactNode; className?: string }) {
  return <span data-slot="step-lamp" data-andon={state} data-lit={state !== "queued"} className={cn("inline-flex min-w-0 items-center gap-2 font-mono text-xs", labels[state], className)}>
    <span aria-hidden="true" className={cn("size-2 shrink-0 rounded-inner", lamps[state])} />
    {label}
    <span className="sr-only">{label ? `, ${andon[state].label}` : andon[state].label}</span>
  </span>;
}

export function UnlitLamp({ label, gate = false, className }: { label: ReactNode; gate?: boolean; className?: string }) {
  return <span data-slot="unlit-lamp" data-gate={gate || undefined} className={cn("inline-flex min-w-0 items-center gap-2 font-mono text-xs text-text-secondary", className)}>
    <span aria-hidden="true" className={cn("size-2 shrink-0 rounded-inner inset-ring", gate ? "inset-ring-(--status-attention)" : "inset-ring-border-strong")} />
    {label}
    {gate && <span className="sr-only">, gate</span>}
  </span>;
}
