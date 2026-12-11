import { StatusBadge } from "@/components/ui/badge";
import type { AndonState } from "@/components/ui/status";
import type { RunnerState } from "./fleet";

// The andon state and word for what a runner is doing (docs/design-system.md):
// busy is running work, online is ready for it, and a runner that stopped
// answering is a stopped line.
const badges: Record<RunnerState, { state: AndonState; label: string }> = {
  busy: { state: "running", label: "Busy" },
  online: { state: "done", label: "Online" },
  offline: { state: "stopped", label: "Not responding" },
};

export function RunnerStatus({ state, className }: { state: RunnerState; className?: string }) {
  const badge = badges[state];
  return <StatusBadge state={badge.state} data-runner-state={state} className={className}>{badge.label}</StatusBadge>;
}
