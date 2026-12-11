import { StatusBadge } from "@/components/ui/badge";
import type { AndonState } from "@/components/ui/status";
import type { Job } from "@/gen/jidoka/v1/jobs_pb";
import { stateLabels, type JobStateName } from "../jobs";

// The andon state for each UI job state (docs/design-system.md, the jobStates
// table).
const andonOf: Record<JobStateName, AndonState> = {
  failed: "stopped",
  needs_you: "attention",
  waiting: "attention",
  running: "running",
  waiting_for_ci: "running",
  queued: "queued",
  done: "done",
  cancelled: "cancelled",
};

// gateTitle is the question a paused job asks, for its badge's tooltip.
export function gateTitle(job: Job | undefined): string {
  const gate = job?.gate;
  if (gate?.message) return gate.step ? `Gate (${gate.step}): ${gate.message}` : `Gate: ${gate.message}`;
  return gate?.step ? `Gate: ${gate.step}` : "Waiting for gate approval";
}

// JobStatus is a job's state as its andon badge.
export function JobStatus({ state, job }: { state: JobStateName; job?: Job }) {
  return <StatusBadge state={andonOf[state] || "stopped"} data-state={state} title={state === "waiting" ? gateTitle(job) : undefined}>
    {stateLabels[state] || state}
  </StatusBadge>;
}
