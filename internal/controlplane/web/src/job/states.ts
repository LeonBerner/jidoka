import { CircleDashed, GitMerge, Minus, type LucideIcon } from "lucide-react";
import { PullRequestState, type Job } from "@/gen/jidoka/v1/jobs_pb";
import type { JobStateName } from "../jobs";
import type { AndonState } from "@/components/ui/status";
import { stepTime, type RunOutcome, type StepStateName, type StepView } from "../step-log";

// jobAndon is how a job's UI state (jobState in jobs.ts) reads on the andon:
// the token family, and the word when it is not the family's own. A job whose
// pull request merged is done and says Merged with git-merge.
export function jobAndon(state: JobStateName, job?: Pick<Job, "pullRequest">): { state: AndonState; label: string; icon?: LucideIcon } {
  switch (state) {
    case "failed": return { state: "stopped", label: "Failed" };
    case "needs_you": return { state: "attention", label: "Needs you" };
    case "waiting": return { state: "attention", label: "Needs approval" };
    case "running": return { state: "running", label: "Running" };
    case "waiting_for_ci": return { state: "running", label: "Waiting for CI" };
    case "queued": return { state: "queued", label: "Queued" };
    case "done": return job?.pullRequest?.state === PullRequestState.MERGED
      ? { state: "done", label: "Merged", icon: GitMerge }
      : { state: "done", label: "Done" };
    default: return { state: "cancelled", label: "Cancelled" };
  }
}

// stepAndon is the andon state of a step's state, per docs/design-system.md.
// A skipped or pending step gets its own icon, so it does not read as
// cancelled or queued work.
const steps: Partial<Record<StepStateName, { state: AndonState; icon?: LucideIcon }>> = {
  failed: { state: "stopped" },
  timed_out: { state: "stopped" },
  denied: { state: "stopped" },
  waiting: { state: "attention" },
  held: { state: "attention" },
  running: { state: "running" },
  pending: { state: "queued", icon: CircleDashed },
  succeeded: { state: "done" },
  approved: { state: "done" },
  skipped: { state: "cancelled", icon: Minus },
  cancelled: { state: "cancelled" },
};

export function stepAndon(state: StepStateName): { state: AndonState; icon?: LucideIcon } {
  return steps[state] || { state: "cancelled", icon: Minus };
}

// stepWords is each step state in a word.
export const stepWords: Record<StepStateName, string> = { succeeded: "Passed", approved: "Approved", held: "Held", waiting: "Waiting", running: "Running", failed: "Failed", denied: "Denied", timed_out: "Timed out", cancelled: "Cancelled", skipped: "Skipped", pending: "Pending", unknown: "" };

// stepStatusText is what a step says beside its name: how long it took or
// has run, or, when time says nothing, its state in a word.
export function stepStatusText(step: Pick<StepView, "state" | "kind" | "resumed" | "startedAt" | "durationMillis">, now: number, fallbackToWord = false): string {
  if (step.state === "approved") return "Approved";
  if (step.state === "denied") return "Denied";
  if (step.state === "held") return "Held";
  if (step.state === "waiting") return "Waiting";
  if (step.state === "pending") return "Pending";
  if (step.state === "skipped") return step.resumed ? "Resumed" : "Skipped";
  if (step.state === "timed_out") return stepTime(step, now) || "Timed out";
  if (step.state === "cancelled") return stepTime(step, now) || "Cancelled";
  const timed = stepTime(step, now);
  return timed || (fallbackToWord ? stepWords[step.state] : "");
}

// stepTone is the colour of a step's status text: the state's text colour for
// a state a person should see, and tertiary for a plain duration.
export function stepTone(state: StepStateName): string {
  const { state: andon } = stepAndon(state);
  if (andon === "stopped" || andon === "attention") return `text-(--status-${andon}-fg)`;
  if (state === "approved") return "text-(--status-done-fg)";
  return "text-text-tertiary";
}

// runAndon is the andon state of where a run stands, for the line a run that
// is not open shows.
const runs: Record<RunOutcome, AndonState> = {
  queued: "queued",
  running: "running",
  waiting: "attention",
  approved: "done",
  succeeded: "done",
  failed: "stopped",
  denied: "stopped",
  timed_out: "stopped",
  interrupted: "stopped",
  cancelled: "cancelled",
  unknown: "cancelled",
};

export function runAndon(outcome: RunOutcome): AndonState {
  return runs[outcome];
}
