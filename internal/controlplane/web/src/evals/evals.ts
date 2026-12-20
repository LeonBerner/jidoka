// What the Evals page shows about an eval. Pure, so it can be tested apart from
// the page.
import type { Duration } from "@bufbuild/protobuf/wkt";
import type { AndonState } from "@/components/ui/status";
import type { Eval, EvalComparison, EvalOutcome, EvalTotals } from "@/gen/jidoka/v1/evals_pb";
import { JobState } from "@/gen/jidoka/v1/jobs_pb";
import { durationMillis } from "@/lib/timestamp";
import { formatDuration } from "../jobs";
import { formatUSD } from "../stats";

// A replay is a whole job, so nothing on the page moves faster than this.
export const evalPollMillis = 10_000;

// A replay that did not end is queued, working or waiting.
export const isRunning = (shown: Pick<Eval, "jobs" | "ended">): boolean => shown.ended < shown.jobs;

export const replayedLine = (shown: Pick<Eval, "jobs" | "ended">): string => `${shown.ended} of ${shown.jobs} replayed`;

// Each side's figure counts only the pairs whose replay ended.
export type ComparisonRow = { label: string; live: string; candidate: string; change: string };

const none: Pick<EvalTotals, "jobs" | "succeeded" | "mergeGateAllows"> = { jobs: 0, succeeded: 0, mergeGateAllows: 0 };

function signed(difference: number, format: (size: number) => string): string {
  if (difference === 0) return "Same";
  return `${difference > 0 ? "+" : "−"}${format(Math.abs(difference))}`;
}

// There is nothing to say unless both sides have a figure.
function moved(live: number | undefined, candidate: number | undefined, format: (size: number) => string): string {
  return live === undefined || candidate === undefined ? "" : signed(candidate - live, format);
}

const runTime = (duration: Duration | undefined) => {
  const millis = durationMillis(duration);
  return millis === undefined ? "None yet" : formatDuration(millis);
};

const spend = (dollars: number | undefined) => dollars === undefined ? "None reported" : formatUSD(dollars);

// With trials, the candidate counts each replay, and the live factory counts
// each job once. So the two sides count as many jobs only when the eval
// replayed each job once.
const sameJobs = (shown: Eval) => (shown.live ?? none).jobs === (shown.candidate ?? none).jobs;

// A count moves in jobs when both sides count as many, else in percentage
// points of each side's jobs.
function countChange(shown: Eval, count: (side: Pick<EvalTotals, "jobs" | "succeeded" | "mergeGateAllows">) => number): string {
  const live = shown.live ?? none;
  const candidate = shown.candidate ?? none;
  if (sameJobs(shown)) return signed(count(candidate) - count(live), String);
  if (!live.jobs || !candidate.jobs) return "";
  return signed(Math.round(100 * count(candidate) / candidate.jobs - 100 * count(live) / live.jobs), points => `${points} pts`);
}

export function comparisonRows(shown: Eval): ComparisonRow[] {
  const live = shown.live ?? none;
  const candidate = shown.candidate ?? none;
  const outOf = (count: number, side: Pick<EvalTotals, "jobs">) => `${count} of ${side.jobs}`;
  return [
    { label: "Jobs that succeeded", live: outOf(live.succeeded, live), candidate: outOf(candidate.succeeded, candidate), change: countChange(shown, side => side.succeeded) },
    { label: "Merge gate would allow", live: outOf(live.mergeGateAllows, live), candidate: outOf(candidate.mergeGateAllows, candidate), change: countChange(shown, side => side.mergeGateAllows) },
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

export function succeededLine(shown: Eval): string {
  if (!shown.ended) return "None ended yet";
  const live = shown.live ?? none;
  const candidate = shown.candidate ?? none;
  if (sameJobs(shown)) return `${live.succeeded} → ${candidate.succeeded} of ${candidate.jobs}`;
  return `${live.succeeded} of ${live.jobs} → ${candidate.succeeded} of ${candidate.jobs}`;
}

export function countedLine(shown: Eval): string {
  const live = shown.live ?? none;
  const candidate = shown.candidate ?? none;
  if (sameJobs(shown)) return `Both sides count the ${candidate.jobs === 1 ? "job" : `${candidate.jobs} jobs`} whose replay has ended.`;
  return `The live factory counts each of the ${live.jobs === 1 ? "job" : `${live.jobs} jobs`} with a replay that ended, and the candidate each of those ${candidate.jobs} replays.`;
}

// A pull request ready is a job that ended well: Jidoka never merges an eval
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

// runTime is how long the job's first turn ran.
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

export type Pair = { live: PairSide; candidate: PairSide };

export function pairs(rows: EvalComparison[]): Pair[] {
  return rows.map(row => ({ live: side(row.original), candidate: side(row.eval) }));
}

// shownName is the eval the address names, else the newest that runs, else the
// newest.
export function shownName(evals: Eval[], name?: string): string | undefined {
  return name || (evals.find(isRunning) ?? evals[0])?.name;
}
