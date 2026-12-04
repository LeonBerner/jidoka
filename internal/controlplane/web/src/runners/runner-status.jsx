import React from "react";
import { StatusBadge } from "@/components/ui/badge";

// The andon state and word for what a runner is doing (docs/design-system.md):
// busy is running work, online is ready for it, and a runner that stopped
// answering is a stopped line.
const badges = {
  busy: { state: "running", label: "Busy" },
  online: { state: "done", label: "Online" },
  offline: { state: "stopped", label: "Not responding" },
};

export function RunnerStatus({ state }) {
  const badge = badges[state] || badges.offline;
  return <StatusBadge state={badge.state} data-runner-state={state}>{badge.label}</StatusBadge>;
}
