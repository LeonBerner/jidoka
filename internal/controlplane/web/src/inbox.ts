import type { MessageInitShape } from "@bufbuild/protobuf";
import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { UserRole, type GetMeResponse } from "@/gen/jidoka/v1/identity_pb";
import { JobSort, JobState, type Job, type ListJobsRequestSchema } from "@/gen/jidoka/v1/jobs_pb";
import { timestampMillis } from "@/lib/timestamp";
import { described, jobs } from "./client";

// The inbox is what waits on the person signed in: every job paused at a gate
// they may decide, then every job they started that failed in the last week.
// It is worked out here from one job list, so the nav count, the Inbox page
// and the command palette all say the same thing.

// inboxRequest is the one request behind the inbox: waiting and failed jobs,
// the most recently changed first.
export const inboxRequest: MessageInitShape<typeof ListJobsRequestSchema> = {
  states: [JobState.WAITING, JobState.FAILED],
  sort: JobSort.UPDATED,
  limit: 100,
};

// failedWindowMillis is how long a failed job stays in its starter's inbox. A
// rerun moves it out sooner; after a week it is history, and the Jobs list's
// Failed filter still has it.
export const failedWindowMillis = 7 * 24 * 60 * 60 * 1000;

// canDecideGates reports whether a role may approve or deny a gate. The API
// lets anyone with run access decide; a viewer reads only.
export function canDecideGates(role: UserRole | undefined): boolean {
  return role !== UserRole.VIEWER;
}

// Who is signed in, as IdentityService.GetMe says. Only the identity matters here.
type Me = Pick<GetMeResponse, "identity"> | null | undefined;

// viewerHandle is the name the API records in a job's createdBy for the person
// signed in: the GitHub login, or the token's name.
export function viewerHandle(me: Me): string {
  const identity = me?.identity;
  if (identity?.case === "user") return identity.value.githubLogin;
  if (identity?.case === "tokenName") return identity.value;
  return "";
}

// InboxItem is one thing that waits on the person: a gate to decide, or a job
// of theirs that failed. since is when it began waiting or failing.
export type InboxItem = { kind: "gate" | "failed"; job: Job; since: Timestamp | undefined };

// inboxItems turns the inbox request's jobs into the inbox. Gates come first,
// the longest waiting on top; then failures, the newest on top.
export function inboxItems(list: Job[] = [], { me, role, now = Date.now() }: { me?: Me; role?: UserRole; now?: number } = {}): InboxItem[] {
  const handle = viewerHandle(me);
  const gates: InboxItem[] = canDecideGates(role)
    ? list.filter(job => job.state === JobState.WAITING).map(job => ({ kind: "gate", job, since: job.gate?.waitingSince ?? job.updatedAt }))
    : [];
  const failed: InboxItem[] = handle
    ? list
      .filter(job => job.state === JobState.FAILED && job.createdBy === handle && now - timestampMillis(job.updatedAt) <= failedWindowMillis)
      .map(job => ({ kind: "failed", job, since: job.updatedAt }))
    : [];
  const at = (item: InboxItem) => timestampMillis(item.since) || 0;
  return [...gates.sort((a, b) => at(a) - at(b)), ...failed.sort((a, b) => at(b) - at(a))];
}

// decideGate approves or denies the gate a job waits at, with an optional
// reason. The job page, the Inbox and the command palette all decide through
// it, so they send the same request. A failure carries the server's own words
// as its message, and a sign-out is a SignedOutError.
export async function decideGate(jobID: string, action: "approve" | "deny", reason = "") {
  const request = { jobId: jobID, reason: reason.trim() };
  if (action === "approve") return described(jobs.approveGate(request));
  if (action === "deny") return described(jobs.denyGate(request));
  throw new Error(`unknown gate decision ${action}`);
}
