import React, { useState } from "react";
import { Code } from "@/components/ui/code";
import { ErrorBanner } from "@/components/ui/error-banner";
import type { Timestamp } from "@bufbuild/protobuf/wkt";
import type { HistoryEntry, Job, PipelineStep, Run } from "@/gen/jidoka/v1/jobs_pb";
import type { Isolation } from "@/gen/jidoka/v1/runners_pb";
import { waitingForRunner } from "../agents";
import { useNow } from "../display";
import { waitingForPlace } from "../jobs";
import { contextTitle } from "../dashboard";
import { executionDuration, latestAction, noStepsNote, pipeline, runContext, runSpend, shortSha, spendTitle, stitchExecution, type AttemptStatus, type StepView } from "../step-log";
import { PatchDownload } from "./patch-download";
import { Pipeline } from "./pipeline";
import { Step, StepsSkeleton, WorkspaceRestore } from "./step";
import { useRunsEvents } from "./use-runs-events";

// When the merge gate holds a pull request for human review (needs_you), the
// merge step exited 0 by leaving the PR open rather than merging it. Marking
// that step as held avoids showing a misleading green check on merge while
// keeping auto-merging PRs waiting on CI (waiting_for_ci) unheld.
function markHeldMerge<T extends StepView>(list: T[], held: boolean): T[] {
  if (!held) return list;
  return list.map(step => step.name === "merge" && step.state === "succeeded" ? { ...step, state: "held" } : step);
}

// attemptStatus is the attempt's state and where it ran, in words. queued says
// what a queued attempt waits for.
function attemptStatus(status: AttemptStatus, runner: string, queued: string): string {
  if (status === "queued") return queued;
  if (status === "denied") return "Denied";
  if (status === "timed_out") return "Timed out";
  if (status === "cancelled") return "Cancelled";
  const word = status.replaceAll("_", " ");
  return `${word[0].toUpperCase()}${word.slice(1)} on ${runner || "a runner"}`;
}

// Attempt is one run of the pipeline, gate pauses and all: its head, what it
// is doing now, the pipeline strip and the steps it ran.
export function Attempt({ runs, number, pipelineSteps, waitingFor, waitingForLabels = [], waitingForIsolation, held = false, job, history = [], isLatest = false, nextExecutionStartedAt }: {
  runs: Run[];
  number: number;
  // The steps the job's pipeline plans, for the latest attempt, which draws the pipeline.
  pipelineSteps: PipelineStep[] | null;
  waitingFor: string[];
  waitingForLabels?: string[];
  waitingForIsolation?: Isolation;
  held?: boolean;
  job: Job;
  history?: HistoryEntry[];
  isLatest?: boolean;
  nextExecutionStartedAt?: Timestamp;
}) {
  const { eventsByRun, error, loaded, retry } = useRunsEvents(runs);
  const stitched = stitchExecution(runs, eventsByRun, { job, history, isLatest, nextExecutionStartedAt });
  const list = markHeldMerge(stitched.list, held);
  const firstRun = runs[0];
  const lastRun = runs[runs.length - 1];
  const now = useNow(stitched.status === "running");
  const current = stitched.status === "running" ? list.find(step => step.state === "running") : null;
  const action = current ? latestAction(current.output) : "";
  const nodes = pipelineSteps ? markHeldMerge(pipeline(pipelineSteps, list, stitched.status), held) : [];
  const results = runs.flatMap(run => run.steps);
  const duration = executionDuration(runs, now);
  const spent = runSpend(results);
  const context = runContext(results);
  const patchRun = [...runs].reverse().find(run => run.hasPatch);
  // chosen counts each choice, so choosing the same step twice still opens it.
  const [chosen, setChosen] = useState({ name: "", times: 0 });
  const choose = (name: string) => setChosen(previous => ({ name, times: previous.times + 1 }));
  const headingID = `attempt-${number}`;
  const restoring = stitched.activeRestore;
  const nowStep = current?.name || (restoring?.head ? "checkout" : restoring ? "restore" : "");
  const nowText = current ? action || "Working" : restoring?.head ? `Checking out ${shortSha(restoring.head)}` : "Restoring workspace";
  const queued = job.waitingForProjectCap ? waitingForPlace(job) : waitingForRunner(waitingFor, waitingForLabels, waitingForIsolation);

  return <section data-attempt={number} aria-labelledby={headingID} className="flex min-w-0 flex-col gap-3">
    <header className="flex min-w-0 flex-wrap items-baseline gap-x-4 gap-y-1">
      <h2 id={headingID} className="text-md font-medium text-balance text-text-primary">Attempt {number}</h2>
      <span data-attempt-status className="text-sm text-text-secondary">{attemptStatus(stitched.status, lastRun.runner, queued)}</span>
      {firstRun.resumeFromStep && <span className="text-sm text-text-secondary">Resumed from <Code>{firstRun.resumeFromStep}</Code></span>}
      {duration && <span className="text-sm text-text-secondary tabular-nums">{duration}</span>}
      {spent && <span className="text-sm text-text-secondary tabular-nums" title={spendTitle(results.some(result => result.costUnknown))}>{spent}</span>}
      {context && <span data-attempt-context className="text-sm text-text-secondary tabular-nums" title={contextTitle}>{context}</span>}
    </header>
    {patchRun && <p data-attempt-patch className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 text-sm text-text-secondary">
      <PatchDownload runId={patchRun.id} />
      <span>This attempt couldn’t push its work. Apply it with <Code>git am</Code>.</span>
    </p>}
    {nowStep && <p data-attempt-now aria-live="polite" className="flex min-w-0 items-center gap-2 text-sm">
      <Code className="shrink-0 font-medium">{nowStep}</Code>
      <span className="min-w-0 truncate font-mono text-text-secondary">{nowText}</span>
    </p>}
    {error && <ErrorBanner message={error} onRetry={retry} />}
    {nodes.length > 0 && <Pipeline nodes={nodes} onChoose={choose} now={now} />}
    {stitched.orphanRestores?.length > 0 && <div className="overflow-hidden rounded-container border border-border-subtle bg-background-surface [&>*:first-child]:border-t-0">
      {stitched.orphanRestores.map(restore => <WorkspaceRestore key={restore.runId} restore={restore} now={now} />)}
    </div>}
    {list.length > 0
      ? <ol data-steps aria-label={`Steps of attempt ${number}`} className="m-0 overflow-hidden rounded-container border border-border-subtle bg-background-surface p-0 shadow-(--shadow-low)">
        {list.map(step => <Step key={step.name} step={step} chosen={chosen.name === step.name ? chosen.times : 0} now={now} eventsLoaded={loaded} />)}
      </ol>
      : (!loaded && stitched.status !== "queued")
        ? (!error && <StepsSkeleton count={Math.max(2, Math.min(pipelineSteps?.length || 3, 5))} />)
        : <p data-attempt-note className="text-sm text-text-secondary">{noStepsNote(stitched.status, loaded)}</p>}
  </section>;
}
