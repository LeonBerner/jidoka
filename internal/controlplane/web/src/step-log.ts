import type { Timestamp } from "@bufbuild/protobuf/wkt";
import {
  GateDecision,
  HistoryKind,
  JobState,
  RunState,
  StepKind,
  StepState,
  type GetJobResponse,
  type HistoryEntry,
  type Job,
  type PipelineStep,
  type Run,
  type StepResult,
} from "@/gen/jidoka/v1/jobs_pb";
import type { AgentRef, RunnerJob } from "@/gen/jidoka/v1/runners_pb";
import type { RunEvent } from "@/gen/jidoka/v1/runs_pb";
import { durationMillis, timestampMillis } from "@/lib/timestamp";
import { formatTokens } from "./stats";
import { formatDuration, jobState } from "./jobs";

// A step keeps the end of its output, which is where a failure shows.
export const outputLimit = 64 * 1024;

// The API's StepState is turned into one of these in a single place, stepStateName,
// so everything else on the page speaks in these words.
export type StepStateName = "pending" | "running" | "succeeded" | "failed" | "skipped" | "waiting" | "approved" | "denied" | "timed_out" | "cancelled" | "held" | "unknown";

const stepStateNames: Record<StepState, StepStateName> = {
  [StepState.UNSPECIFIED]: "unknown",
  [StepState.PENDING]: "pending",
  [StepState.RUNNING]: "running",
  [StepState.SUCCEEDED]: "succeeded",
  [StepState.FAILED]: "failed",
  [StepState.SKIPPED]: "skipped",
  [StepState.WAITING]: "waiting",
  [StepState.APPROVED]: "approved",
  [StepState.DENIED]: "denied",
  [StepState.TIMED_OUT]: "timed_out",
  [StepState.CANCELLED]: "cancelled",
  [StepState.HELD]: "held",
  [StepState.UNKNOWN]: "unknown",
};

export function stepStateName(state: StepState): StepStateName {
  return stepStateNames[state];
}

export type RunStatus = "queued" | "running" | "waiting" | "succeeded" | "failed" | "cancelled" | "timed_out" | "interrupted" | "unknown";

// For a run that stopped at a gate, RunOutcome says what became of the gate.
export type RunOutcome = RunStatus | "approved" | "denied";

const runStatuses: Record<RunState, RunStatus> = {
  [RunState.UNSPECIFIED]: "unknown",
  [RunState.QUEUED]: "queued",
  [RunState.RUNNING]: "running",
  [RunState.WAITING]: "waiting",
  [RunState.SUCCEEDED]: "succeeded",
  [RunState.FAILED]: "failed",
  [RunState.CANCELLED]: "cancelled",
  [RunState.TIMED_OUT]: "timed_out",
  [RunState.INTERRUPTED]: "interrupted",
};

export function runStatus(state: RunState): RunStatus {
  return runStatuses[state];
}

export type StepView = {
  name: string;
  kind: StepKind;
  state: StepStateName;
  resumed: boolean;
  output: string;
  trimmed: boolean;
  // In milliseconds, from the step's first event.
  startedAt?: number;
  durationMillis?: number;
  error: string;
  tokens?: number;
  costUsd?: number;
  costUnknown: boolean;
  agents?: AgentRef[];
  // repeats are the tool calls that the step's agents made again and again
  // with the same result. Once the step has a result, they are the recorded
  // ones. While the step runs, they are the ones that its log shows.
  repeats: Repeat[];
  decidedBy?: string;
  reason?: string;
};

// Repeat is a tool call an agent made count times with the same input and got
// the same result each time.
export type Repeat = { tool: string; count: number; failed: boolean };

// repeatLine is what a formatter writes under a call that made a repeat or
// grew one (RepeatLine in internal/harness). Examples are
// "  same failure 3 times: Bash" and "  same result 10 times: Read".
const repeatLine = /^ {2}same (failure|result) (\d+) times: (\S.*)$/;

export function parseRepeat(line: string): Repeat | undefined {
  const match = repeatLine.exec(line);
  return match ? { tool: match[3], count: Number(match[2]), failed: match[1] === "failure" } : undefined;
}

// growsRepeat says whether next is the same repeat as found, one call later.
export function growsRepeat(found: Repeat, next: Repeat): boolean {
  return found.tool === next.tool && found.failed === next.failed && found.count === next.count - 1;
}

// repeatsIn reads the repeats a step's log shows, each at its last count.
export function repeatsIn(output: string): Repeat[] {
  const repeats: Repeat[] = [];
  for (const line of output.split("\n")) {
    const repeat = parseRepeat(line);
    if (!repeat) continue;
    const grown = repeats.findLastIndex(found => growsRepeat(found, repeat));
    if (grown >= 0) repeats[grown] = repeat;
    else repeats.push(repeat);
  }
  return repeats;
}

// repeatWords says what a repeat is: "Bash failed the same way 3 times".
export function repeatWords(repeat: Repeat): string {
  return `${repeat.tool} ${repeat.failed ? "failed the same way" : "got the same result"} ${repeat.count} times`;
}

function recordedRepeats(result: StepResult): Repeat[] {
  return result.repeats.map(repeat => ({ tool: repeat.tool, count: repeat.count, failed: repeat.failed }));
}

export function shortSha(sha: string): string {
  return sha.slice(0, 7);
}

export function blankStep(name: string, state: StepStateName, init: Partial<StepView> = {}): StepView {
  return { name, kind: StepKind.UNSPECIFIED, state, resumed: false, output: "", trimmed: false, error: "", costUnknown: false, repeats: [], ...init };
}

function stepName(event: RunEvent): string | null {
  if (event.type !== "step.started") return null;
  return /^name=(.*)$/.exec(event.message)?.[1] || "step";
}

function finiteMillis(at: Timestamp | undefined): number | undefined {
  const millis = timestampMillis(at);
  return Number.isFinite(millis) ? millis : undefined;
}

// results, from the finished run, adds each step's result. While the run goes,
// the last step that started is the one that runs.
export function steps(events: RunEvent[] = [], results: StepResult[] = [], runState: RunState = RunState.UNSPECIFIED): StepView[] {
  const found: { name: string; output: string; trimmed: boolean; startedAt?: number }[] = [];
  const decoders = new Map<string, TextDecoder>();
  let current: (typeof found)[number] | null = null;
  for (const event of events) {
    const name = stepName(event);
    if (name !== null) {
      current = { name, output: "", trimmed: false, startedAt: finiteMillis(event.time) };
      found.push(current);
      decoders.clear();
      continue;
    }
    if (!current || event.type !== "process.output") continue;
    const stream = event.stream || "stdout";
    let decoder = decoders.get(stream);
    if (!decoder) decoders.set(stream, decoder = new TextDecoder());
    const joined = current.output + decoder.decode(event.data, { stream: true });
    if (joined.length > outputLimit) current.trimmed = true;
    current.output = joined.slice(-outputLimit);
  }
  const going = runState === RunState.RUNNING || runState === RunState.QUEUED;
  const started = new Map(found.map(step => [step.name, step]));
  const named: { name: string; result?: StepResult }[] = results.length
    ? results.map(result => ({ name: result.name, result }))
    : found.map(step => ({ name: step.name }));
  return named.map(({ name, result }, index) => {
    const step = started.get(name) ?? { name, output: "", trimmed: false };
    const recorded = result && result.state !== StepState.UNSPECIFIED ? stepStateName(result.state) : undefined;
    const state = recorded ?? (going && index === named.length - 1 ? "running" : going ? "succeeded" : "unknown");
    const view: StepView = {
      ...blankStep(name, state),
      ...step,
      kind: result?.kind ?? StepKind.UNSPECIFIED,
      resumed: result?.resumed ?? false,
      durationMillis: durationMillis(result?.duration),
      error: result?.error ?? "",
      tokens: result?.tokens === undefined ? undefined : Number(result.tokens),
      costUsd: result?.costUsd,
      costUnknown: result?.costUnknown ?? false,
      repeats: result && recorded ? recordedRepeats(result) : repeatsIn(step.output),
    };
    // Only a recorded result of a step that ran says which agents ran. A state
    // inferred while the run goes, or a skip, leaves agents unset, so the
    // pipeline shows the planned ones.
    if (result && recorded && recorded !== "skipped") view.agents = result.agents;
    return view;
  });
}

// actionPrefix starts every line jidoka agent-log writes for an action.
export const actionPrefix = "▸ ";

export function latestAction(output = ""): string {
  const lines = output.split("\n");
  for (let index = lines.length - 1; index >= 0; index -= 1) {
    if (lines[index].startsWith(actionPrefix)) return lines[index].slice(actionPrefix.length).trim();
  }
  return "";
}

// A step that the run did not reach is pending. A run of an older pipeline shows its
// own steps.
export function pipeline(planned: PipelineStep[] = [], ran: StepView[] = []): StepView[] {
  const plannedNames = new Set(planned.map(step => step.name));
  const seen = new Map(ran.map(step => [step.name, step]));
  const names = !planned.length || ran.some(step => !plannedNames.has(step.name)) ? ran.map(step => step.name) : planned.map(step => step.name);
  return names.map(name => seen.get(name) ?? blankStep(name, "pending"));
}

type Timed = Pick<StepView, "state" | "startedAt" | "durationMillis"> & { kind?: StepKind };

export function stepTime(step: Timed, now = Date.now()): string {
  if (step.state === "waiting" || step.state === "approved" || step.state === "denied") return "";
  if ((step.state === "timed_out" || step.state === "cancelled") && (step.kind === StepKind.GATE || !step.durationMillis)) return "";
  if (step.state === "running" && step.startedAt !== undefined) return formatDuration(now - step.startedAt);
  return step.durationMillis !== undefined ? formatDuration(step.durationMillis) : "";
}

export function runDuration(run: Pick<Run, "startedAt" | "endedAt">, now = Date.now()): string {
  const start = timestampMillis(run.startedAt);
  const end = run.endedAt ? timestampMillis(run.endedAt) : now;
  if (!run.startedAt || !Number.isFinite(start) || !Number.isFinite(end)) return "";
  return formatDuration(Math.max(0, end - start));
}

type GateApproval = { step: string; decidedBy: string; reason: string; time: number };
type GateOutcome = { state: "timed_out" | "denied"; decidedBy: string; reason: string; time: number };

function parseGateApprovalEntry(entry: HistoryEntry): GateApproval | null {
  if (entry.kind !== HistoryKind.COMMENT) return null;
  const trimmed = entry.body.trim();
  const time = timestampMillis(entry.createdAt);
  const named = /^Approved gate "([^"]+)"(?:\.|:\s*([\s\S]*))$/.exec(trimmed);
  if (named) return { step: named[1], decidedBy: entry.author, reason: (named[2] || "").trim(), time };
  const generic = /^Approved gate(?:\.|:\s*([\s\S]*))$/.exec(trimmed);
  if (generic) return { step: "", decidedBy: entry.author, reason: (generic[1] || "").trim(), time };
  return null;
}

function parseGateOutcomeEntry(entry: HistoryEntry): GateOutcome | null {
  if (entry.kind !== HistoryKind.MESSAGE) return null;
  const trimmed = entry.body.trim();
  const time = timestampMillis(entry.createdAt);
  if (/^Gate timed out(?:\.| after )/.test(trimmed)) return { state: "timed_out", decidedBy: "", reason: "", time };
  const deniedByWithReason = /^Denied by ([^:]+):\s*([\s\S]*)$/.exec(trimmed);
  if (deniedByWithReason) return { state: "denied", decidedBy: deniedByWithReason[1].trim(), reason: deniedByWithReason[2].trim(), time };
  const deniedBy = /^Denied by (.+)\.$/.exec(trimmed);
  if (deniedBy) return { state: "denied", decidedBy: deniedBy[1].trim(), reason: "", time };
  const denied = /^Denied(?:\.|:\s*([\s\S]*))$/.exec(trimmed);
  if (denied) return { state: "denied", decidedBy: "", reason: (denied[1] || "").trim(), time };
  return null;
}

function pickEntryInWindow<T extends { time: number }>(candidates: T[], afterTime: number, beforeTime: number): T | null {
  return candidates.find(item => {
    if (!Number.isFinite(item.time)) return true;
    if (Number.isFinite(afterTime) && item.time < afterTime - 1000) return false;
    if (Number.isFinite(beforeTime) && item.time > beforeTime + 1000) return false;
    return true;
  }) ?? null;
}

type GateDecisionContext = {
  // continued says the next run carried on after the gate, so it was approved.
  continued: boolean;
  // ownGate says the job's gate, and its state, describe this gate: the gate
  // of the latest run, or the last gate a person approved.
  ownGate: boolean;
  job: Pick<Job, "state" | "gate"> | undefined;
  history: HistoryEntry[];
  // The window the run's gate was decided in, in milliseconds. NaN is open.
  runEndedAt: number;
  nextBoundaryAt: number;
};

type ResolvedGate = { state: StepStateName; decidedBy: string; reason: string };

function resolveGateDecision(gateName: string, { continued, ownGate, job, history, runEndedAt, nextBoundaryAt }: GateDecisionContext): ResolvedGate {
  const gate = job?.gate;
  if (continued) {
    const approvals = history.map(parseGateApprovalEntry).filter(entry => entry !== null);
    const named = approvals.filter(item => item.step === gateName);
    const match = pickEntryInWindow(named.length ? named : approvals.filter(item => !item.step), runEndedAt, nextBoundaryAt);
    if (match) return { state: "approved", decidedBy: match.decidedBy, reason: match.reason };
    if (ownGate && gate?.decision === GateDecision.APPROVED) {
      return { state: "approved", decidedBy: gate.decidedBy, reason: gate.reason };
    }
    return { state: "approved", decidedBy: "", reason: "" };
  }

  if (ownGate) {
    if (job?.state === JobState.WAITING) return { state: "waiting", decidedBy: "", reason: "" };
    if (gate?.decision === GateDecision.APPROVED) return { state: "approved", decidedBy: gate.decidedBy, reason: gate.reason };
    if (gate?.decision === GateDecision.DENIED) return { state: "denied", decidedBy: gate.decidedBy, reason: gate.reason };
    if (gate?.decision === GateDecision.TIMED_OUT) return { state: "timed_out", decidedBy: "", reason: "" };
    return { state: "cancelled", decidedBy: "", reason: "" };
  }

  const outcomes = history.map(parseGateOutcomeEntry).filter(entry => entry !== null);
  const match = pickEntryInWindow(outcomes, runEndedAt, nextBoundaryAt);
  if (match) return { state: match.state, decidedBy: match.decidedBy, reason: match.reason };
  return { state: "cancelled", decidedBy: "", reason: "" };
}

export function gateDecisionNote(step: Pick<StepView, "decidedBy" | "reason"> | undefined): string {
  if (!step) return "";
  const parts = [];
  if (step.decidedBy) parts.push(`by ${step.decidedBy}`);
  if (step.reason) parts.push(step.reason);
  return parts.join(": ");
}

export type RunView = {
  run: Run;
  number: number;
  mergeGate: boolean;
  outcome: RunOutcome;
  gate: string;
  steps: StepView[];
};

// A run that stopped at a gate stands where the gate does.
function outcomeOf(run: Run, gate: StepStateName | ""): RunOutcome {
  const status = runStatus(run.state);
  if (status !== "waiting" || !gate || gate === "waiting") return status;
  return gate === "approved" || gate === "denied" || gate === "timed_out" ? gate : "cancelled";
}

// plannedFor is the part of the pipeline that a run runs:
//   - for a run from the first step, all of it
//   - for a resumed run, checkout and the steps from the one it carries on from
//   - for a merge gate run, the steps that it ran
function plannedFor(run: Run, mergeGate: boolean, planned: PipelineStep[], ran: StepView[]): PipelineStep[] {
  if (mergeGate) return planned.filter(step => ran.some(done => done.name === step.name));
  const from = planned.findIndex(step => step.name === run.resumeFromStep);
  if (!run.resumeFromStep || from < 0) return planned;
  return [...planned.filter(step => step.name === "checkout"), ...planned.slice(from)];
}

// runViews is every run of a job, oldest first, each with the steps it ran.
//
// A step a resumed run skipped because an earlier run did it is left out: it
// is the earlier run's. A gate is approved when the next run carried on after
// it, and the job, or its history, says what became of any other. The steps
// after a gate that waits, or that was approved and is about to carry on,
// are pending. Once a later run carried on, they are that run's.
//
// A gate approved with no run to carry on after it, as when the job was
// cancelled first, ends its run cancelled. While the latest run goes or waits
// at a gate, the steps that it did not reach are pending. A merge step that
// passed while the job is held for a person left the pull request open, so it
// is held.
export function runViews(runs: Run[] = [], eventsByRun: Record<string, RunEvent[]> = {}, { job, history = [], planned = [], held = false }: {
  job?: Pick<Job, "state" | "gate">;
  history?: HistoryEntry[];
  planned?: PipelineStep[];
  held?: boolean;
} = {}): RunView[] {
  const agentsOf = new Map(planned.map(step => [step.name, step.agents]));
  return runs.map((run, index) => {
    const next = runs[index + 1];
    const latest = !next;
    const mergeGate = index > 0 && Boolean(run.headSha);
    const continued = run.state === RunState.WAITING && Boolean(next?.resumeFromStep);
    const ownGate = continued ? !runs.slice(index + 1).some(later => later.state === RunState.WAITING) : latest;
    const stop: { gate: string; state: StepStateName | "" } = { gate: "", state: "" };
    let list = steps(eventsByRun[run.id], run.steps, run.state)
      .filter(step => !(step.state === "skipped" && step.resumed))
      .map(step => {
        if (step.state !== "waiting") return step;
        const decision = resolveGateDecision(step.name, { continued, ownGate, job, history, runEndedAt: timestampMillis(run.endedAt), nextBoundaryAt: timestampMillis(next?.startedAt) });
        stop.gate = step.name;
        stop.state = decision.state;
        return { ...step, kind: StepKind.GATE, state: decision.state, decidedBy: decision.decidedBy, reason: decision.reason };
      });
    const { gate, state: gateState } = stop;
    const carryingOn = gateState === "waiting" || (gateState === "approved" && latest && job?.state === JobState.RUNNING);
    const outcome = gateState === "approved" && !continued && !carryingOn ? "cancelled" : outcomeOf(run, gateState);

    if (gate) {
      const through = list.findIndex(step => step.name === gate) + 1;
      if (continued) list = list.slice(0, through);
      else if (carryingOn) list = [...list.slice(0, through), ...list.slice(through).map(step => step.state === "skipped" ? { ...step, state: "pending" as const } : step)];
    }
    if (latest && (outcome === "queued" || outcome === "running" || carryingOn)) list = pipeline(plannedFor(run, mergeGate, planned, list), list);
    if (held && latest) list = list.map(step => step.name === "merge" && step.state === "succeeded" ? { ...step, state: "held" } : step);

    return {
      run,
      number: index + 1,
      mergeGate,
      outcome,
      gate,
      steps: list.map(step => ({ ...step, agents: step.agents ?? agentsOf.get(step.name) ?? [] })),
    };
  });
}

// jobSteps is every step of a job's pipeline as its latest runs left it, for a
// row of step lamps. Each step is as the last run to reach it says. The runs
// count from the latest run that started at the first step on. So a run that
// carried on after a gate, or a merge gate run, adds to it. Such a run's
// checkout restores the workspace, so the first run's checkout stands. A step
// that none of them reached is pending while the job goes, and skipped once
// the job ended.
//
// A run records its steps when it ends. So while a run goes, progress, the
// step that its runner says it is on, is `running`. The steps before it that
// the run did not record passed.
export function jobSteps({ job, runs, steps: planned, history }: Pick<GetJobResponse, "job" | "runs" | "steps" | "history">, progress?: Pick<RunnerJob, "step" | "stepStartedAt">): StepView[] {
  const views = runViews(runs, {}, { job, history, planned, held: jobState(job) === "needs_you" });
  const start = views.findLastIndex(view => !view.mergeGate && !view.run.resumeFromStep);
  const reached = new Map<string, StepView>();
  for (const view of views.slice(Math.max(0, start))) {
    for (const step of view.steps) if (!(step.name === "checkout" && reached.has("checkout"))) reached.set(step.name, step);
  }
  const latest = views.at(-1)?.outcome;
  const going = !latest || latest === "queued" || latest === "running" || latest === "waiting" || latest === "approved";
  const agentsOf = new Map(planned.map(step => [step.name, step.agents]));
  const list = pipeline(planned, [...reached.values()]).map((step): StepView => reached.has(step.name)
    ? step
    : { ...step, state: going ? "pending" : "skipped", agents: agentsOf.get(step.name) ?? [] });
  const at = progress?.step ? list.findIndex(step => step.name === progress.step) : -1;
  if (at < 0) return list;
  return list.map((step, index) => {
    if (index === at) return { ...step, state: "running", startedAt: finiteMillis(progress?.stepStartedAt) ?? step.startedAt };
    return index < at && step.state === "pending" ? { ...step, state: "succeeded" } : step;
  });
}

type Spend = { tokens?: number | bigint; costUsd?: number; costUnknown?: boolean };

// spend says what a step or a run spent: its tokens and cost. A harness that
// reports no cost leaves it unknown. So spend marks a known part with a plus,
// and says so when there is no cost at all, instead of reading as free.
export function spend({ tokens, costUsd, costUnknown }: Spend = {}): string {
  const parts = [];
  if (tokens) parts.push(`${formatTokens(Number(tokens))} tokens`);
  if (costUsd !== undefined) parts.push(`$${costUsd.toFixed(2)}${costUnknown ? "+" : ""}`);
  else if (costUnknown) parts.push("cost not reported");
  return parts.join(" · ");
}

export function runSpend(results: Spend[] = []): string {
  let tokens = 0;
  let costUsd: number | undefined;
  let costUnknown = false;
  for (const result of results) {
    tokens += Number(result.tokens ?? 0);
    if (result.costUsd !== undefined) costUsd = (costUsd ?? 0) + result.costUsd;
    costUnknown ||= Boolean(result.costUnknown);
  }
  return spend({ tokens, costUsd, costUnknown });
}

export function runContext(results: { contextTokens?: number | bigint }[] = []): string {
  const tokens = results.reduce((sum, result) => sum + Number(result.contextTokens ?? 0), 0);
  return tokens > 0 ? `~${formatTokens(tokens)} context tokens` : "";
}

export function spendTitle(unknown: boolean): string | undefined {
  return unknown ? "An agent here reports no cost, so its spend is not counted" : undefined;
}

// A run's events can still load. Once they loaded, a finished run with
// none never ran a step.
export function noStepsNote(status: RunOutcome, loaded: boolean): string {
  if (status === "queued") return "No step has started.";
  if (!loaded) return "Loading steps";
  return status === "running" ? "No step has started." : "No steps ran.";
}
