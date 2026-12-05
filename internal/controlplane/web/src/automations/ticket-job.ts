// The automation endpoints still answer with raw ticket JSON: an automation's
// last_ticket and the ticket "Run now" starts. This turns one into the Job the
// job components take, so the old ticket shape stays in this file.
//
// PR 3 of the API contract stack moves automations onto the generated client,
// where last_ticket is a Job, and deletes this file.
import { create } from "@bufbuild/protobuf";
import { timestampFromDate, type Timestamp } from "@bufbuild/protobuf/wkt";
import { JobSchema, JobState, PullRequestState, type Job } from "@/gen/jidoka/v1/jobs_pb";

export type LegacyTicket = {
  id: string;
  state: string;
  title?: string;
  repo?: string;
  outcome?: string;
  created_at?: string;
  updated_at?: string;
  gate?: { step?: string; message?: string };
  // shipping is a JSON-encoded ship.Watch. Without a hold, Jidoka merges the
  // pull request once its checks pass.
  shipping?: string;
  pr_number?: number;
  pr_state?: string;
  pr_url?: string;
};

function timestampOf(value: string | undefined): Timestamp | undefined {
  const time = value ? new Date(value) : undefined;
  return time && Number.isFinite(time.getTime()) ? timestampFromDate(time) : undefined;
}

function waitsForChecks(ticket: LegacyTicket): boolean {
  if (ticket.state !== "pr_ready" || !ticket.shipping) return false;
  try {
    const watch: unknown = JSON.parse(ticket.shipping);
    return typeof watch === "object" && watch !== null && !Array.isArray(watch) && !(watch as { hold?: unknown }).hold;
  } catch {
    return false;
  }
}

// A working ticket is running once a runner holds it, and queued until then.
function stateOf(ticket: LegacyTicket, running: boolean): JobState {
  switch (ticket.state) {
    case "working": return running ? JobState.RUNNING : JobState.QUEUED;
    case "waiting": return JobState.WAITING;
    case "pr_ready": return JobState.PR_READY;
    case "done": return JobState.DONE;
    case "cancelled": return JobState.CANCELLED;
    default: return JobState.FAILED;
  }
}

const pullRequestStates: Record<string, PullRequestState> = {
  open: PullRequestState.OPEN,
  merged: PullRequestState.MERGED,
  closed: PullRequestState.CLOSED,
};

// ticketAsJob is the Job for a ticket. running says whether a runner holds it
// now, which is what tells a running job from a queued one.
export function ticketAsJob(ticket: LegacyTicket, running: boolean): Job {
  return create(JobSchema, {
    id: ticket.id,
    title: ticket.title ?? "",
    repository: ticket.repo ?? "",
    state: stateOf(ticket, running),
    createdAt: timestampOf(ticket.created_at),
    updatedAt: timestampOf(ticket.updated_at),
    gate: ticket.gate ? { step: ticket.gate.step ?? "", message: ticket.gate.message ?? "" } : undefined,
    pullRequest: ticket.pr_number
      ? { number: ticket.pr_number, state: pullRequestStates[ticket.pr_state ?? ""] ?? PullRequestState.UNSPECIFIED, url: ticket.pr_url ?? "", waitsForChecks: waitsForChecks(ticket) }
      : undefined,
  });
}
