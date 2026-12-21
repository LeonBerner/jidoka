import type { MessageInitShape } from "@bufbuild/protobuf";
import {
  HistoryKind,
  JobSort,
  JobState,
  type ChildJob,
  type HistoryEntry,
  type Job,
  type ListJobsRequestSchema,
  MergeDecision,
  MergeRisk,
  PullRequestState,
} from "@/gen/jidoka/v1/jobs_pb";
import type { Runner, RunnerJob } from "@/gen/jidoka/v1/runners_pb";

export type JobStateName = "queued" | "running" | "waiting" | "waiting_for_ci" | "needs_you" | "done" | "failed" | "cancelled";

export const stateLabels: Record<JobStateName, string> = {
  queued: "Queued",
  running: "Running",
  waiting: "Needs approval",
  waiting_for_ci: "Waiting for CI",
  needs_you: "Needs you",
  done: "Done",
  failed: "Failed",
  cancelled: "Cancelled",
};

export function stateName(state: JobState, waitsForChecks = false): JobStateName {
  switch (state) {
    case JobState.QUEUED: return "queued";
    case JobState.RUNNING: return "running";
    case JobState.WAITING: return "waiting";
    case JobState.PR_READY: return waitsForChecks ? "waiting_for_ci" : "needs_you";
    case JobState.DONE: return "done";
    case JobState.CANCELLED: return "cancelled";
    default: return "failed";
  }
}

export function jobState(job: Pick<Job, "state" | "pullRequest"> | undefined): JobStateName {
  return stateName(job?.state ?? JobState.UNSPECIFIED, job?.pullRequest?.waitsForChecks);
}

export function childState(child: Pick<ChildJob, "state" | "waitsForChecks">): JobStateName {
  return stateName(child.state, child.waitsForChecks);
}

export function mergesFromJidoka(job: Pick<Job, "state" | "pullRequest" | "mergeGate" | "source"> | undefined): boolean {
  return jobState(job) === "needs_you" && Boolean(job?.pullRequest?.number) && Boolean(job?.mergeGate?.decision) && job?.source !== "eval";
}

export function isFinished(state: JobStateName): boolean {
  return state === "needs_you" || state === "done" || state === "failed" || state === "cancelled";
}

const prStateLabels: Partial<Record<PullRequestState, string>> = {
  [PullRequestState.OPEN]: "Open",
  [PullRequestState.MERGED]: "Merged",
  [PullRequestState.CLOSED]: "Closed",
};

type WithPullRequest = Pick<Job, "pullRequest">;

export function prState(job: WithPullRequest | undefined): string {
  return job?.pullRequest ? prStateLabels[job.pullRequest.state] ?? "" : "";
}

export function prSummary(job: WithPullRequest | undefined): string {
  const pullRequest = job?.pullRequest;
  if (!pullRequest) return "";
  const state = prState(job);
  return state ? `#${pullRequest.number} · ${state}` : `#${pullRequest.number}`;
}

export function mergedBy(job: WithPullRequest | undefined): string {
  const by = job?.pullRequest?.mergedBy ?? "";
  return by === "jidoka" ? "Jidoka" : by;
}

export function noPullRequest(state: JobStateName): string {
  return isFinished(state) ? "None" : "None yet";
}

export function prLink(job: WithPullRequest | undefined): string {
  return job?.pullRequest?.url ?? "";
}

export function runningJobs(runners: Pick<Runner, "jobs">[] = []): Map<string, RunnerJob> {
  return new Map(runners.flatMap(runner => runner.jobs.map(job => [job.jobId, job] as const)));
}

export function formatDuration(milliseconds: number | undefined): string {
  if (milliseconds === undefined || !Number.isFinite(milliseconds) || milliseconds < 0) return "";
  const seconds = Math.floor(milliseconds / 1000);
  if (seconds < 60) return `${seconds}s`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes}m ${seconds % 60}s`;
  return `${Math.floor(minutes / 60)}h ${minutes % 60}m`;
}

export function failureReason(history: Pick<HistoryEntry, "kind" | "body">[] = []): string {
  return history.findLast(entry => entry.kind === HistoryKind.MESSAGE)?.body || "";
}

export function jobsAtOnce(cap: number): string {
  return `${cap} ${cap === 1 ? "job" : "jobs"} at once`;
}

const linkPattern = /https?:\/\/[^\s<>"]+/g;
export type LinkPart = { text: string; href?: undefined } | { href: string; text?: undefined };
export function linkParts(text = ""): LinkPart[] {
  const parts: LinkPart[] = [];
  let at = 0;
  for (const match of text.matchAll(linkPattern)) {
    const href = match[0].replace(/[.,;:!?)\]}'"]+$/, "");
    if (match.index > at) parts.push({ text: text.slice(at, match.index) });
    parts.push({ href });
    at = match.index + href.length;
  }
  if (at < text.length) parts.push({ text: text.slice(at) });
  return parts;
}

export const sourceLabels: Record<string, string> = {
  web: "Web",
  api: "API",
  schedule: "Schedule",
  trigger: "Trigger",
  eval: "Eval",
  linear: "Linear",
  jira: "Jira",
  github: "GitHub",
  forgejo: "Forgejo",
  slack: "Slack",
};

const sourceOrder = Object.keys(sourceLabels);

export function sourceLabel(source: string | undefined): string {
  if (!source) return "Unknown";
  return sourceLabels[source] || source.charAt(0).toUpperCase() + source.slice(1);
}

// Only a web link is followed, so stored text can never become script.
export function sourceLink(job: Pick<Job, "sourceUrl"> | undefined): string {
  const link = job?.sourceUrl || "";
  return /^https?:\/\//i.test(link) ? link : "";
}

const siteNames: Record<string, string> = { "linear.app": "Linear", "github.com": "GitHub", "atlassian.net": "Jira", "slack.com": "Slack" };
export function sourceLinkText(link: string): string {
  let host;
  try { host = new URL(link).hostname.replace(/^www\./, ""); } catch { return "Open the original"; }
  const site = Object.keys(siteNames).find(name => host === name || host.endsWith(`.${name}`));
  return `Open in ${site ? siteNames[site] : host}`;
}

export function orderSources(sources: string[] = []): string[] {
  const found = new Set(sources.filter(Boolean));
  const rank = (source: string) => sourceOrder.includes(source) ? sourceOrder.indexOf(source) : sourceOrder.length;
  return [...found].sort((a, b) => rank(a) - rank(b) || a.localeCompare(b));
}

export function recentJobsRequest(limit: number): MessageInitShape<typeof ListJobsRequestSchema> {
  return { sort: JobSort.UPDATED, limit };
}

export function prChip(job: WithPullRequest | undefined): { number: number; state: "open" | "merged" | "closed" | ""; label: string; href: string } | null {
  const pullRequest = job?.pullRequest;
  if (!pullRequest) return null;
  const state = ({ [PullRequestState.OPEN]: "open", [PullRequestState.MERGED]: "merged", [PullRequestState.CLOSED]: "closed" } as Record<number, "open" | "merged" | "closed">)[pullRequest.state] ?? "";
  return { number: pullRequest.number, state, label: prState(job), href: prLink(job) };
}

const mergeRiskLabels: Partial<Record<MergeRisk, { level: "low" | "medium" | "high"; label: string }>> = {
  [MergeRisk.LOW]: { level: "low", label: "Low" },
  [MergeRisk.MEDIUM]: { level: "medium", label: "Medium" },
  [MergeRisk.HIGH]: { level: "high", label: "High" },
};

const mergeDecisionLabels: Partial<Record<MergeDecision, { value: "approve" | "human_review"; label: string }>> = {
  [MergeDecision.APPROVE]: { value: "approve", label: "Approved" },
  [MergeDecision.HUMAN_REVIEW]: { value: "human_review", label: "Human review" },
};

type WithMergeGate = Pick<Job, "mergeGate">;

export function mergeGateRisk(job: WithMergeGate | undefined) {
  return mergeRiskLabels[job?.mergeGate?.risk ?? MergeRisk.UNSPECIFIED] ?? null;
}

export function mergeGateDecision(job: WithMergeGate | undefined) {
  return mergeDecisionLabels[job?.mergeGate?.decision ?? MergeDecision.UNSPECIFIED] ?? null;
}

export function mergeGate(job: WithMergeGate | undefined) {
  const decision = mergeGateDecision(job);
  const risk = mergeGateRisk(job);
  const reason = job?.mergeGate?.reason.trim() ?? "";
  if (!decision && !risk && !reason) return null;
  return { decision, risk, reason };
}
