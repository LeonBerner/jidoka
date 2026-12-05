import { andon } from "@/components/ui/status";
import { cn } from "@/lib/utils";

// tones are the solid of each state: an icon standing alone on a surface is
// the one place the solid colour is drawn, at 3:1 or better.
const tones = {
  stopped: "text-(--status-stopped)",
  attention: "text-(--status-attention)",
  running: "text-(--status-running)",
  queued: "text-(--status-queued)",
  done: "text-(--status-done)",
  cancelled: "text-(--status-cancelled)",
};

// StatusIcon is a state's icon on its own, in the state's solid, where a word
// beside it says the state: a step row, a pipeline node. label names the state
// for a screen reader when nothing beside the icon does. icon replaces the
// state's own, as a step that was skipped shows a dash.
/** @param {{ state: string, icon?: any, label?: string, className?: string }} props */
export function StatusIcon({ state, icon, label, className }) {
  const known = andon[state] ? state : "queued";
  const meaning = andon[known];
  const Icon = icon || meaning.icon;
  const spins = meaning.spins && !icon;
  return <Icon
    data-slot="status-icon"
    data-andon={known}
    role={label ? "img" : undefined}
    aria-label={label || undefined}
    aria-hidden={label ? undefined : "true"}
    className={cn("size-(--size-icon-md) shrink-0", tones[known], spins && "motion-safe:animate-spin-running", className)}
  />;
}
