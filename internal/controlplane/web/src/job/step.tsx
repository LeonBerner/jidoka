import React, { useEffect, useLayoutEffect, useRef, useState } from "react";
import { ChevronRight } from "lucide-react";
import { Code, CodeBlock } from "@/components/ui/code";
import { Disclosure } from "@/components/ui/disclosure";
import { Skeleton } from "@/components/ui/skeleton";
import { StatusIcon } from "@/components/ui/status-icon";
import { cn, focusRing } from "@/lib/utils";
import { gateDecisionNote, outputLimit, shortSha, spend, spendTitle, stepTime, type StepView, type WorkspaceRestore as Restore } from "../step-log";
import { stepAndon, stepStatusText, stepTone, stoppedStep } from "./states";

const followSlack = 24;

// StepLog is a step's output in the mono well. It follows new lines while the
// reader is at its end, so a live step streams and a failed one opens on its
// last lines; scrolling up stops the following until they scroll back down.
export function StepLog({ text, trimmed = false, label }: { text: string; trimmed?: boolean; label: string }) {
  const pane = useRef<HTMLPreElement>(null);
  const lines = useRef<HTMLSpanElement>(null);
  const following = useRef(true);
  // pinnedTop is where the log last pinned itself. Its own scroll event lands
  // a frame later, after a re-wrap may have grown the log again, so a scroll
  // that ends there is the log's doing and not the reader's.
  const pinnedTop = useRef<number | null>(null);
  const pin = () => {
    const node = pane.current;
    if (!node || !following.current) return;
    node.scrollTop = node.scrollHeight;
    pinnedTop.current = node.scrollTop;
  };
  useLayoutEffect(pin, [text]);
  // Lines re-wrap when the width changes or the mono face arrives, which grows
  // the log without new text; a log that follows stays at its end. The pane
  // stops growing at its cap, so the lines inside it are watched as well.
  useEffect(() => {
    const observer = typeof ResizeObserver === "function" ? new ResizeObserver(pin) : null;
    for (const node of [pane.current, lines.current]) if (node) observer?.observe(node);
    document.fonts?.ready.then(pin);
    document.fonts?.addEventListener?.("loadingdone", pin);
    return () => {
      observer?.disconnect();
      document.fonts?.removeEventListener?.("loadingdone", pin);
    };
  }, []);
  const scrolled = () => {
    const node = pane.current;
    if (!node) return;
    if (node.scrollTop === pinnedTop.current) return pin();
    following.current = node.scrollHeight - node.scrollTop - node.clientHeight < followSlack;
  };
  return <div className="flex min-w-0 flex-col gap-1 border-t border-border-subtle bg-background-sunken px-4 py-3">
    {trimmed && <p data-log-trimmed className="text-xs text-text-tertiary">Showing the last {Math.round(outputLimit / 1024)} kB of output</p>}
    <CodeBlock
      ref={pane}
      data-log
      tabIndex={0}
      aria-label={label}
      onScroll={scrolled}
      className={cn("max-h-96 rounded-none border-0 bg-transparent p-0 text-sm text-text-primary", focusRing)}
    >
      <span ref={lines} className="block">{text}</span>
    </CodeBlock>
  </div>;
}

// restoreWords says what a restore did: a resumed run brought its workspace
// back, or a merge gate run checked out the pull request's head.
function restoreWords({ head }: Restore, failed: boolean, running: boolean): string {
  if (head) return failed ? "Merge gate run could not check out" : running ? "Merge gate run checking out" : "Merge gate run checked out";
  return failed ? "Workspace restore failed" : running ? "Restoring workspace" : "Workspace restored";
}

// WorkspaceRestore tucks the checkout of a run that continued the attempt under
// the step it continued after: a resumed run's under the approved gate, a merge
// gate run's under the step before it. It stays closed unless the checkout
// itself failed.
export function WorkspaceRestore({ restore, now }: { restore: Restore; now: number }) {
  const failed = restore.state === "failed" || restore.state === "timed_out";
  const running = restore.state === "running";
  const [open, setOpen] = useState(failed);
  useEffect(() => { if (failed) setOpen(true); }, [failed]);
  const words = restoreWords(restore, failed, running);
  const head = shortSha(restore.head);
  const on = restore.runner ? ` on ${restore.runner}` : "";
  const label = `${words}${head ? ` ${head}` : ""}${on}`;
  const state = failed ? "stopped" : running ? "running" : "done";
  const duration = stepTime(restore, now);
  const line = <>
    <StatusIcon state={state} className="size-(--size-icon-sm)" />
    <span className={cn(failed ? "font-medium text-(--status-stopped-fg)" : "text-text-secondary")}>{words}{head && <> <Code title={restore.head}>{head}</Code></>}{on}</span>
    {restore.error && <span className="min-w-0 flex-1 truncate text-(--status-stopped-fg)">{restore.error}</span>}
    {duration && <span className="ml-auto text-xs text-text-tertiary tabular-nums">{duration}</span>}
  </>;

  if (!restore.output && !restore.error) {
    return <div data-restore data-state={restore.state} className="flex min-h-(--size-row-compact) items-center gap-2 border-t border-border-subtle px-4 pl-10 text-sm">{line}</div>;
  }
  return <Disclosure
    data-restore
    data-state={restore.state}
    open={open}
    onOpenChange={setOpen}
    className="border-t border-border-subtle"
    summaryClassName="rounded-none px-4 pl-10 hover:bg-background-hover focus-visible:-outline-offset-2"
    summary={line}
  >
    <StepLog text={restore.output || restore.error} label={label} />
  </Disclosure>;
}

function LogSkeleton() {
  return <div data-log-skeleton role="status" aria-busy="true" className="flex flex-col gap-2 border-t border-border-subtle bg-background-sunken px-4 py-3">
    <span className="sr-only">Loading step output</span>
    {["w-2/3", "w-5/6", "w-1/2"].map(width => <Skeleton key={width} className={cn("h-(--text-xs--line-height)", width)} />)}
  </div>;
}

// stepRow is the grid every step row shares, the skeleton's too: icon, name,
// a note, spend, time and the chevron. The note and spend leave a phone.
export const stepRow = "grid w-full grid-cols-[auto_minmax(0,max-content)_minmax(0,1fr)_auto_minmax(var(--spacing-12),auto)_auto] items-center gap-3 px-4 max-sm:grid-cols-[auto_minmax(0,1fr)_auto_auto]";

// Step is one step of an attempt: a row that opens its output. A step that
// stopped the attempt, or is running, opens on its own, so a failure shows its
// last lines without a click.
export function Step({ step, chosen, now, eventsLoaded = true }: { step: StepView; chosen: number; now: number; eventsLoaded?: boolean }) {
  const { state, icon } = stepAndon(step.state);
  const empty = !step.output && !step.error;
  const opensItself = stoppedStep(step.state) || step.state === "running";
  const [open, setOpen] = useState(opensItself);
  const item = useRef<HTMLLIElement>(null);
  useEffect(() => { if (opensItself) setOpen(true); }, [opensItself]);
  useEffect(() => {
    if (!chosen) return;
    setOpen(true);
    item.current?.scrollIntoView?.({ block: "nearest" });
  }, [chosen]);
  const note = step.error || gateDecisionNote(step);
  const loadingOutput = open && empty && !eventsLoaded && opensItself;
  return <li ref={item} data-step={step.name} data-state={step.state} className="border-b border-border-subtle last:border-b-0">
    <button
      type="button"
      aria-expanded={open}
      disabled={empty}
      onClick={() => setOpen(value => !value)}
      className={cn(stepRow, "h-(--size-row-compact) text-left text-sm max-sm:h-(--size-row-touch)", "enabled:hover:bg-background-hover disabled:cursor-default", focusRing, "focus-visible:-outline-offset-2")}
    >
      <StatusIcon state={state} icon={icon} className="size-(--size-icon-sm)" />
      <span data-step-name className={cn("truncate font-mono", step.state === "skipped" || step.state === "pending" ? "text-text-secondary" : "font-medium text-text-primary")}>{step.name}</span>
      <span data-step-note title={note || undefined} className={cn("truncate max-sm:hidden", step.error || step.state === "denied" ? "text-(--status-stopped-fg)" : "text-text-secondary")}>{note}</span>
      <span data-step-spend title={spendTitle(step.costUnknown)} className="text-right text-xs whitespace-nowrap text-text-secondary tabular-nums max-sm:hidden">{spend(step)}</span>
      <span data-step-time className={cn("text-right text-xs whitespace-nowrap tabular-nums", stepTone(step.state))}>{stepStatusText(step, now, false)}</span>
      <ChevronRight aria-hidden="true" className={cn("size-(--size-icon-sm) text-text-tertiary transition-transform duration-(--duration-fast) ease-standard", open && "rotate-90", empty && "invisible")} />
    </button>
    {open && !empty && <StepLog text={step.output || step.error} trimmed={step.trimmed} label={`Output of ${step.name}`} />}
    {loadingOutput && <LogSkeleton />}
    {step.restore && <WorkspaceRestore restore={step.restore} now={now} />}
  </li>;
}

const nameWidths = ["w-20", "w-24", "w-16", "w-24", "w-20"];

// StepsSkeleton holds the step list's place while its events load.
export function StepsSkeleton({ count = 3, standalone = true }: { count?: number; standalone?: boolean }) {
  const rows = Array.from({ length: count }, (_, index) => <div key={index} data-skeleton-step className={cn(stepRow, "h-(--size-row-compact) border-b border-border-subtle last:border-b-0")}>
    <Skeleton className="size-(--size-icon-sm)" />
    <Skeleton className={cn("h-(--text-xs--line-height)", nameWidths[index % nameWidths.length])} />
    <span className="max-sm:hidden" />
    <span className="max-sm:hidden" />
    <Skeleton className="h-(--text-xs--line-height) w-12 justify-self-end" />
    <Skeleton className="size-(--size-icon-sm)" />
  </div>);
  const frame = "overflow-hidden rounded-container border border-border-subtle bg-background-surface shadow-(--shadow-low)";
  if (!standalone) return <div aria-hidden="true" className={frame}>{rows}</div>;
  return <div data-steps-skeleton role="status" aria-busy="true" className={frame}>
    <span className="sr-only">Loading steps</span>
    <div aria-hidden="true">{rows}</div>
  </div>;
}
