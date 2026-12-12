import { HistoryKind, StepState, type HistoryEntry, type PipelineStep, type Run } from "@/gen/jidoka/v1/jobs_pb";
import type { JobStateName } from "../jobs";
import type { RunView, StepStateName } from "../step-log";

// StepTab is what the step panel shows of its step: what the step printed,
// what an agent step's agent did, the change its run kept, or the route its
// run's agent left.
export type StepTab = "log" | "transcript" | "changes" | "route";

// Selection is what the step panel shows: a run, one of its steps, and a tab.
export type Selection = { runId: string; step: string; tab: StepTab };

// Choice is what a person picked on the page. A step picked while an earlier
// run was the latest is let go once a newer run starts, so the page follows
// the work again; the tab stays.
export type Choice = { tab: StepTab; step?: { runId: string; name: string; latestRunId: string } };

export const firstChoice: Choice = { tab: "log" };

const looksFirst = new Set<StepStateName>(["running", "waiting", "held", "failed", "timed_out", "denied"]);

// focusStep is the step of a run to look at first: the one running, waiting on
// a person or that stopped the run, or else the last one that ran.
export function focusStep(view: RunView): string {
  const steps = view.steps;
  return (steps.find(step => looksFirst.has(step.state))
    ?? steps.findLast(step => step.state !== "pending" && step.state !== "skipped")
    ?? steps[0])?.name ?? "";
}

// selectionOf is what the step panel shows for a choice: the step picked, or,
// when none is picked or a newer run has started since, the step to look at
// first in the latest run. A job with no run has nothing to show.
export function selectionOf(choice: Choice, views: RunView[]): Selection | null {
  const latest = views.at(-1);
  if (!latest) return null;
  const picked = choice.step;
  const view = picked && picked.latestRunId === latest.run.id ? views.find(each => each.run.id === picked.runId) : undefined;
  if (!picked || !view) return { runId: latest.run.id, step: focusStep(latest), tab: choice.tab };
  const step = view.steps.some(each => each.name === picked.name) ? picked.name : focusStep(view);
  return { runId: view.run.id, step, tab: choice.tab };
}

// pickStep is the choice of one step of a run. Picking a run picks the step to
// look at first in it.
export function pickStep(choice: Choice, views: RunView[], runId: string, name?: string): Choice {
  const view = views.find(each => each.run.id === runId);
  const latest = views.at(-1);
  if (!view || !latest) return choice;
  return { ...choice, step: { runId, name: name ?? focusStep(view), latestRunId: latest.run.id } };
}

export function pickTab(choice: Choice, tab: StepTab): Choice {
  return { ...choice, tab };
}

// RunEntry is a run in the runs column: open with its steps, or one line that
// says how it ended.
export type RunEntry = { view: RunView; open: boolean };

// runsColumn is the runs column: every run, newest first, the latest and the
// one whose step is shown open, and every other run one line.
export function runsColumn(views: RunView[], selection: Selection | null): RunEntry[] {
  const latest = views.at(-1)?.run.id;
  return views.map(view => ({ view, open: view.run.id === latest || view.run.id === selection?.runId })).reverse();
}

// repliesByRun is what people replied to a job, oldest first, by the run that
// read it: why that run started. A reply no run has read yet is under "".
export function repliesByRun(history: HistoryEntry[]): Map<string, HistoryEntry[]> {
  const replies = new Map<string, HistoryEntry[]>();
  for (const entry of history) {
    if (entry.kind !== HistoryKind.COMMENT) continue;
    replies.set(entry.consumedByRun, [...replies.get(entry.consumedByRun) ?? [], entry]);
  }
  return replies;
}

// runLabel names a run: a merge gate run as one, any other by its number.
export function runLabel({ mergeGate, number }: RunView): string {
  return mergeGate ? "Merge gate run" : `Run ${number}`;
}

// Ending is how a run ended or where it stands, in words, and the step it
// names, set apart because a step is an identifier.
export type Ending = { words: string; step?: string };

export function runEnding({ run, outcome, gate }: RunView): Ending {
  const at = (words: string, step: string): Ending => step ? { words: `${words} at`, step } : { words };
  switch (outcome) {
    case "succeeded": return { words: "Succeeded" };
    case "failed": return at("Failed", run.failedStep);
    case "timed_out": return at("Timed out", gate || run.failedStep);
    case "approved": return at("Approved", gate);
    case "denied": return at("Denied", gate);
    case "waiting": return at("Waiting", gate);
    case "cancelled": return { words: "Cancelled" };
    case "interrupted": return { words: "Its runner went away" };
    case "running": return { words: "Running" };
    case "queued": return { words: "Queued" };
    default: return { words: "" };
  }
}

// resumableSteps are the steps a failed job can run again from, in the
// workspace its latest run saved when it failed: those after checkout, up to
// and including the step that failed. RerunJob refuses any other.
export function resumableSteps(state: JobStateName, latest: Run | undefined, planned: PipelineStep[] = []): string[] {
  if (state !== "failed" || !latest?.hasCheckpoint) return [];
  const failed = latest.failedStep || latest.steps.find(step => step.state === StepState.FAILED || step.state === StepState.TIMED_OUT)?.name || "";
  const order = (planned.length ? planned : latest.steps).map(step => step.name);
  const end = order.indexOf(failed);
  if (end < 0) return [];
  return order.slice(Math.max(1, order.indexOf("checkout") + 1), end + 1);
}
