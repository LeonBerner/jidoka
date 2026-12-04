import React, { Fragment, useCallback, useEffect, useRef, useState } from "react";
import { EmptyState } from "@/components/ui/empty-state";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Notice } from "@/components/ui/notice";
import { api, SignedOutError } from "../api.js";
import { harnessList, labelList } from "../agents.js";
import { failureReason, isFinished, jobState, stateLabels } from "../jobs.js";
import { groupExecutions, pipeline, pollEvents } from "../step-log.js";
import { CancelJob, DeleteJob, RunAgain } from "./actions.jsx";
import { Attempt } from "./attempt.jsx";
import { ChainedPipelines } from "./chained.jsx";
import { JobFacts } from "./facts.jsx";
import { GatePanel } from "./gate-panel.jsx";
import { BackToJobs, JobHeader } from "./header.jsx";
import { History } from "./history.jsx";
import { MergeGatePanel } from "./merge-gate.jsx";
import { FailurePanel, Prompt, ResultPanel } from "./outcome.jsx";
import { Pipeline } from "./pipeline.jsx";
import { JobSkeleton } from "./skeleton.jsx";
import { pollMillis } from "./use-runs-events.js";

export { formatCountdown } from "./gate-panel.jsx";

// resumableStep returns the failed step name when a failed job's latest run
// failed past checkout and persisted a workspace checkpoint.
export function resumableStep(state, latestRun, presetSteps = []) {
  if (state !== "failed" || !latestRun || !latestRun.checkpoint) return "";
  const stages = latestRun.stages || [];
  const step = latestRun.failed_step || stages.find(stage => stage.state === "failed" || stage.state === "timed_out")?.name || "";
  if (!step || step === "checkout") return "";
  const ordered = presetSteps.length
    ? presetSteps.map(entry => typeof entry === "string" ? entry : entry.name)
    : stages.map(stage => stage.name);
  if (ordered.length > 0) {
    const index = ordered.indexOf(step);
    const checkoutIndex = ordered.indexOf("checkout");
    if (index <= 0) return "";
    if (checkoutIndex >= 0 && index <= checkoutIndex) return "";
  }
  return step;
}

// waitingWarning says why a queued job cannot start: no online runner has the
// harness its agents run, or the labels it targets.
function waitingWarning(waitingFor, waitingForLabels) {
  if (waitingFor.length && waitingForLabels.length) return `No online runner has ${harnessList(waitingFor)} and ${labelList(waitingForLabels)}, which this job requires, so it cannot start. Configure a runner with them and restart the runner.`;
  if (waitingFor.length) return `No online runner has ${harnessList(waitingFor)}, which this job’s agents run, so it cannot start. Install ${waitingFor.length === 1 ? "it" : "them"} on a runner and restart the runner.`;
  if (waitingForLabels.length) return `No online runner has ${labelList(waitingForLabels)}, which this job targets, so it cannot start. Add ${waitingForLabels.length === 1 ? "it" : "them"} to a runner in runner.yaml and restart the runner.`;
  return "";
}

// Frame is the page's column, the same around every state of it.
function Frame({ children }) {
  return <div data-job-page className="flex min-w-0 flex-col gap-6 px-4 pt-6 pb-12 md:px-8">
    <BackToJobs />
    {children}
  </div>;
}

// JobView is one job: its title and actions, the facts about it, the gate it
// waits at or why it failed, then each attempt, newest first, the jobs it
// chained, and its history.
export function JobView({ detail, role = "admin", error = "", onRetry, retrying = false, onChange, onSignedOut }) {
  const canRun = role !== "viewer";
  const isAdmin = role === "admin";
  const { ticket, entries = [], runs = [], figures = null, steps: presetSteps = [], waiting_for: waitingFor = [], waiting_for_labels: waitingForLabels = [], runs_on: detailRunsOn = [], parent_id: detailParentID = "", children = [] } = detail;
  const parentID = ticket.parent_ticket_id || detailParentID || "";
  const runsOn = detailRunsOn.length ? detailRunsOn : (ticket.runs_on || []);
  const state = jobState(ticket, runs.some(run => run.status === "running"));
  const finished = isFinished(state);
  const canCancel = !finished || state === "needs_you";
  const prompt = entries.find(entry => entry.kind === "request")?.body || "";
  const result = [...runs].reverse().find(run => run.report?.summary)?.report.summary || "";
  const failure = state === "failed" ? failureReason(entries) : "";
  const grouped = groupExecutions(runs);
  const executions = grouped
    .map((group, index) => ({ ...group, nextExecutionStartedAt: grouped[index + 1]?.runs[0]?.started_at || "" }))
    .reverse();
  const retryStep = resumableStep(state, runs[runs.length - 1], presetSteps);
  const warning = waitingWarning(waitingFor, waitingForLabels);

  return <Frame>
    {error && <ErrorBanner message={error} onRetry={onRetry} retrying={retrying} />}
    <JobHeader ticket={ticket} state={state}>
      {canRun && finished && <RunAgain ticketID={ticket.id} fromStep={retryStep} onDone={onChange} onSignedOut={onSignedOut} />}
      {canRun && canCancel && <CancelJob ticketID={ticket.id} onDone={onChange} onSignedOut={onSignedOut} />}
      {isAdmin && finished && <DeleteJob ticketID={ticket.id} onSignedOut={onSignedOut} />}
    </JobHeader>
    {state === "waiting" && <GatePanel key={`${ticket.id}:${ticket.gate?.step || ""}`} ticket={ticket} canRun={canRun} onDone={onChange} onSignedOut={onSignedOut} />}
    {failure && <FailurePanel reason={failure} />}
    <JobFacts ticket={ticket} state={state} parentID={parentID} runsOn={runsOn} runs={runs} figures={figures} />
    {warning && <Notice state="attention">{warning}</Notice>}
    <MergeGatePanel ticket={ticket} />
    {result && !failure && finished && <ResultPanel result={result} />}
    {prompt && <Prompt text={prompt} />}
    {executions.length ? executions.map(({ runs: execRuns, number, nextExecutionStartedAt }, index) => <Fragment key={execRuns[0].id}>
      <Attempt
        runs={execRuns}
        number={number}
        presetSteps={index === 0 ? presetSteps : null}
        waitingFor={index === 0 ? waitingFor : []}
        waitingForLabels={index === 0 ? waitingForLabels : []}
        held={index === 0 && state === "needs_you"}
        ticket={ticket}
        entries={entries}
        isLatest={index === 0}
        nextExecutionStartedAt={nextExecutionStartedAt}
        onSignedOut={onSignedOut}
      />
      {index === 0 && <ChainedPipelines children={children} parentTitle={ticket.title} />}
    </Fragment>) : <>
      <EmptyState title="No attempt yet">
        <p>Waiting for a runner. The first attempt shows here once a runner takes the job.</p>
      </EmptyState>
      {presetSteps.length > 0 && <Pipeline nodes={pipeline(presetSteps, [], "")} ariaLabel="Planned pipeline" />}
      <ChainedPipelines children={children} parentTitle={ticket.title} />
    </>}
    <History entries={entries} />
  </Frame>;
}

// pollJob says whether a job can still change on its own, so JobPage should
// keep polling its detail. A job in done, failed or cancelled with no active
// run and no open or shipping pull request has reached a terminal state.
export function pollJob(detail) {
  if (!detail?.ticket) return true;
  const { ticket, runs = [], children = [] } = detail;
  if (!["done", "failed", "cancelled"].includes(ticket.state)) return true;
  if (runs.some(run => pollEvents(run))) return true;
  if (ticket.pr_state === "open" || Boolean(ticket.shipping)) return true;
  if (children.some(child => !isFinished(stateLabels[child.state] ? child.state : jobState(child)))) return true;
  return false;
}

// JobPage loads one job and polls it while it can still change. The app keys
// it by job, so a reply for a job someone has left never shows under another.
export function JobPage({ jobID, role = "admin", onSignedOut }) {
  const [detail, setDetail] = useState(null);
  const [error, setError] = useState("");
  const [retrying, setRetrying] = useState(false);
  const loop = useRef(null);

  useEffect(() => {
    let stopped = false;
    let timer;
    let requestID = 0;
    let controller;

    const load = async () => {
      window.clearTimeout(timer);
      timer = undefined;
      controller?.abort();
      const currentController = new AbortController();
      controller = currentController;
      const currentID = ++requestID;
      let keepPolling = false;
      try {
        const next = await api(`/api/v1/tickets/${encodeURIComponent(jobID)}`, { signal: currentController.signal });
        if (stopped || currentID !== requestID) return;
        setDetail(next);
        setError("");
        keepPolling = pollJob(next);
      } catch (failure) {
        if (stopped || currentID !== requestID || failure?.name === "AbortError") return;
        if (failure instanceof SignedOutError) {
          onSignedOut?.();
          return;
        }
        setError(failure.message);
        keepPolling = true;
      }
      if (!stopped && currentID === requestID && keepPolling) {
        timer = window.setTimeout(load, pollMillis);
      }
    };

    loop.current = load;
    load();
    return () => {
      stopped = true;
      loop.current = null;
      window.clearTimeout(timer);
      controller?.abort();
    };
  }, [jobID, onSignedOut]);

  const refresh = useCallback(() => loop.current?.(), []);
  const retry = useCallback(async () => {
    if (!loop.current) return;
    setRetrying(true);
    try {
      await loop.current();
    } finally {
      setRetrying(false);
    }
  }, []);
  if (!detail) return <Frame>
    {error ? <ErrorBanner message={error} onRetry={retry} retrying={retrying} /> : <JobSkeleton />}
  </Frame>;
  return <JobView detail={detail} role={role} error={error} onRetry={retry} retrying={retrying} onChange={refresh} onSignedOut={onSignedOut} />;
}
