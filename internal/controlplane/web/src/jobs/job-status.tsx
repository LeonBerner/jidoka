import { StatusBadge } from "@/components/ui/badge";
import type { Job } from "@/gen/jidoka/v1/jobs_pb";
import { stateLabels, type JobStateName } from "../jobs";

// The andon state and word for each UI job state (docs/design-system.md, the
// jobStates table). A job paused at a gate asks for an approval, so it says so.
const andonOf: Record<JobStateName, "stopped" | "attention" | "running" | "queued" | "done" | "cancelled"> = {
  failed: "stopped",
  needs_you: "attention",
  waiting: "attention",
  running: "running",
  waiting_for_ci: "running",
  queued: "queued",
  done: "done",
  cancelled: "cancelled",
};

const labelOf: Record<JobStateName, string> = { ...stateLabels, waiting: "Needs approval" };

// needsPerson is true of a job that waits on someone: a gate or a review. The
// list and the board set it on the attention ground, so it stands out before
// its badge is read.
export function needsPerson(state: JobStateName): boolean {
  return andonOf[state] === "attention";
}

// gateTitle is the question a paused job asks, for its badge's tooltip.
export function gateTitle(job: Job | undefined): string {
  const gate = job?.gate;
  if (gate?.message) return gate.step ? `Gate (${gate.step}): ${gate.message}` : `Gate: ${gate.message}`;
  return gate?.step ? `Gate: ${gate.step}` : "Waiting for gate approval";
}

// JobStatus is a job's state as its andon badge.
export function JobStatus({ state, job }: { state: JobStateName; job?: Job }) {
  return <StatusBadge state={andonOf[state] || "stopped"} data-state={state} title={state === "waiting" ? gateTitle(job) : undefined}>
    {labelOf[state] || state}
  </StatusBadge>;
}
