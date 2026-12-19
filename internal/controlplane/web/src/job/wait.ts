import type { Timestamp } from "@bufbuild/protobuf/wkt";
import type { QueueWait, WaitReason } from "@/gen/jidoka/v1/jobs_pb";
import { timestampMillis } from "@/lib/timestamp";
import { harnessList, isolationNeed, labelList, runnerNeeds } from "../agents";
import { jobsAtOnce } from "../jobs";

type Reason = NonNullable<WaitReason["reason"]["case"]>;

// act says a person has to fix it, rather than it clearing by itself.
export type WaitRow = { kind: Reason; says: string; fix: string; act: boolean };

// "a", "a and b", "a, b and c".
function listed(names: readonly string[]): string {
  return names.length < 2 ? names.join("") : `${names.slice(0, -1).join(", ")} and ${names.at(-1)}`;
}

// "14:05", with the day in front when it is not today.
export function clockTime(at: Timestamp | undefined, now = Date.now()): string {
  const time = timestampMillis(at);
  if (!Number.isFinite(time)) return "";
  const date = new Date(time);
  const hour = date.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit", hourCycle: "h23" });
  if (date.toDateString() === new Date(now).toDateString()) return hour;
  return `${date.toLocaleDateString(undefined, { month: "short", day: "numeric" })}, ${hour}`;
}

// "Claude Code’s usage limit", or "a usage limit" when a step named no harness.
function usageLimitOf(harness: string): string {
  return harness ? `${harness}’s usage limit` : "a usage limit";
}

// The words are the glossary's: label, isolation, project cap, place.
function rowOf({ reason }: WaitReason, now: number): WaitRow | undefined {
  switch (reason.case) {
    case "noRunnerOnline":
      return { kind: reason.case, says: "No runner is online", fix: "Start a runner, or check that yours can reach the control plane", act: true };
    case "runnerLacks": {
      const { harnesses, labels, isolation } = reason.value;
      const kinds = [harnesses.length, labels.length, isolationNeed(isolation)].filter(Boolean).length;
      if (kinds > 1) return { kind: reason.case, says: `No online runner has ${runnerNeeds(harnesses, labels, isolation)}`, fix: "Configure a runner with them and restart the runner", act: true };
      if (harnesses.length) return { kind: reason.case, says: `No online runner has ${harnessList(harnesses)}`, fix: `Install ${harnesses.length === 1 ? "it" : "them"} on a runner and restart the runner`, act: true };
      if (labels.length) return { kind: reason.case, says: `No online runner has ${labelList(labels)}`, fix: `Add ${labels.length === 1 ? "it" : "them"} to a runner in runner.yaml and restart the runner`, act: true };
      return { kind: reason.case, says: `No online runner gives ${isolationNeed(isolation)}`, fix: "Connect a runner that gives it, or lower the pipeline’s isolation", act: true };
    }
    case "projectCap": {
      const { repository, cap, held } = reason.value;
      return { kind: reason.case, says: `${repository} is at its project cap: its jobs hold ${held} of ${cap} ${cap === 1 ? "place" : "places"}`, fix: "It starts when one of the project’s jobs stops", act: false };
    }
    case "runnersBusy": {
      const { runners } = reason.value;
      return { kind: reason.case, says: `Every runner that could take it is busy: ${listed(runners)}`, fix: `It starts when ${runners.length === 1 ? "it" : "one of them"} finishes a run`, act: false };
    }
    case "retryBackoff":
      return { kind: reason.case, says: `It retries at ${clockTime(reason.value.retryAt, now)}, once its backoff has passed`, fix: "", act: false };
    case "candidateUnread":
      return { kind: reason.case, says: "Jidoka could not read this eval’s candidate factory yet", fix: "It reads it again when a runner asks for work", act: false };
    case "usageLimit":
      return { kind: reason.case, says: `Waits for ${usageLimitOf(reason.value.harness)} to reset at ${clockTime(reason.value.retryAt, now)}`, fix: "It resumes at the step that hit it, holding no runner meanwhile", act: false };
    default:
      return undefined;
  }
}

// waitRows are most lasting first, as the control plane ordered them. A reason
// this app does not know is left out.
export function waitRows(wait: QueueWait | undefined, now = Date.now()): WaitRow[] {
  return (wait?.reasons ?? []).flatMap(reason => rowOf(reason, now) ?? []);
}

export function waitLine(wait: QueueWait | undefined, now = Date.now()): string {
  const { reason } = wait?.reasons[0] ?? {};
  switch (reason?.case) {
    case "noRunnerOnline": return "Waiting for a runner to come online";
    case "runnerLacks": return `Waiting for a runner with ${runnerNeeds(reason.value.harnesses, reason.value.labels, reason.value.isolation)}`;
    case "projectCap": return `Waiting for a place: ${reason.value.repository} runs at most ${jobsAtOnce(reason.value.cap)}`;
    case "runnersBusy": return "Waiting for a free runner";
    case "retryBackoff": return `Waiting to retry at ${clockTime(reason.value.retryAt, now)}`;
    case "candidateUnread": return "Waiting for its candidate factory";
    case "usageLimit": return `Waiting for ${usageLimitOf(reason.value.harness)} to reset at ${clockTime(reason.value.retryAt, now)}`;
    default: return "Waiting for a runner";
  }
}
