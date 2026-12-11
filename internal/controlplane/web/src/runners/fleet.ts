// What the Runners screen knows about the fleet, without drawing any of it.
import type { Timestamp } from "@bufbuild/protobuf/wkt";
import type { Job } from "@/gen/jidoka/v1/jobs_pb";
import { Isolation, type RunQueue, type Runner, type RunnerJob } from "@/gen/jidoka/v1/runners_pb";
import { timestampMillis } from "@/lib/timestamp";
import { isolationName, runnerNeeds } from "../agents";
import { formatDuration } from "../jobs";

// A runner sends a heartbeat every 30 seconds while it is running work.
const onlineWindowMillis = 90_000;

// A runner with more slots than this shows its idle ones as one box that
// counts them, so a cluster of 32 slots stays a card and not a column.
const slotsShownOneByOne = 4;

export type RunnerState = "busy" | "online" | "offline";

// Slot is one box on a runner's card: a job it holds, or slots with nothing in
// them.
export type Slot = { job: RunnerJob } | { idle: number };

// Fact is one part of a runner's line, named for a screen reader: its kind,
// isolation or labels, as runner.yaml spells them.
export type Fact = [name: "kind" | "isolation" | "labels", value: string];

// RunnerCard is everything a runner's card says, worked out once: what it is
// doing, what each slot holds, the facts it reported, and its agent harnesses.
export type RunnerCard = {
  name: string;
  state: RunnerState;
  slots: Slot[];
  facts: Fact[];
  harnesses: string[];
  lastContact?: Timestamp;
  removable: boolean;
};

export function runnerConfigSnippet(origin?: string) {
  const controlPlane = origin && origin !== "null" ? origin : "http://localhost:7331";
  return [
    `control_plane: ${controlPlane}`,
    "token_file: .jidoka/runner.token",
    "slots: 2",
    "env: [ANTHROPIC_API_KEY]",
  ].join("\n");
}

export const runnerStartCommand = "jidoka runner start";

// runnerHarnesses is the agent harnesses a runner reported, without the steps
// every runner runs.
export function runnerHarnesses(runner: Runner) {
  return runner.harnesses.filter(name => name !== "steps");
}

export function runnerOnline(runner: Runner, now = Date.now()) {
  return now - timestampMillis(runner.lastContact) < onlineWindowMillis;
}

// runnerState is what a runner is doing: busy while it holds a job, online
// while it asks for work with nothing to do, offline once it stops answering.
export function runnerState(runner: Runner, now = Date.now()): RunnerState {
  if (!runnerOnline(runner, now)) return "offline";
  return runner.jobs.length ? "busy" : "online";
}

// slotsOf is a box for each job a runner holds, then its idle slots.
function slotsOf(runner: Runner): Slot[] {
  const slots = Math.max(runner.slots || 1, runner.jobs.length);
  const idle = slots - runner.jobs.length;
  const held = runner.jobs.map(job => ({ job }));
  if (!idle) return held;
  if (slots > slotsShownOneByOne) return [...held, { idle }];
  return [...held, ...Array.from({ length: idle }, () => ({ idle: 1 }))];
}

export function runnerCard(runner: Runner, now = Date.now()): RunnerCard {
  return {
    name: runner.name,
    state: runnerState(runner, now),
    slots: slotsOf(runner),
    facts: ([["kind", runner.kind], ["isolation", isolationName(runner.isolation)], ["labels", runner.labels.join(" ")]] satisfies Fact[]).filter(([, value]) => value),
    harnesses: runnerHarnesses(runner),
    lastContact: runner.lastContact,
    removable: removable(runner, now),
  };
}

export function elapsed(since: Timestamp | undefined, now = Date.now()) {
  return formatDuration(Math.max(0, now - timestampMillis(since)));
}

// Runs wait when no runner has a free slot for them.
export function queueLine(queue: RunQueue | undefined, now = Date.now()) {
  if (!queue?.waiting) return "";
  const wait = queue.oldestQueuedAt ? elapsed(queue.oldestQueuedAt, now) : "";
  if (queue.waiting === 1) return wait ? `1 run has waited ${wait} for a runner` : "1 run is waiting for a runner";
  return `${queue.waiting} runs are waiting for a runner${wait ? `, the oldest for ${wait}` : ""}`;
}

// harnessWaits says which queued runs no online runner can take, because none
// has the harnesses, host labels or isolation they require.
export function harnessWaits(queue: RunQueue | undefined) {
  return (queue?.blocked ?? []).map(wait =>
    `${wait.waiting === 1 ? "1 run is" : `${wait.waiting} runs are`} waiting for a runner with ${runnerNeeds(wait.harnesses, wait.labels, wait.isolation)}`);
}

// missingHarnesses lists, once each, the harnesses queued runs wait for.
export function missingHarnesses(queue: RunQueue | undefined) {
  return [...new Set((queue?.blocked ?? []).flatMap(wait => wait.harnesses))];
}

// missingLabels lists, once each, the host labels queued runs wait for.
export function missingLabels(queue: RunQueue | undefined) {
  return [...new Set((queue?.blocked ?? []).flatMap(wait => wait.labels))];
}

// LabelWait is a host label queued runs wait for and no online runner has,
// with the queued jobs that need it, the oldest first.
export type LabelWait = { label: string; jobs: Job[] };

// labelWaits joins each label no online runner has to the queued jobs whose
// runs_on names it. queued is newest first, as ListJobs sorts it.
export function labelWaits(queue: RunQueue | undefined, queued: Job[] = []): LabelWait[] {
  const oldestFirst = [...queued].reverse();
  return missingLabels(queue)
    .map(label => ({ label, jobs: oldestFirst.filter(job => job.runsOn.includes(label)) }))
    .filter(wait => wait.jobs.length > 0);
}

// missingIsolations lists, once each, the isolation levels queued runs wait for.
export function missingIsolations(queue: RunQueue | undefined) {
  return [...new Set((queue?.blocked ?? []).map(wait => wait.isolation).filter(isolation => isolation > Isolation.NONE))];
}

// blockedHint says how to unblock the runs harnessWaits names: install what
// they need, label a runner, connect one that isolates enough, or change what
// the pipelines ask for.
export function blockedHint(queue: RunQueue | undefined) {
  const harnesses = missingHarnesses(queue).length > 0;
  const labels = missingLabels(queue).length > 0;
  const hints = [];
  if (harnesses && labels) hints.push("Install the harness or add the label in runner.yaml and restart the runner, or update the pipelines.");
  else if (labels) hints.push("Add the label to a runner in runner.yaml and restart the runner, or update the pipeline’s runs_on.");
  else if (harnesses) hints.push("Install the harness on a runner and restart the runner, or change the pipelines’ agents.");
  if (missingIsolations(queue).length) hints.push("Connect a runner that gives at least that isolation, or lower the pipeline’s isolation.");
  return hints.join(" ");
}

// blockedLine is every run harnessWaits names, and that no online runner has
// what they wait for.
export function blockedLine(queue: RunQueue | undefined) {
  const waits = harnessWaits(queue);
  if (!waits.length) return "";
  const missing = missingHarnesses(queue).length + missingLabels(queue).length + missingIsolations(queue).length;
  return `${waits.join(". ")}. No online runner has ${missing === 1 ? "it" : "them"}.`;
}

// A runner can be removed while it is out of contact and holds no job. One
// that asks for work again comes back.
export function removable(runner: Runner, now = Date.now()) {
  return !runnerOnline(runner, now) && !runner.jobs.length;
}

// Waiting runs cannot start while no runner is making contact.
export function stalled(runners: Runner[], queue: RunQueue | undefined, now = Date.now()) {
  return Boolean(queue?.waiting) && !runners.some(runner => runnerOnline(runner, now));
}

export function slotLine(busy: number, slots: number) {
  return `${busy} of ${slots} ${slots === 1 ? "slot" : "slots"} busy`;
}

// What the runners in contact can hold, and what they hold now.
export function fleet(runners: Runner[], now = Date.now()) {
  const online = runners.filter(runner => runnerOnline(runner, now));
  return {
    online: online.length,
    slots: online.reduce((total, runner) => total + (runner.slots || 1), 0),
    busy: online.reduce((total, runner) => total + runner.jobs.length, 0),
  };
}

export function fleetSummary(runners: Runner[], now = Date.now()) {
  const { online, slots, busy } = fleet(runners, now);
  return `${online} of ${runners.length} online, ${slotLine(busy, slots)}`;
}
