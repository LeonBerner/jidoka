import { StatusBadge } from "@/components/ui/badge";
import type { AndonState } from "@/components/ui/status";
import type { RunnerState } from "./fleet";

// From docs/design-system.md: a runner that stopped answering is a stopped
// line.
const badges: Record<RunnerState, { state: AndonState; label: string }> = {
  busy: { state: "running", label: "Busy" },
  online: { state: "done", label: "Online" },
  offline: { state: "stopped", label: "Not responding" },
};

export function RunnerStatus({ state, className }: { state: RunnerState; className?: string }) {
  const badge = badges[state];
  return <StatusBadge state={badge.state} data-runner-state={state} className={className}>{badge.label}</StatusBadge>;
}
