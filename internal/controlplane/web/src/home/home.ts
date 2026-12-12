// What Home shows: what waits on the person, what is on the line, what
// shipped today, and the fleet, the week and the next automations beside
// them. It is worked out here from the jobs Home reads, the setup's problems
// and what GetJob says about the jobs it shows, so the components only render
// it.
import type { MessageInitShape } from "@bufbuild/protobuf";
import type { Timestamp } from "@bufbuild/protobuf/wkt";
import type { Automation } from "@/gen/jidoka/v1/automations_pb";
import type { GetStatsRequestSchema, GetStatsResponse } from "@/gen/jidoka/v1/insights_pb";
import { JobListView, JobState, PullRequestState, type GetJobResponse, type Job, type ListJobsRequestSchema } from "@/gen/jidoka/v1/jobs_pb";
import type { AgentRef, Runner, RunnerJob } from "@/gen/jidoka/v1/runners_pb";
import type { SetupCheck } from "@/gen/jidoka/v1/setup_pb";
import type { AndonState } from "@/components/ui/status";
import { durationMillis, timestampMillis } from "@/lib/timestamp";
import { waitingForRunner } from "../agents";
import { formatMillis, formatPercent, formatSpend, formatTokens, formatUSD, handsFreeMerges } from "../stats";
import type { InboxItem } from "../inbox";
import { failureReason, formatDuration, jobState, waitingForPlace } from "../jobs";
import { stepAndon } from "../job/states";
import { titleOf } from "../new-job";
import { runnerState } from "../runners/fleet";
import { jobSteps } from "../step-log";

// lineRequest is what Home reads beside the inbox: every job on the line,
// which the board view never caps, and the jobs that ended well last, enough
// to hold a day's.
export const lineRequest: MessageInitShape<typeof ListJobsRequestSchema> = {
  view: JobListView.BOARD,
  states: [JobState.QUEUED, JobState.RUNNING, JobState.PR_READY, JobState.DONE],
  doneLimit: 50,
};

// statsRequest is the week the side column sums up.
export const statsRequest: MessageInitShape<typeof GetStatsRequestSchema> = { days: 7 };

// shownRows is how many jobs On the line and Shipped today list. Jobs has the rest.
export const shownRows = 10;

// Section is the rows a section lists and how many jobs belong in it.
export type Section<Row> = { rows: Row[]; total: number };

// LineState is how a job on the line is going: a runner holds it, it waits
// for CI, or it waits for a runner. The line reads in that order.
export type LineState = "running" | "waiting_for_ci" | "queued";
const lineOrder: LineState[] = ["running", "waiting_for_ci", "queued"];

// HomeJobs is what goes in which section, in order, before anything is known
// about the jobs' runs: the setup's problems and the inbox wait on the person.
export type HomeJobs = { setup: SetupCheck[]; needsYou: InboxItem[]; onTheLine: Section<{ job: Job; state: LineState }>; shippedToday: Section<Job> };

function lineState(job: Job): LineState | undefined {
  const state = jobState(job);
  return lineOrder.find(name => name === state);
}

// shippedAt is when a job that ended well shipped: when its pull request
// merged, or when it ended.
function shippedAt(job: Job): Timestamp | undefined {
  const pullRequest = job.pullRequest;
  if (pullRequest?.state === PullRequestState.MERGED && pullRequest.stateChangedAt) return pullRequest.stateChangedAt;
  return job.updatedAt;
}

function sameDay(a: number, b: number): boolean {
  return Number.isFinite(a) && new Date(a).toDateString() === new Date(b).toDateString();
}

function section<T>(all: T[]): Section<T> {
  return { rows: all.slice(0, shownRows), total: all.length };
}

// homeJobs sorts what Home reads into its sections. Needs you is the setup's
// problems, then the inbox as the shell has it. On the line runs from the jobs
// a runner holds to the ones that wait for one, the oldest first in each.
// Shipped today is the jobs that ended well on the person's calendar day, the
// newest first.
export function homeJobs({ setup = [], inbox = [], line = [], now = Date.now() }: { setup?: SetupCheck[]; inbox?: InboxItem[]; line?: Job[]; now?: number }): HomeJobs {
  const created = (job: Job) => timestampMillis(job.createdAt) || 0;
  const onTheLine = line
    .flatMap(job => {
      const state = lineState(job);
      return state ? [{ job, state }] : [];
    })
    .sort((a, b) => lineOrder.indexOf(a.state) - lineOrder.indexOf(b.state) || created(a.job) - created(b.job));
  const shipped = (job: Job) => timestampMillis(shippedAt(job));
  const shippedToday = line
    .filter(job => job.state === JobState.DONE && sameDay(shipped(job), now))
    .sort((a, b) => shipped(b) - shipped(a));
  return { setup, needsYou: inbox, onTheLine: section(onTheLine), shippedToday: section(shippedToday) };
}

// detailIds are the jobs whose GetJob Home reads: a failure says which step
// failed, a job on the line which steps it has passed, and a shipped job what
// it cost.
export function detailIds({ needsYou, onTheLine, shippedToday }: HomeJobs): string[] {
  return [...needsYou.filter(item => item.kind === "failed").map(item => item.job.id), ...onTheLine.rows.map(({ job }) => job.id), ...shippedToday.rows.map(job => job.id)];
}

// Failure is the step a failed job stopped at, and why.
export type Failure = { step: string; reason: string };

// NeedsYouRow is one thing that waits on the person: a setup check that found
// a problem, or a job. A failure also says where it stopped once its GetJob
// has answered; loading says it has not yet.
export type NeedsYouRow =
  | { kind: "setup"; check: SetupCheck }
  | { kind: "gate" | "hold"; job: Job; since?: Timestamp }
  | { kind: "failed"; job: Job; since?: Timestamp; failure?: Failure; loading: boolean };

// Lamp is one step of a job's pipeline, lit in the state of its latest run.
export type Lamp = { name: string; state: AndonState };

// Doing is what a job on the line is doing now: a step and the agents it
// runs, waiting for its pull request's checks, or waiting for a runner and why.
export type Doing =
  | { kind: "step"; step: string; agents: AgentRef[]; startedAt?: Timestamp }
  | { kind: "checks"; pullRequest: number }
  | { kind: "waiting"; reason: string };

export type LineRow = { job: Job; state: LineState; doing?: Doing; lamps?: Lamp[]; loading: boolean };

export type ShippedRow = { job: Job; at?: Timestamp; elapsed: string; spend: string; loading: boolean };

export type HomeSections = { needsYou: NeedsYouRow[]; onTheLine: Section<LineRow>; shippedToday: Section<ShippedRow> };

// What Home knows about each job it shows beyond the list: its GetJob, the
// jobs whose GetJob has not answered, and the run each runner holds now.
export type Details = { details?: ReadonlyMap<string, GetJobResponse>; loading?: ReadonlySet<string>; running?: ReadonlyMap<string, RunnerJob> };

const firstLine = (text = "") => text.trim().split("\n")[0].trim();

// failureOf is where a failed job's latest run stopped: the step that failed
// and its error, or what the run or Jidoka said when the step said nothing.
export function failureOf(detail: GetJobResponse): Failure {
  const run = detail.runs.at(-1);
  const step = run?.failedStep || run?.report?.failedStep || "";
  const error = run?.steps.find(result => result.name === step)?.error;
  return { step, reason: firstLine(error || run?.report?.summary || failureReason(detail.history)) };
}

// lampsOf is a job's pipeline as its latest runs left it, with the step its
// runner is on running, as the Jobs list reads it.
export function lampsOf(detail: GetJobResponse, holding?: RunnerJob): Lamp[] {
  return jobSteps(detail, holding).map(step => ({ name: step.name, state: stepAndon(step.state).state }));
}

function doingOf(job: Job, state: LineState, detail?: GetJobResponse, holding?: RunnerJob): Doing | undefined {
  if (state === "waiting_for_ci") return { kind: "checks", pullRequest: job.pullRequest?.number ?? 0 };
  if (state === "queued") {
    if (job.waitingForProjectCap) return { kind: "waiting", reason: waitingForPlace(job) };
    return { kind: "waiting", reason: waitingForRunner(detail?.waitingForHarnesses, detail?.waitingForLabels, detail?.waitingForIsolation) };
  }
  if (!holding?.step) return undefined;
  return { kind: "step", step: holding.step, agents: holding.agents, startedAt: holding.stepStartedAt };
}

// spendOf is what a job's runs cost, or the tokens they used when no harness
// reported a cost.
function spendOf(detail: GetJobResponse | undefined): string {
  const figures = detail?.figures;
  if (figures?.costUsd !== undefined) return formatUSD(figures.costUsd);
  return figures?.tokens ? `${formatTokens(Number(figures.tokens))} tokens` : "";
}

// homeSections is what each row of Home says, from the jobs homeJobs sorted
// and what Home knows about them.
export function homeSections(jobs: HomeJobs, { details = new Map(), loading = new Set(), running = new Map() }: Details = {}): HomeSections {
  const needsYou = [...jobs.setup.map((check): NeedsYouRow => ({ kind: "setup", check })), ...jobs.needsYou.map((item): NeedsYouRow => {
    if (item.kind !== "failed") return { kind: item.kind, job: item.job, since: item.since };
    const detail = details.get(item.job.id);
    return { kind: "failed", job: item.job, since: item.since, failure: detail && failureOf(detail), loading: loading.has(item.job.id) };
  })];
  const onTheLine = jobs.onTheLine.rows.map(({ job, state }): LineRow => {
    const detail = details.get(job.id);
    const holding = running.get(job.id);
    return { job, state, doing: doingOf(job, state, detail, holding), lamps: detail && lampsOf(detail, holding), loading: loading.has(job.id) };
  });
  const shippedToday = jobs.shippedToday.rows.map((job): ShippedRow => {
    const detail = details.get(job.id);
    return { job, at: shippedAt(job), elapsed: formatDuration(durationMillis(detail?.figures?.elapsed)), spend: spendOf(detail), loading: loading.has(job.id) };
  });
  return {
    needsYou,
    onTheLine: { rows: onTheLine, total: jobs.onTheLine.total },
    shippedToday: { rows: shippedToday, total: jobs.shippedToday.total },
  };
}

// automationName suggests a name for an automation saved from a prompt: the
// first words of its title in lower case, joined by hyphens, since a name
// holds only letters, digits, hyphens and underscores.
export function automationName(prompt: string, limit = 40): string {
  const words = titleOf(prompt).toLowerCase().split(/[^a-z0-9_]+/).filter(Boolean);
  let name = "";
  for (const word of words) {
    const longer = name ? `${name}-${word}` : word;
    if (longer.length > limit) break;
    name = longer;
  }
  return name || (words[0] ?? "").slice(0, limit);
}

// headline is the title of Home: how many jobs and setup problems need the
// person, and how many jobs are on the line.
export function headline(needsYou: number, onTheLine: number, setup = 0): string {
  const jobs = (count: number) => `${count} ${count === 1 ? "job" : "jobs"}`;
  const problems = (count: number) => `${count} setup ${count === 1 ? "problem" : "problems"}`;
  if (!needsYou && !setup) return `${onTheLine ? jobs(onTheLine) : "No jobs"} on the line, none need you`;
  const waiting = [needsYou && jobs(needsYou), setup && problems(setup)].filter(Boolean).join(" and ");
  const are = onTheLine === 1 ? "is" : "are";
  const line = needsYou
    ? (onTheLine ? `${onTheLine} ${are} on the line` : "none are on the line")
    : `${onTheLine ? jobs(onTheLine) : "no jobs"} ${are} on the line`;
  return `${waiting} ${needsYou + setup === 1 ? "needs" : "need"} you, ${line}`;
}

// FleetFigures is how many runners hold a job, of how many, and the names of
// those that stopped answering.
export type FleetFigures = { busy: number; total: number; notResponding: string[] };

export function fleetFigures(runners: Runner[] = [], now = Date.now()): FleetFigures {
  const states = runners.map(runner => ({ name: runner.name, state: runnerState(runner, now) }));
  return {
    busy: states.filter(runner => runner.state === "busy").length,
    total: runners.length,
    notResponding: states.filter(runner => runner.state === "offline").map(runner => runner.name),
  };
}

// WeekFigures is the week in four numbers.
export type WeekFigures = { handsFree: string; successRate: string; timeToMerge: string; spend: string };

export function weekFigures(stats: GetStatsResponse): WeekFigures {
  return {
    handsFree: formatPercent(handsFreeMerges(stats.cycle).rate),
    successRate: formatPercent(stats.successRate),
    timeToMerge: formatMillis(durationMillis(stats.cycle?.toMerge?.median)),
    spend: formatSpend({ costUsd: stats.costUsd, hasCost: stats.hasCost, costUnknown: stats.costUnknown, tokens: Number(stats.tokens) }),
  };
}

// upNext is the automations a schedule starts next, the soonest first.
export function upNext(automations: Automation[] = [], count = 3): Automation[] {
  return automations
    .filter(automation => automation.nextDue)
    .sort((a, b) => timestampMillis(a.nextDue) - timestampMillis(b.nextDue))
    .slice(0, count);
}
