import type { LucideIcon } from "lucide-react";
import { andon, type AndonState } from "@/components/ui/status";
import { cn } from "@/components/class-names";

const tones: Record<AndonState, string> = {
  stopped: "text-(--status-stopped)",
  attention: "text-(--status-attention)",
  running: "text-(--status-running)",
  queued: "text-(--status-queued)",
  done: "text-(--status-done)",
  cancelled: "text-(--status-cancelled)",
};

export function StatusIcon({ state, icon, label, className }: { state: AndonState; icon?: LucideIcon; label?: string; className?: string }) {
  const meaning = andon[state];
  const Icon = icon || meaning.icon;
  const spins = meaning.spins && !icon;
  return <Icon
    data-slot="status-icon"
    data-andon={state}
    role={label ? "img" : undefined}
    aria-label={label || undefined}
    aria-hidden={label ? undefined : "true"}
    className={cn("size-(--size-icon-md) shrink-0", tones[state], spins && "motion-safe:animate-spin-running", className)}
  />;
}
