import type { AndonState } from "@/components/ui/status";
import { PullRequestState, type ChecksSummary, type ChildJob, type LaterJob } from "@/gen/jidoka/v1/jobs_pb";
import { stateName, type JobStateName, type WithPullRequest } from "@/shared/jobs";

export function workCount(children: ChildJob[]): { merged: number; total: number } | null {
  const waiting = children.flatMap(child => child.later).filter(later => !later.willNotStart).length;
  if (!waiting && !children.some(child => child.pullRequest)) return null;
  const merged = children.filter(child => child.pullRequest?.state === PullRequestState.MERGED).length;
  return { merged, total: children.length + waiting };
}

export function checksLine(checks: ChecksSummary | undefined): { state: AndonState; text: string } | null {
  if (!checks) return null;
  const total = checks.passed + checks.failed + checks.pending;
  if (!total) return { state: "queued", text: "No checks yet" };
  if (checks.failed) return { state: "stopped", text: `${checks.failed} of ${total} ${total === 1 ? "check" : "checks"} failed` };
  if (checks.pending) return { state: "running", text: `${checks.pending} of ${total} ${total === 1 ? "check" : "checks"} running` };
  return { state: "done", text: total === 1 ? "1 check passed" : `${total} checks passed` };
}

export function laterLine(later: LaterJob, before: string): { state: AndonState; text: string } {
  if (later.willNotStart) return { state: "cancelled", text: `Will not start. ${later.willNotStart}` };
  const event = later.when === "on_pr" ? "open" : "merge";
  return { state: "queued", text: `Waits for the pull request in ${before} to ${event}` };
}

export function depthOf(child: ChildJob, children: ChildJob[], root: string): number {
  const byId = new Map(children.map(each => [each.id, each]));
  let depth = 0;
  for (let parent = child.parentId; parent && parent !== root && depth < children.length; parent = byId.get(parent)?.parentId ?? "") depth++;
  return depth;
}

export function childState(child: Pick<ChildJob, "state" | "waitsForChecks">): JobStateName {
  return stateName(child.state, child.waitsForChecks);
}

export function mergedBy(job: WithPullRequest | undefined): string {
  const by = job?.pullRequest?.mergedBy ?? "";
  return by === "jidoka" ? "Jidoka" : by;
}
