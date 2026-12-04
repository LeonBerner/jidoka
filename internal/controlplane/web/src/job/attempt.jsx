import React, { useState } from "react";
import { Download } from "lucide-react";
import { Code } from "@/components/ui/code";
import { ErrorBanner } from "@/components/ui/error-banner";
import { TextLink } from "@/components/ui/text-link";
import { waitingForRunner } from "../agents.js";
import { useNow } from "../display.jsx";
import { executionDuration, latestAction, noStepsNote, pipeline, runSpend, spendTitle, stitchExecution } from "../step-log.js";
import { Pipeline } from "./pipeline.jsx";
import { Step, StepsSkeleton, WorkspaceRestore } from "./step.jsx";
import { useRunsEvents } from "./use-runs-events.js";

// When the merge gate holds a pull request for human review (needs_you), the
// merge step exited 0 by leaving the PR open rather than merging it. Marking
// that step as held avoids showing a misleading green check on merge while
// keeping auto-merging PRs waiting on CI (waiting_for_ci) unheld.
function markHeldMerge(list, held) {
  if (!held) return list;
  return list.map(step => step.name === "merge" && step.state === "succeeded" ? { ...step, state: "held" } : step);
}

// attemptStatus is the attempt's state and where it ran, in words.
function attemptStatus(status, runner, waitingFor, waitingForLabels) {
  if (status === "queued") return waitingForRunner(waitingFor, waitingForLabels);
  if (status === "denied") return "Denied";
  if (status === "timed_out") return "Timed out";
  if (status === "cancelled") return "Cancelled";
  const word = status.replaceAll("_", " ");
  return `${word[0].toUpperCase()}${word.slice(1)} on ${runner || "a runner"}`;
}

// Attempt is one run of the pipeline, gate pauses and all: its head, what it
// is doing now, the pipeline strip and the steps it ran.
export function Attempt({ runs, number, presetSteps, waitingFor, waitingForLabels = [], held = false, ticket = null, entries = [], isLatest = false, nextExecutionStartedAt = "", onSignedOut }) {
  const { eventsByRun, error, loaded } = useRunsEvents(runs, onSignedOut);
  const stitched = stitchExecution(runs, eventsByRun, { ticket, entries, isLatest, nextExecutionStartedAt });
  const list = markHeldMerge(stitched.list, held);
  const firstRun = runs[0];
  const lastRun = runs[runs.length - 1];
  const now = useNow(stitched.status === "running");
  const current = stitched.status === "running" ? list.find(step => step.state === "running") : null;
  const action = current ? latestAction(current.output) : "";
  const nodes = presetSteps ? markHeldMerge(pipeline(presetSteps, list, stitched.status), held) : [];
  const stages = runs.flatMap(run => run.stages || []);
  const duration = executionDuration(runs, now);
  const spent = runSpend(stages);
  const patchRun = [...runs].reverse().find(run => run.patch);
  // chosen counts each choice, so choosing the same step twice still opens it.
  const [chosen, setChosen] = useState({ name: "", times: 0 });
  const choose = name => setChosen(previous => ({ name, times: previous.times + 1 }));
  const headingID = `attempt-${number}`;
  const nowStep = current?.name || (stitched.activeRestore ? "restore" : "");
  const nowText = current ? action || "Working" : "Restoring workspace";

  return <section data-attempt={number} aria-labelledby={headingID} className="flex min-w-0 flex-col gap-3">
    <header className="flex min-w-0 flex-wrap items-baseline gap-x-4 gap-y-1">
      <h2 id={headingID} className="text-md font-semibold text-balance text-text-primary">Attempt {number}</h2>
      <span data-attempt-status className="text-sm text-text-secondary">{attemptStatus(stitched.status, lastRun.runner, waitingFor, waitingForLabels)}</span>
      {firstRun.resume_from_step && <span className="text-sm text-text-secondary">Resumed from <Code>{firstRun.resume_from_step}</Code></span>}
      {duration && <span className="text-sm text-text-secondary tabular-nums">{duration}</span>}
      {spent && <span className="text-sm text-text-secondary tabular-nums" title={spendTitle(stages.some(stage => stage.cost_unknown))}>{spent}</span>}
    </header>
    {patchRun && <p data-attempt-patch className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 text-sm text-text-secondary">
      <TextLink href={`/api/v1/runs/${encodeURIComponent(patchRun.id)}/patch`} download><Download aria-hidden="true" />Download the change as a patch</TextLink>
      <span>This attempt couldn’t push its work. Apply it with <Code>git am</Code>.</span>
    </p>}
    {nowStep && <p data-attempt-now aria-live="polite" className="flex min-w-0 items-center gap-2 text-sm">
      <Code className="shrink-0 font-medium">{nowStep}</Code>
      <span className="min-w-0 truncate font-mono text-text-secondary">{nowText}</span>
    </p>}
    {error && <ErrorBanner message={error} />}
    {nodes.length > 0 && <Pipeline nodes={nodes} onChoose={choose} now={now} />}
    {stitched.orphanRestores?.length > 0 && <div className="overflow-hidden rounded-container border border-border-subtle bg-background-surface [&>*:first-child]:border-t-0">
      {stitched.orphanRestores.map(restore => <WorkspaceRestore key={restore.run_id} restore={restore} now={now} />)}
    </div>}
    {list.length > 0
      ? <ol data-steps aria-label={`Steps of attempt ${number}`} className="m-0 overflow-hidden rounded-container border border-border-subtle bg-background-surface p-0 shadow-(--shadow-low)">
        {list.map(step => <Step key={step.name} step={step} chosen={chosen.name === step.name ? chosen.times : 0} now={now} eventsLoaded={loaded} />)}
      </ol>
      : (!loaded && stitched.status !== "queued")
        ? (!error && <StepsSkeleton count={Math.max(2, Math.min(presetSteps?.length || 3, 5))} />)
        : <p data-attempt-note className="text-sm text-text-secondary">{noStepsNote(stitched.status, loaded)}</p>}
  </section>;
}
