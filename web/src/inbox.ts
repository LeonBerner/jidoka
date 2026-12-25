import type { MessageInitShape } from "@bufbuild/protobuf";
import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { UserRole, type GetMeResponse } from "@/gen/jidoka/v1/identity_pb";
import { JobSort, JobState, type Job, type ListJobsRequestSchema } from "@/gen/jidoka/v1/jobs_pb";
import { timestampMillis } from "@/lib/timestamp";

export const inboxRequest: MessageInitShape<typeof ListJobsRequestSchema> = {
  states: [JobState.WAITING, JobState.PR_READY, JobState.FAILED],
  sort: JobSort.UPDATED,
  limit: 100,
};

export const failedWindowMillis = 7 * 24 * 60 * 60 * 1000;

export function canDecideGates(role: UserRole | undefined): boolean {
  return role !== UserRole.VIEWER;
}

type Me = Pick<GetMeResponse, "identity"> | null | undefined;

export function viewerHandle(me: Me): string {
  const identity = me?.identity;
  if (identity?.case === "user") return identity.value.githubLogin;
  if (identity?.case === "tokenName") return identity.value;
  return "";
}

export type InboxItem = { kind: "gate" | "hold" | "push" | "budget" | "failed"; job: Job; since: Timestamp | undefined };

function byAutomation(job: Job): boolean {
  return job.source === "schedule" || job.source === "trigger";
}

function isHeld(job: Job): boolean {
  return job.state === JobState.PR_READY && !job.pullRequest?.waitsForChecks;
}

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
