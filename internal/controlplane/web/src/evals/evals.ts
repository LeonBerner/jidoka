// What the Evals page knows about an eval: how far it got, how each side did
// as the rows of its table, and each job beside its replay, as the words the
// page shows. Pure, so it can be tested apart from the page.
import type { Duration } from "@bufbuild/protobuf/wkt";
import type { AndonState } from "@/components/ui/status";
import type { Eval, EvalComparison, EvalOutcome, EvalTotals } from "@/gen/jidoka/v1/evals_pb";
import { JobState } from "@/gen/jidoka/v1/jobs_pb";
import { durationMillis } from "@/lib/timestamp";
import { formatDuration } from "../jobs";
import { formatUSD } from "../stats";

// evalPollMillis is how often the page asks again while an eval runs. A
// replay is a whole job, so nothing on it moves faster than that.
export const evalPollMillis = 10_000;

// isRunning says an eval still has a replay that is queued, working or
// waiting.
export const isRunning = (shown: Pick<Eval, "jobs" | "ended">): boolean => shown.ended < shown.jobs;

// replayedLine says how far an eval got.
export const replayedLine = (shown: Pick<Eval, "jobs" | "ended">): string => `${shown.ended} of ${shown.jobs} replayed`;

// ComparisonRow is one row of an eval's table: what it measures, each side's
// figure over the pairs whose replay ended, and how the candidate moved it.
export type ComparisonRow = { label: string; live: string; candidate: string; change: string };

const none: Pick<EvalTotals, "succeeded" | "mergeGateAllows"> = { succeeded: 0, mergeGateAllows: 0 };

// signed is a difference with its sign, a minus sign for a fall, or Same.
function signed(difference: number, format: (size: number) => string): string {
  if (difference === 0) return "Same";
  return `${difference > 0 ? "+" : "−"}${format(Math.abs(difference))}`;
}

// moved is how the candidate moved a figure each side may lack: nothing to
// say unless both have one.
function moved(live: number | undefined, candidate: number | undefined, format: (size: number) => string): string {
  return live === undefined || candidate === undefined ? "" : signed(candidate - live, format);
}

const runTime = (duration: Duration | undefined) => {
  const millis = durationMillis(duration);
  return millis === undefined ? "None yet" : formatDuration(millis);
};

const spend = (dollars: number | undefined) => dollars === undefined ? "None reported" : formatUSD(dollars);

// comparisonRows are an eval's four rows: jobs that succeeded and that the
// merge gate would allow, each out of the pairs that ended, then the median
// run time and the spend per job.
export function comparisonRows(shown: Eval): ComparisonRow[] {
  const live = shown.live ?? none;
  const candidate = shown.candidate ?? none;
  const outOf = (count: number) => `${count} of ${shown.ended}`;
  const count = (size: number) => String(size);
  return [
    { label: "Jobs that succeeded", live: outOf(live.succeeded), candidate: outOf(candidate.succeeded), change: signed(candidate.succeeded - live.succeeded, count) },
    { label: "Merge gate would allow", live: outOf(live.mergeGateAllows), candidate: outOf(candidate.mergeGateAllows), change: signed(candidate.mergeGateAllows - live.mergeGateAllows, count) },
    {
      label: "Median run time",
      live: runTime(shown.live?.medianRunTime),
      candidate: runTime(shown.candidate?.medianRunTime),
      change: moved(durationMillis(shown.live?.medianRunTime), durationMillis(shown.candidate?.medianRunTime), formatDuration),
    },
    {
      label: "Spend per job",
      live: spend(shown.live?.spendPerJob),
      candidate: spend(shown.candidate?.spendPerJob),
      change: moved(shown.live?.spendPerJob, shown.candidate?.spendPerJob, formatUSD),
    },
  ];
}

// succeededLine is an eval in a line: how many jobs succeeded on each side,
// out of the pairs that ended.
export function succeededLine(shown: Eval): string {
  if (!shown.ended) return "None ended yet";
  return `${(shown.live ?? none).succeeded} → ${(shown.candidate ?? none).succeeded} of ${shown.ended}`;
}

// OutcomeState is where one job of an eval is, as a state badge says it. A
// pull request ready is a job that ended well: Jidoka never merges an eval
// job's, and a person merges the live one's.
export type OutcomeState = { state: AndonState; label: string };

const outcomeStates: Record<JobState, OutcomeState> = {
  [JobState.UNSPECIFIED]: { state: "cancelled", label: "Deleted" },
  [JobState.QUEUED]: { state: "queued", label: "Queued" },
  [JobState.RUNNING]: { state: "running", label: "Running" },
  [JobState.WAITING]: { state: "attention", label: "Needs approval" },
  [JobState.PR_READY]: { state: "done", label: "Pull request open" },
  [JobState.DONE]: { state: "done", label: "Done" },
  [JobState.FAILED]: { state: "stopped", label: "Failed" },
  [JobState.CANCELLED]: { state: "cancelled", label: "Cancelled" },
};

// PairSide is one job of a pair: where it is, how long its first turn ran
// and what it cost.
export type PairSide = { jobId: string; outcome: OutcomeState; runTime: string; cost: string };

function side(outcome: EvalOutcome | undefined): PairSide {
  const millis = durationMillis(outcome?.runTime);
  return {
    jobId: outcome?.jobId ?? "",
    outcome: outcomeStates[outcome?.state ?? JobState.UNSPECIFIED],
    runTime: millis === undefined ? "" : formatDuration(millis),
    cost: outcome?.cost === undefined ? "" : formatUSD(outcome.cost),
  };
}

// Pair is a past job beside the eval job that replayed it.
export type Pair = { live: PairSide; candidate: PairSide };

export function pairs(rows: EvalComparison[]): Pair[] {
  return rows.map(row => ({ live: side(row.original), candidate: side(row.eval) }));
}

// shownName names the eval the page opens on: the one the address names, else
// the newest that runs, else the newest.
export function shownName(evals: Eval[], name?: string): string | undefined {
  return name || (evals.find(isRunning) ?? evals[0])?.name;
}
