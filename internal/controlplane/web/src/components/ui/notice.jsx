import { andon } from "@/components/ui/status";
import { cn } from "@/lib/utils";

const grounds = {
  stopped: "bg-(--status-stopped-tint) text-(--status-stopped-fg)",
  attention: "bg-(--status-attention-tint) text-(--status-attention-fg)",
  running: "bg-(--status-running-tint) text-(--status-running-fg)",
  queued: "bg-(--status-queued-tint) text-(--status-queued-fg)",
  done: "bg-(--status-done-tint) text-(--status-done-fg)",
  cancelled: "bg-(--status-cancelled-tint) text-(--status-cancelled-fg)",
};

// Notice is one line of state a person should read, on the state's tint with
// its icon: a job that cannot start because no runner fits it. It is a status,
// not an alarm; ErrorBanner is for a load or an action that failed.
export function Notice({ state = "attention", className, children }) {
  const known = andon[state] ? state : "queued";
  const Icon = andon[known].icon;
  return <div data-slot="notice" data-andon={known} role="status" className={cn("flex min-w-0 items-start gap-2 rounded-container px-4 py-3 text-base", grounds[known], className)}>
    <span className="flex h-5 shrink-0 items-center"><Icon className="size-(--size-icon-md)" aria-hidden="true" /></span>
    <div className="min-w-0 text-pretty">{children}</div>
  </div>;
}
