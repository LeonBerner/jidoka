import type { MessageInitShape } from "@bufbuild/protobuf";
import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { UserRole, type GetMeResponse } from "@/gen/jidoka/v1/identity_pb";
import { JobSort, JobState, type Job, type ListJobsRequestSchema } from "@/gen/jidoka/v1/jobs_pb";
import { timestampMillis } from "@/lib/timestamp";

// The inbox is what waits on the person signed in:
//   - every job paused at a gate they may decide
//   - every pull request held for a person to merge
//   - every push the push guard held in the last week
//   - every job over its budget in the last week that they or an automation started
//   - then every other job they started that failed in the last week
//
// This file works it out from one job list. So the nav count, Home's Needs you and
// the command palette all say the same thing.

export const inboxRequest: MessageInitShape<typeof ListJobsRequestSchema> = {
  states: [JobState.WAITING, JobState.PR_READY, JobState.FAILED],
  sort: JobSort.UPDATED,
  limit: 100,
};

// A rerun moves a failed job out sooner. After a week it is history, and the Jobs
// list's Failed filter still has it.
export const failedWindowMillis = 7 * 24 * 60 * 60 * 1000;

// The API lets anyone with run access decide. A viewer reads only.
export function canDecideGates(role: UserRole | undefined): boolean {
  return role !== UserRole.VIEWER;
}

type Me = Pick<GetMeResponse, "identity"> | null | undefined;

// viewerHandle is the name the API records in a job's createdBy for the person
// signed in.
export function viewerHandle(me: Me): string {
  const identity = me?.identity;
  if (identity?.case === "user") return identity.value.githubLogin;
  if (identity?.case === "tokenName") return identity.value;
  return "";
}

// since is when the item began waiting or failing.
export type InboxItem = { kind: "gate" | "hold" | "push" | "budget" | "failed"; job: Job; since: Timestamp | undefined };

// A job a schedule or a trigger started has nobody who started it, and the team
// set the cap it hit.
function byAutomation(job: Job): boolean {
  return job.source === "schedule" || job.source === "trigger";
}

// A held pull request waits for a person to merge it, rather than for its checks.
function isHeld(job: Job): boolean {
  return job.state === JobState.PR_READY && !job.pullRequest?.waitsForChecks;
}

// Gates come first, then held pull requests, then held pushes, then jobs over
// budget. In each of these, the one that waited longest is on top. Failures come
// last, the newest on top.
//
// A held push waits on anyone who may run jobs, whoever started the job, so an
// automation's is seen too. A job over budget waits on whoever started it, and an
// automation's on anyone who may run jobs. A viewer reads only, so only their
// failures wait on them.
export function inboxItems(list: Job[] = [], { me, role, now = Date.now() }: { me?: Me; role?: UserRole; now?: number } = {}): InboxItem[] {
  const handle = viewerHandle(me);
  const decides = canDecideGates(role);
  const gates: InboxItem[] = decides
    ? list.filter(job => job.state === JobState.WAITING).map(job => ({ kind: "gate", job, since: job.gate?.waitingSince ?? job.updatedAt }))
    : [];
  const holds: InboxItem[] = decides
    ? list.filter(isHeld).map(job => ({ kind: "hold", job, since: job.pullRequest?.stateChangedAt ?? job.updatedAt }))
    : [];
  const failures = list.filter(job => job.state === JobState.FAILED && now - timestampMillis(job.updatedAt) <= failedWindowMillis);
  const pushes: InboxItem[] = decides
    ? failures.filter(job => job.heldPush).map(job => ({ kind: "push", job, since: job.updatedAt }))
    : [];
  const overBudget = (job: Job) => decides && !job.heldPush && job.overBudget !== undefined && (byAutomation(job) || (Boolean(handle) && job.createdBy === handle));
  const budgets: InboxItem[] = failures.filter(overBudget).map(job => ({ kind: "budget", job, since: job.updatedAt }));
  const failed: InboxItem[] = handle
    ? failures
      .filter(job => job.createdBy === handle && !(decides && job.heldPush) && !overBudget(job))
      .map(job => ({ kind: "failed", job, since: job.updatedAt }))
    : [];
  const at = (item: InboxItem) => timestampMillis(item.since) || 0;
  const oldestFirst = (a: InboxItem, b: InboxItem) => at(a) - at(b);
  return [...gates.sort(oldestFirst), ...holds.sort(oldestFirst), ...pushes.sort(oldestFirst), ...budgets.sort(oldestFirst), ...failed.sort((a, b) => at(b) - at(a))];
}
