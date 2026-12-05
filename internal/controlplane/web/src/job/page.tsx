import React, { Fragment, useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { EmptyState } from "@/components/ui/empty-state";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Notice } from "@/components/ui/notice";
import { HistoryKind, JobState, PullRequestState, StepState, type GetJobResponse, type PipelineStep, type Run } from "@/gen/jidoka/v1/jobs_pb";
import { UserRole } from "@/gen/jidoka/v1/identity_pb";
import { harnessList, labelList } from "../agents.js";
import { describeError, jobs, SignedOutError } from "../client";
import { childState, failureReason, isFinished, jobState, type JobStateName } from "../jobs";
import { groupExecutions, pipeline, pollEvents } from "../step-log";
import { CancelJob, DeleteJob, RunAgain } from "./actions";
import { Attempt } from "./attempt";
import { ChainedPipelines } from "./chained";
import { JobFacts } from "./facts";
import { GatePanel } from "./gate-panel";
import { BackToJobs, JobHeader } from "./header";
import { History } from "./history";
import { MergeGatePanel } from "./merge-gate";
import { FailurePanel, Prompt, ResultPanel } from "./outcome";
import { Pipeline } from "./pipeline";
import { JobSkeleton } from "./skeleton";
import { isAbort, pollMillis } from "./use-runs-events";

export { formatCountdown } from "./gate-panel";

// resumableStep returns the failed step name when a failed job's latest run
// failed past checkout and persisted a workspace checkpoint.
export function resumableStep(state: JobStateName, latestRun: Run | undefined, pipelineSteps: PipelineStep[] = []): string {
  if (state !== "failed" || !latestRun || !latestRun.hasCheckpoint) return "";
  const step = latestRun.failedStep || latestRun.steps.find(result => result.state === StepState.FAILED || result.state === StepState.TIMED_OUT)?.name || "";
  if (!step || step === "checkout") return "";
  const ordered = (pipelineSteps.length ? pipelineSteps : latestRun.steps).map(entry => entry.name);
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
function waitingWarning(waitingFor: string[], waitingForLabels: string[]): string {
  if (waitingFor.length && waitingForLabels.length) return `No online runner has ${harnessList(waitingFor)} and ${labelList(waitingForLabels)}, which this job requires, so it cannot start. Configure a runner with them and restart the runner.`;
  if (waitingFor.length) return `No online runner has ${harnessList(waitingFor)}, which this job’s agents run, so it cannot start. Install ${waitingFor.length === 1 ? "it" : "them"} on a runner and restart the runner.`;
  if (waitingForLabels.length) return `No online runner has ${labelList(waitingForLabels)}, which this job targets, so it cannot start. Add ${waitingForLabels.length === 1 ? "it" : "them"} to a runner in runner.yaml and restart the runner.`;
  return "";
}

// Frame is the page's column, the same around every state of it.
function Frame({ children }: { children: ReactNode }) {
  return <div data-job-page className="flex min-w-0 flex-col gap-6 px-4 pt-6 pb-12 md:px-8">
    <BackToJobs />
    {children}
  </div>;
}

type JobViewProps = {
  detail: GetJobResponse;
  role?: UserRole;
  error?: string;
  onRetry?: () => Promise<void> | void;
  retrying?: boolean;
  onChange?: () => Promise<void> | void;
  onSignedOut?: () => void;
};

// JobView is one job: its title and actions, the facts about it, the gate it
// waits at or why it failed, then each attempt, newest first, the jobs it
// chained, and its history.
export function JobView({ detail, role = UserRole.ADMIN, error = "", onRetry, retrying = false, onChange, onSignedOut }: JobViewProps) {
  const { job, history, runs, figures, steps: pipelineSteps, waitingForHarnesses: waitingFor, waitingForLabels, children } = detail;
  if (!job) return <Frame><ErrorBanner message="The control plane sent no job." /></Frame>;
  const canRun = role !== UserRole.VIEWER;
  const isAdmin = role === UserRole.ADMIN;
  const state = jobState(job);
  const finished = isFinished(state);
  const canCancel = !finished || state === "needs_you";
  const prompt = history.find(entry => entry.kind === HistoryKind.REQUEST)?.body || "";
  const result = [...runs].reverse().map(run => run.report?.summary ?? "").find(Boolean) ?? "";
  const failure = state === "failed" ? failureReason(history) : "";
  const grouped = groupExecutions(runs);
  const executions = grouped
    .map((group, index) => ({ ...group, nextExecutionStartedAt: grouped[index + 1]?.runs[0]?.startedAt }))
    .reverse();
  const retryStep = resumableStep(state, runs[runs.length - 1], pipelineSteps);
  const warning = waitingWarning(waitingFor, waitingForLabels);

  return <Frame>
    {error && <ErrorBanner message={error} onRetry={onRetry} retrying={retrying} />}
    <JobHeader job={job} state={state}>
      {canRun && finished && <RunAgain jobId={job.id} fromStep={retryStep} onDone={onChange} onSignedOut={onSignedOut} />}
      {canRun && canCancel && <CancelJob jobId={job.id} onDone={onChange} onSignedOut={onSignedOut} />}
      {isAdmin && finished && <DeleteJob jobId={job.id} onSignedOut={onSignedOut} />}
    </JobHeader>
    {state === "waiting" && <GatePanel key={`${job.id}:${job.gate?.step ?? ""}`} job={job} canRun={canRun} onDone={onChange} onSignedOut={onSignedOut} />}
    {failure && <FailurePanel reason={failure} />}
    <JobFacts job={job} state={state} parentId={job.parentId} runsOn={job.runsOn} runs={runs} figures={figures} />
    {warning && <Notice state="attention">{warning}</Notice>}
    <MergeGatePanel job={job} />
    {result && !failure && finished && <ResultPanel result={result} />}
    {prompt && <Prompt text={prompt} />}
    {executions.length ? executions.map(({ runs: execRuns, number, nextExecutionStartedAt }, index) => <Fragment key={execRuns[0].id}>
      <Attempt
        runs={execRuns}
        number={number}
        pipelineSteps={index === 0 ? pipelineSteps : null}
        waitingFor={index === 0 ? waitingFor : []}
        waitingForLabels={index === 0 ? waitingForLabels : []}
        held={index === 0 && state === "needs_you"}
        job={job}
        history={history}
        isLatest={index === 0}
        nextExecutionStartedAt={nextExecutionStartedAt}
        onSignedOut={onSignedOut}
      />
      {index === 0 && <ChainedPipelines children={children} parentTitle={job.title} />}
    </Fragment>) : <>
      <EmptyState title="No attempt yet">
        <p>Waiting for a runner. The first attempt shows here once a runner takes the job.</p>
      </EmptyState>
      {pipelineSteps.length > 0 && <Pipeline nodes={pipeline(pipelineSteps, [], "")} ariaLabel="Planned pipeline" />}
      <ChainedPipelines children={children} parentTitle={job.title} />
    </>}
    <History entries={history} />
  </Frame>;
}

// pollJob says whether a job can still change on its own, so JobPage should
// keep polling its detail. A job in done, failed or cancelled with no active
// run and no pull request that is open or waiting for checks has reached a
// terminal state.
export function pollJob(detail: GetJobResponse | null | undefined): boolean {
  if (!detail?.job) return true;
  const { job, runs, children } = detail;
  if (job.state !== JobState.DONE && job.state !== JobState.FAILED && job.state !== JobState.CANCELLED) return true;
  if (runs.some(pollEvents)) return true;
  if (job.pullRequest?.state === PullRequestState.OPEN || job.pullRequest?.waitsForChecks) return true;
  return children.some(child => !isFinished(childState(child)));
}

// JobPage loads one job and polls it while it can still change. The app keys
// it by job, so a reply for a job someone has left never shows under another.
export function JobPage({ jobID, role = UserRole.ADMIN, onSignedOut }: { jobID: string; role?: UserRole; onSignedOut?: () => void }) {
  const [detail, setDetail] = useState<GetJobResponse | null>(null);
  const [error, setError] = useState("");
  const [retrying, setRetrying] = useState(false);
  const loop = useRef<(() => Promise<void>) | null>(null);

  useEffect(() => {
    let stopped = false;
    let timer: number | undefined;
    let requestId = 0;
    let controller: AbortController | undefined;

    const load = async () => {
      window.clearTimeout(timer);
      timer = undefined;
      controller?.abort();
      const currentController = new AbortController();
      controller = currentController;
      const currentId = ++requestId;
      let keepPolling = false;
      try {
        const next = await jobs.getJob({ jobId: jobID }, { signal: currentController.signal });
        if (stopped || currentId !== requestId) return;
        setDetail(next);
        setError("");
        keepPolling = pollJob(next);
      } catch (failure) {
        if (stopped || currentId !== requestId || isAbort(failure)) return;
        if (failure instanceof SignedOutError) {
          onSignedOut?.();
          return;
        }
        setError(describeError(failure));
        keepPolling = true;
      }
      if (!stopped && currentId === requestId && keepPolling) {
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
