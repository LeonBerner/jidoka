import React, { useRef } from "react";
import { ChevronRight, Reply } from "lucide-react";
import { Code } from "@/components/ui/code";
import { StatusIcon } from "@/components/ui/status-icon";
import type { HistoryEntry } from "@/gen/jidoka/v1/jobs_pb";
import { cn, focusRing } from "@/lib/utils";
import { agentSummary } from "../agents";
import { contextTitle } from "../stats";
import { latestAction, noStepsNote, runContext, runDuration, runSpend, shortSha, spendTitle, type RunOutcome, type RunView, type StepView } from "../step-log";
import { runEnding, runLabel, type Ending, type RunEntry, type Selection } from "./runs";
import { runAndon, stepAndon, stepStatusText, stepTone } from "./states";

// tones colour the words that say where a run stands: the state's text colour
// where a person should look, and the secondary ink otherwise.
const tones: Partial<Record<RunOutcome, string>> = {
  failed: "text-(--status-stopped-fg)",
  denied: "text-(--status-stopped-fg)",
  timed_out: "text-(--status-stopped-fg)",
  interrupted: "text-(--status-stopped-fg)",
  waiting: "text-(--status-attention-fg)",
};

function EndingWords({ ending }: { ending: Ending }) {
  return <>{ending.words}{ending.step && <> <Code>{ending.step}</Code></>}</>;
}

// StepRow is one step of a run on its timeline: its state's icon, its name,
// the agent it runs and how long it took. It shows its output in the step
// panel when picked; a step of a job with no run yet is only listed.
function StepRow({ step, now, selected = false, onPick }: { step: StepView; now: number; selected?: boolean; onPick?: () => void }) {
  const { state, icon } = stepAndon(step.state);
  const agent = step.agents?.[0];
  const quiet = step.state === "pending" || step.state === "skipped";
  const row = <>
    <StatusIcon state={state} icon={icon} className="size-(--size-icon-sm)" />
    <span className="flex min-w-0 items-baseline gap-2">
      <span data-step-name className={cn("truncate font-mono", quiet ? "text-text-secondary" : "font-medium text-text-primary")}>{step.name}</span>
      {agent && <span data-step-agent title={agent.name} className="min-w-0 truncate text-xs text-text-tertiary">{agentSummary(agent)}</span>}
    </span>
    <span data-step-time className={cn("text-xs whitespace-nowrap tabular-nums", stepTone(step.state))}>{stepStatusText(step, now, true)}</span>
  </>;
  const grid = "grid h-(--size-row-compact) w-full grid-cols-[auto_minmax(0,1fr)_auto] items-center gap-2 rounded-element px-2 text-left text-sm max-sm:h-(--size-row-touch)";
  // A hairline joins each step's icon to the next, from the icon to the row's
  // edge, so the steps read as a timeline at either row height.
  return <li
    data-step={step.name}
    data-state={step.state}
    className={cn(
      "relative",
      "not-first:before:absolute not-first:before:top-0 not-first:before:left-[calc(var(--spacing-2)+var(--size-icon-sm)/2)] not-first:before:h-[calc(50%-var(--size-icon-sm)/2)] not-first:before:w-px not-first:before:bg-border-strong",
      "not-last:after:absolute not-last:after:bottom-0 not-last:after:left-[calc(var(--spacing-2)+var(--size-icon-sm)/2)] not-last:after:h-[calc(50%-var(--size-icon-sm)/2)] not-last:after:w-px not-last:after:bg-border-strong",
    )}
  >
    {onPick
      ? <button type="button" aria-current={selected || undefined} onClick={onPick} className={cn(grid, "hover:bg-background-hover aria-[current=true]:bg-background-hover aria-[current=true]:inset-ring aria-[current=true]:inset-ring-border-strong", focusRing)}>{row}</button>
      : <div className={grid}>{row}</div>}
  </li>;
}

// Replies are what people told a run, which it read when it started: why it
// started. A long one is cut short here; History has all of it.
function Replies({ entries, label }: { entries: HistoryEntry[]; label: string }) {
  return <ul data-replies aria-label={label} className="m-0 flex list-none flex-col gap-1 p-0">
    {entries.map(entry => <li key={String(entry.id)} className="flex min-w-0 items-start gap-2 text-xs">
      <span className="flex h-(--text-xs--line-height) shrink-0 items-center"><Reply aria-hidden="true" className="size-(--size-icon-sm) text-text-tertiary" /></span>
      <p className="line-clamp-3 min-w-0 text-pretty break-words">
        <span className="font-medium text-text-primary">{entry.author}</span> <span className="text-text-secondary">{entry.body}</span>
      </p>
    </li>)}
  </ul>;
}

// NextRun is the run that the replies a running or paused job has not read yet
// wait for. It starts once the run that is going ends, or its gate is approved.
export function NextRun({ replies, after }: { replies: HistoryEntry[]; after: string }) {
  return <section data-next-run aria-labelledby="next-run" className="flex min-w-0 flex-col gap-2 px-2">
    <header className="flex min-w-0 items-baseline justify-between gap-3">
      <h2 id="next-run" className="text-base font-medium text-text-secondary">Next run</h2>
      <span className="text-xs text-text-tertiary">{after}</span>
    </header>
    <Replies entries={replies} label="Replies the next run reads" />
  </section>;
}

// OpenRun is a run with its steps as a timeline: its name, where it stands and
// where it ran, what it spent, the replies it started with, and what it is
// doing now.
function OpenRun({ view, replies = [], selection, now, queued, loaded, onPick, onChanges }: {
  view: RunView;
  replies?: HistoryEntry[];
  selection: Selection | null;
  now: number;
  queued: string;
  loaded: boolean;
  onPick: (runId: string, step?: string) => void;
  onChanges: (runId: string) => void;
}) {
  const { run, steps, outcome } = view;
  const results = run.steps;
  const spent = runSpend(results);
  const context = runContext(results);
  const duration = runDuration(run, now);
  const current = outcome === "running" ? steps.find(step => step.state === "running") : undefined;
  const headingID = `run-${view.number}`;
  return <section data-run={view.number} data-outcome={outcome} aria-labelledby={headingID} className="flex min-w-0 flex-col gap-2">
    <header className="flex min-w-0 flex-col gap-1 px-2">
      <div className="flex min-w-0 items-baseline justify-between gap-3">
        <h2 id={headingID} className="text-base font-medium text-text-primary">{runLabel(view)}</h2>
        {duration && <span data-run-duration className="text-xs text-text-tertiary tabular-nums">{duration}</span>}
      </div>
      <p data-run-meta className="flex min-w-0 flex-wrap gap-x-3 gap-y-1 text-xs text-text-secondary">
        <span data-run-status className={tones[outcome]}><EndingWords ending={outcome === "queued" ? { words: queued } : runEnding(view)} /></span>
        {run.runner && <span>On {run.runner}</span>}
        {run.resumeFromStep && <span>Resumed from <Code>{run.resumeFromStep}</Code></span>}
        {view.mergeGate && run.headSha && <span>Judged <Code title={run.headSha}>{shortSha(run.headSha)}</Code></span>}
        {spent && <span className="tabular-nums" title={spendTitle(results.some(result => result.costUnknown))}>{spent}</span>}
        {context && <span data-run-context className="tabular-nums" title={contextTitle}>{context}</span>}
      </p>
      {replies.length > 0 && <Replies entries={replies} label={`Replies ${runLabel(view).toLowerCase()} started with`} />}
      {current && <p data-run-now aria-live="polite" className="flex min-w-0 items-center gap-2 text-xs">
        <Code className="shrink-0 font-medium">{current.name}</Code>
        <span className="min-w-0 truncate font-mono text-text-secondary">{latestAction(current.output) || "Working"}</span>
      </p>}
      {run.hasPatch && <p data-run-patch className="text-xs text-text-secondary">
        It couldn’t push its work. <button type="button" onClick={() => onChanges(run.id)} className={cn("rounded-inner text-text-primary underline underline-offset-2", focusRing)}>See its change</button>
      </p>}
    </header>
    {steps.length > 0
      ? <ol data-steps aria-label={`Steps of ${runLabel(view).toLowerCase()}`} className="m-0 flex list-none flex-col p-0">
        {steps.map(step => <StepRow key={step.name} step={step} now={now} selected={selection?.runId === run.id && selection.step === step.name} onPick={() => onPick(run.id, step.name)} />)}
      </ol>
      : <p data-run-note className="px-2 text-sm text-text-secondary">{noStepsNote(outcome, loaded)}</p>}
  </section>;
}

// RunLine is a run that is not open: one line that says how it ended, which
// opens it on the step to look at first.
function RunLine({ view, onOpen }: { view: RunView; onOpen: () => void }) {
  return <button
    type="button"
    data-run-line={view.number}
    data-outcome={view.outcome}
    aria-expanded={false}
    onClick={onOpen}
    className={cn("flex min-h-(--size-element-md) w-full min-w-0 flex-wrap items-center gap-x-2 gap-y-1 rounded-element border border-border-subtle px-2 py-1 text-left text-sm hover:bg-background-hover", focusRing)}
  >
    <StatusIcon state={runAndon(view.outcome)} className="size-(--size-icon-sm)" />
    <span className="font-medium text-text-primary">{runLabel(view)}</span>
    <span className={cn("ml-auto min-w-0 truncate text-xs", tones[view.outcome] ?? "text-text-secondary")}><EndingWords ending={runEnding(view)} /></span>
    <ChevronRight aria-hidden="true" className="size-(--size-icon-sm) shrink-0 text-text-tertiary" />
  </button>;
}

// RunList is every run of the job, newest first: the latest and the one whose
// step the panel shows open, each other run one line. A line gives way to its
// open run, so the keyboard moves on to the step it opens on. An open run shows
// the replies it read, and a queued run the replies it will read.
export function RunList({ entries, loaded, replies, ...props }: {
  entries: RunEntry[];
  replies: Map<string, HistoryEntry[]>;
  selection: Selection | null;
  now: number;
  queued: string;
  loaded: Record<string, unknown>;
  onPick: (runId: string, step?: string) => void;
  onChanges: (runId: string) => void;
}) {
  const list = useRef<HTMLOListElement>(null);
  const open = (view: RunView) => {
    props.onPick(view.run.id);
    requestAnimationFrame(() => list.current?.querySelector<HTMLElement>(`[data-run="${view.number}"] [aria-current="true"]`)?.focus({ preventScroll: true }));
  };
  return <ol ref={list} data-runs aria-label="Runs" className="m-0 flex list-none flex-col gap-4 p-0">
    {entries.map(({ view, open: shown }) => <li key={view.run.id}>
      {shown
        ? <OpenRun view={view} replies={replies.get(view.run.id) ?? (view.outcome === "queued" && !view.mergeGate ? replies.get("") : undefined)} loaded={view.run.id in loaded} {...props} />
        : <RunLine view={view} onOpen={() => open(view)} />}
    </li>)}
  </ol>;
}

// PlannedSteps is the pipeline a job with no run yet will run.
export function PlannedSteps({ steps, now }: { steps: StepView[]; now: number }) {
  if (!steps.length) return null;
  return <ol data-steps aria-label="Planned steps" className="m-0 flex list-none flex-col p-0">
    {steps.map(step => <StepRow key={step.name} step={step} now={now} />)}
  </ol>;
}
