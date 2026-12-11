import type { Timestamp } from "@bufbuild/protobuf/wkt";
import {
  GateDecision,
  HistoryKind,
  JobState,
  RunState,
  StepKind,
  StepState,
  type HistoryEntry,
  type Job,
  type PipelineStep,
  type Run,
  type StepResult,
} from "@/gen/jidoka/v1/jobs_pb";
import type { AgentRef } from "@/gen/jidoka/v1/runners_pb";
import type { RunEvent } from "@/gen/jidoka/v1/runs_pb";
import { durationMillis, timestampMillis } from "@/lib/timestamp";
import { formatTokens } from "./dashboard";
import { formatDuration } from "./jobs";

// A step keeps the end of its output, which is where a failure shows.
export const outputLimit = 64 * 1024;

// StepStateName is a step's state as the UI shows it. The API's StepState is
// turned into one of these in a single place, stepStateName, so everything
// else on the page speaks in these words.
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

// RunStatus is a run's state as the page names it. An attempt also ends
// denied, when a person denied the gate it paused at.
export type RunStatus = "queued" | "running" | "waiting" | "succeeded" | "failed" | "cancelled" | "timed_out" | "interrupted" | "unknown";
export type AttemptStatus = RunStatus | "denied";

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

// StepView is a step of an attempt as the page shows it: what the run recorded
// for it, and what it printed.
export type StepView = {
  name: string;
  kind: StepKind;
  state: StepStateName;
  resumed: boolean;
  output: string;
  trimmed: boolean;
  // startedAt is when the step began, in milliseconds, from its first event.
  startedAt?: number;
  durationMillis?: number;
  error: string;
  tokens?: number;
  costUsd?: number;
  costUnknown: boolean;
  agents?: AgentRef[];
  // A gate a person decided says who decided it, and why.
  decidedBy?: string;
  reason?: string;
  restore?: WorkspaceRestore;
};

// A step of a pipeline, which always names its agents.
export type PipelineNode = StepView & { agents: AgentRef[] };

// WorkspaceRestore is the checkout of a run that continues an attempt, which
// the page tucks under the step the run continues after. A run resumed after a
// gate brings its workspace back, under that gate. A merge gate run checks out
// head, the pull request's head, under the last step of the runs before it.
export type WorkspaceRestore = {
  runId: string;
  runner: string;
  head: string;
  state: StepStateName;
  durationMillis?: number;
  startedAt?: number;
  output: string;
  error: string;
};

// shortSha is a commit as the page shows it, by its first 7 characters.
export function shortSha(sha: string): string {
  return sha.slice(0, 7);
}

// blankStep is a step with nothing recorded about it yet.
export function blankStep(name: string, state: StepStateName, init: Partial<StepView> = {}): StepView {
  return { name, kind: StepKind.UNSPECIFIED, state, resumed: false, output: "", trimmed: false, error: "", costUnknown: false, ...init };
}

// A step begins at step.started. Runs from before the steps runner marked
// their stages with stage.started and "name=<name> kind=<kind>".
function stepName(event: RunEvent): string | null {
  if (event.type === "step.started") return /^name=(.*)$/.exec(event.message)?.[1] || "step";
  if (event.type === "stage.started") return /^name=(.*) kind=\w+$/.exec(event.message)?.[1] || "stage";
  return null;
}

function finiteMillis(at: Timestamp | undefined): number | undefined {
  const millis = timestampMillis(at);
  return Number.isFinite(millis) ? millis : undefined;
}

// steps turns a run's events into its steps, in the order they ran, with what
// each one printed. results, from the finished run, adds each step's result.
// While the run is going, the last step that started is the one running.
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

// latestAction is the last action a step's output names, without the prefix.
export function latestAction(output = ""): string {
  const lines = output.split("\n");
  for (let index = lines.length - 1; index >= 0; index -= 1) {
    if (lines[index].startsWith(actionPrefix)) return lines[index].slice(actionPrefix.length).trim();
  }
  return "";
}

// pipeline is the job's steps as a graph shows them: every step of its
// pipeline, in order, with what the latest run says about each. Steps the run
// has not reached are pending while it goes, and skipped once it has ended. A
// run of an older pipeline shows its own steps.
//
// Each step names its agents: the ones the run recorded for it, even none, and
// otherwise the ones the pipeline says it runs.
export function pipeline(planned: PipelineStep[] = [], ran: StepView[] = [], status: AttemptStatus | "" = ""): PipelineNode[] {
  const going = !status || status === "running" || status === "queued" || status === "waiting";
  const plannedAgents = new Map(planned.map(step => [step.name, step.agents]));
  const seen = new Map(ran.map(step => [step.name, step]));
  const names = ran.length && ran.some(step => !plannedAgents.has(step.name)) ? ran.map(step => step.name) : planned.length ? planned.map(step => step.name) : ran.map(step => step.name);
  return names.map(name => {
    const step = seen.get(name) ?? blankStep(name, going ? "pending" : "skipped");
    return { ...step, agents: step.agents ?? plannedAgents.get(name) ?? [] };
  });
}

type Timed = Pick<StepView, "state" | "startedAt" | "durationMillis"> & { kind?: StepKind };

// stepTime is how long a step took, or, while it runs, how long it has run.
export function stepTime(step: Timed, now = Date.now()): string {
  if (step.state === "waiting" || step.state === "approved" || step.state === "denied") return "";
  if ((step.state === "timed_out" || step.state === "cancelled") && (step.kind === StepKind.GATE || !step.durationMillis)) return "";
  if (step.state === "running" && step.startedAt !== undefined) return formatDuration(now - step.startedAt);
  return step.durationMillis !== undefined ? formatDuration(step.durationMillis) : "";
}

// groupExecutions collapses gate-paused runs (waiting) together with their
// approved continuation runs (resumeFromStep set) into one logical execution,
// including across multi-gate pipelines. A merge gate run (headSha set) joins
// the attempt of the run that opened its pull request, and so does a merge gate
// run that retries it. Genuine retries (after failed, succeeded, or cancelled
// runs, or full reruns without resumeFromStep) remain separate attempts.
export function groupExecutions(runs: Run[] = []): { number: number; runs: Run[] }[] {
  const groups: { number: number; runs: Run[] }[] = [];
  for (const run of runs) {
    const current = groups[groups.length - 1];
    const previous = current?.runs[current.runs.length - 1];
    if (previous && ((previous.state === RunState.WAITING && run.resumeFromStep) || run.headSha)) {
      current.runs.push(run);
    } else {
      groups.push({ number: groups.length + 1, runs: [run] });
    }
  }
  return groups;
}

// executionDuration adds up active run time across all runs in one logical
// execution, excluding idle wait time spent paused at approval gates.
export function executionDuration(runs: Pick<Run, "startedAt" | "endedAt">[] = [], now = Date.now()): string {
  let total = 0;
  let hasAny = false;
  for (const run of runs) {
    if (!run.startedAt) continue;
    const start = timestampMillis(run.startedAt);
    const end = run.endedAt ? timestampMillis(run.endedAt) : now;
    if (!Number.isFinite(start) || !Number.isFinite(end)) continue;
    total += Math.max(0, end - start);
    hasAny = true;
  }
  return hasAny ? formatDuration(total) : "";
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
  continued: boolean;
  isLatest: boolean;
  isLastGateInGroup: boolean;
  job: Pick<Job, "state" | "gate"> | undefined;
  history: HistoryEntry[];
  // The window the run's gate was decided in, in milliseconds. NaN is open.
  runEndedAt: number;
  nextBoundaryAt: number;
};

type ResolvedGate = { state: StepStateName; decidedBy: string; reason: string };

function resolveGateDecision(gateName: string, { continued, isLatest, isLastGateInGroup, job, history, runEndedAt, nextBoundaryAt }: GateDecisionContext): ResolvedGate {
  const gate = job?.gate;
  if (continued) {
    const approvals = history.map(parseGateApprovalEntry).filter(entry => entry !== null);
    const named = approvals.filter(item => item.step === gateName);
    const match = pickEntryInWindow(named.length ? named : approvals.filter(item => !item.step), runEndedAt, nextBoundaryAt);
    if (match) return { state: "approved", decidedBy: match.decidedBy, reason: match.reason };
    if (isLatest && isLastGateInGroup && gate?.decision === GateDecision.APPROVED) {
      return { state: "approved", decidedBy: gate.decidedBy, reason: gate.reason };
    }
    return { state: "approved", decidedBy: "", reason: "" };
  }

  if (isLatest) {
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

// gateDecisionNote formats an approver/denier and optional reason for display
// beside a decided gate step.
export function gateDecisionNote(step: Pick<StepView, "decidedBy" | "reason"> | undefined): string {
  if (!step) return "";
  const parts = [];
  if (step.decidedBy) parts.push(`by ${step.decidedBy}`);
  if (step.reason) parts.push(step.reason);
  return parts.join(": ");
}

export type StitchedExecution = {
  list: StepView[];
  restores: WorkspaceRestore[];
  orphanRestores: WorkspaceRestore[];
  activeRestore: WorkspaceRestore | null;
  status: AttemptStatus;
};

// stitchExecution combines one logical execution's runs (a single run, or a
// gate-paused run plus its approved continuation runs, and a merge gate run
// after the run that opened its pull request) into one unified step list,
// resolving gate decisions and tucking each continuation's behind-the-scenes
// checkout into restore metadata attached to the step it continues after.
export function stitchExecution(runs: Run[] = [], eventsByRun: Record<string, RunEvent[]> = {}, { job, history = [], isLatest = false, nextExecutionStartedAt }: {
  job?: Pick<Job, "state" | "gate">;
  history?: HistoryEntry[];
  isLatest?: boolean;
  nextExecutionStartedAt?: Timestamp;
} = {}): StitchedExecution {
  if (!runs.length) return { list: [], restores: [], orphanRestores: [], activeRestore: null, status: "unknown" };

  const order: string[] = [];
  const byName = new Map<string, StepView>();
  const restoresByStep = new Map<string, WorkspaceRestore>();
  const orphanRestores: WorkspaceRestore[] = [];
  // The last gate the runs paused at, and what became of it.
  const latest: { gate: string; state: StepStateName | "" } = { gate: "", state: "" };
  // The last step the runs before the first merge gate run listed. Every merge
  // gate run of the attempt, a retried one too, continues after it.
  let beforeMergeGate = "";

  const put = (step: StepView) => {
    if (!byName.has(step.name)) order.push(step.name);
    byName.set(step.name, step);
  };

  for (let index = 0; index < runs.length; index += 1) {
    const run = runs[index];
    const isMergeGate = index > 0 && Boolean(run.headSha);
    const isContinuation = isMergeGate || (index > 0 && Boolean(run.resumeFromStep));
    const isLast = index === runs.length - 1;
    const isLastGateInGroup = !runs.slice(index + 1).some(later => later.state === RunState.WAITING);
    const nextBoundaryAt = timestampMillis(!isLast ? runs[index + 1].startedAt : nextExecutionStartedAt);
    const runSteps = steps(eventsByRun[run.id], run.steps, run.state);
    const status = runStatus(run.state);

    // A step that waits is a gate, and whether it is still waiting, or was
    // approved, denied or timed out, is the job's to say.
    const putStep = (step: StepView) => {
      if (step.state !== "waiting") return put(step);
      const decision = resolveGateDecision(step.name, { continued: !isLast, isLatest, isLastGateInGroup, job, history, runEndedAt: timestampMillis(run.endedAt), nextBoundaryAt });
      latest.gate = step.name;
      latest.state = decision.state;
      put({ ...step, kind: StepKind.GATE, state: decision.state, decidedBy: decision.decidedBy, reason: decision.reason });
    };

    if (isContinuation) {
      if (isMergeGate && !beforeMergeGate) beforeMergeGate = order[order.length - 1] ?? "";
      // The step this run continues after.
      const after = isMergeGate ? beforeMergeGate : latest.gate;
      const checkoutStep = runSteps.find(step => step.name === "checkout");
      if (checkoutStep && byName.has("checkout")) {
        const restore: WorkspaceRestore = {
          runId: run.id,
          runner: run.runner,
          head: run.headSha,
          state: checkoutStep.state,
          durationMillis: checkoutStep.durationMillis,
          startedAt: checkoutStep.startedAt,
          output: checkoutStep.output,
          error: checkoutStep.error,
        };
        const resumeStep = run.steps.find(step => step.name === run.resumeFromStep);
        if (status === "failed" && restore.state === "succeeded" && run.failedStep === run.resumeFromStep && resumeStep?.state === StepState.SKIPPED) {
          restore.state = "failed";
          restore.error = restore.error || run.report?.summary || "Failed to restore workspace checkpoint";
        }
        if (after && byName.has(after)) {
          restoresByStep.set(after, restore);
        } else {
          orphanRestores.push(restore);
        }
      }

      for (const step of runSteps) {
        if (step.name === "checkout" && byName.has("checkout")) continue;
        if (step.state === "skipped" && step.resumed) continue;
        if (step.state === "skipped") {
          const existing = byName.get(step.name);
          if (existing && (existing.state === "succeeded" || existing.state === "approved")) continue;
        }
        putStep(step);
      }

      if (isLast && (status === "queued" || status === "running") && !run.steps.length) {
        const afterIndex = after ? order.indexOf(after) : -1;
        for (let pos = afterIndex + 1; pos < order.length; pos += 1) {
          const existing = byName.get(order[pos]);
          if (existing && existing.state === "skipped") {
            byName.set(order[pos], { ...existing, state: "pending" });
          }
        }
      }
    } else {
      for (const step of runSteps) putStep(step);
    }
  }

  const lastRun = runs[runs.length - 1];
  const lastStatus = runStatus(lastRun.state);
  const resumingAfterGate = latest.state === "approved" && job?.state === JobState.RUNNING;
  if (lastStatus === "waiting" && (latest.state === "waiting" || resumingAfterGate)) {
    const gateIndex = latest.gate ? order.indexOf(latest.gate) : -1;
    for (let pos = gateIndex + 1; pos < order.length; pos += 1) {
      const existing = byName.get(order[pos]);
      if (existing && existing.state === "skipped" && !existing.resumed) {
        byName.set(order[pos], { ...existing, state: "pending" });
      }
    }
  }

  const restores: WorkspaceRestore[] = [];
  const list = order.map(name => {
    const step = byName.get(name)!;
    const restore = restoresByStep.get(name);
    if (restore) {
      restores.push(restore);
      return { ...step, restore };
    }
    return step;
  });
  restores.push(...orphanRestores);

  const activeRestore = lastStatus === "running"
    ? restores.find(restore => restore.runId === lastRun.id && restore.state === "running") ?? null
    : null;

  let status: AttemptStatus = lastStatus;
  if (lastStatus === "waiting") {
    if (latest.state === "waiting") status = "waiting";
    else if (resumingAfterGate) status = "queued";
    else if (latest.state === "denied") status = "denied";
    else if (latest.state === "timed_out") status = "timed_out";
    else status = "cancelled";
  }

  return { list, restores, orphanRestores, activeRestore, status };
}

type Spend = { tokens?: number | bigint; costUsd?: number; costUnknown?: boolean };

// spend says what a step or a run spent: its tokens and cost. A harness that
// reports no cost leaves it unknown, so a known part is marked with a plus and
// no cost at all says so, instead of reading as free.
export function spend({ tokens, costUsd, costUnknown }: Spend = {}): string {
  const parts = [];
  if (tokens) parts.push(`${formatTokens(Number(tokens))} tokens`);
  if (costUsd !== undefined) parts.push(`$${costUsd.toFixed(2)}${costUnknown ? "+" : ""}`);
  else if (costUnknown) parts.push("cost not reported");
  return parts.join(" · ");
}

// runSpend adds up the spend of a run's steps.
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

// runContext says what Jidoka put into the context of a run's agents before
// their task, an estimate, or nothing when no step measured it.
export function runContext(results: { contextTokens?: number | bigint }[] = []): string {
  const tokens = results.reduce((sum, result) => sum + Number(result.contextTokens ?? 0), 0);
  return tokens > 0 ? `~${formatTokens(tokens)} context tokens` : "";
}

// spendTitle explains a cost that leaves part of the spend out.
export function spendTitle(unknown: boolean): string | undefined {
  return unknown ? "An agent here reports no cost, so its spend is not counted" : undefined;
}

// noStepsNote is what a run with no steps to show says. Its events may still
// be loading. Once they have loaded, a finished run with none never ran a step.
export function noStepsNote(status: AttemptStatus, loaded: boolean): string {
  if (status === "queued") return "No step has started.";
  if (!loaded) return "Loading steps";
  return status === "running" ? "No step has started." : "No steps ran.";
}
