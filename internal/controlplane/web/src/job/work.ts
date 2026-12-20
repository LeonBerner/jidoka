import type { AndonState } from "@/components/ui/status";
import { PullRequestState, type ChecksSummary, type ChildJob, type LaterJob } from "@/gen/jidoka/v1/jobs_pb";

// workCount says how many of a piece of work's pull requests merged. It counts
// them out of the linked jobs that made or will make one. Those are each linked
// job, and each that waits to start and still may. It is null when no linked
// job has a pull request yet and none waits, as with a deploy a merge started.
export function workCount(children: ChildJob[]): { merged: number; total: number } | null {
  const waiting = children.flatMap(child => child.later).filter(later => !later.willNotStart).length;
  if (!waiting && !children.some(child => child.pullRequest)) return null;
  const merged = children.filter(child => child.pullRequest?.state === PullRequestState.MERGED).length;
  return { merged, total: children.length + waiting };
}

// checksLine is how an open pull request's checks stand, as a state and words:
// a failed check first, then those still running, then all passed.
export function checksLine(checks: ChecksSummary | undefined): { state: AndonState; text: string } | null {
  if (!checks) return null;
  const total = checks.passed + checks.failed + checks.pending;
  if (!total) return { state: "queued", text: "No checks yet" };
  if (checks.failed) return { state: "stopped", text: `${checks.failed} of ${total} ${total === 1 ? "check" : "checks"} failed` };
  if (checks.pending) return { state: "running", text: `${checks.pending} of ${total} ${total === 1 ? "check" : "checks"} running` };
  return { state: "done", text: total === 1 ? "1 check passed" : `${total} checks passed` };
}

// laterLine says what a linked job that did not start waits for. That is the
// pull request of the job before it, in that job's repository, or why it never
// starts.
export function laterLine(later: LaterJob, before: string): { state: AndonState; text: string } {
  if (later.willNotStart) return { state: "cancelled", text: `Will not start. ${later.willNotStart}` };
  const event = later.when === "on_pr" ? "open" : "merge";
  return { state: "queued", text: `Waits for the pull request in ${before} to ${event}` };
}

// depthOf is how far a linked job is from the job whose page lists it. It is 0
// for one it started, 1 for one that one started, and so on.
export function depthOf(child: ChildJob, children: ChildJob[], root: string): number {
  const byId = new Map(children.map(each => [each.id, each]));
  let depth = 0;
  for (let parent = child.parentId; parent && parent !== root && depth < children.length; parent = byId.get(parent)?.parentId ?? "") depth++;
  return depth;
}
