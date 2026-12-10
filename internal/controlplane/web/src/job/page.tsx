import React, { Fragment, type ReactNode } from "react";
import { useQuery } from "@connectrpc/connect-query";
import { EmptyState } from "@/components/ui/empty-state";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Notice } from "@/components/ui/notice";
import { HistoryKind, JobService, StepState, type GetJobResponse, type PipelineStep, type Run } from "@/gen/jidoka/v1/jobs_pb";
import { UserRole } from "@/gen/jidoka/v1/identity_pb";
import type { Isolation } from "@/gen/jidoka/v1/runners_pb";
import { harnessList, isolationNeed, labelList, runnerNeeds } from "../agents";
import { useLiveJob } from "../live";
import { errorText, useRetry } from "../query";
import { failureReason, isFinished, jobState, waitingForPlace, type JobStateName } from "../jobs";
import { groupExecutions, pipeline } from "../step-log";
import { CancelJob, DeleteJob, RunAgain } from "./actions";
import { Attempt } from "./attempt";
import { ChainedPipelines } from "./chained";
import { Deliveries } from "./deliveries";
import { JobFacts } from "./facts";
import { GatePanel } from "./gate-panel";
import { BackToJobs, JobHeader } from "./header";
import { History } from "./history";
import { MergeGatePanel } from "./merge-gate";
import { FailurePanel, Prompt, ResultPanel } from "./outcome";
import { Pipeline } from "./pipeline";
import { JobSkeleton } from "./skeleton";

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
// harness its agents run, the labels it targets or the isolation its pipeline
// needs.
function waitingWarning(waitingFor: string[], waitingForLabels: string[], waitingForIsolation: Isolation): string {
  const isolation = isolationNeed(waitingForIsolation);
  if ([waitingFor.length, waitingForLabels.length, isolation].filter(Boolean).length > 1) return `No online runner has ${runnerNeeds(waitingFor, waitingForLabels, waitingForIsolation)}, which this job requires, so it cannot start. Configure a runner with them and restart the runner.`;
  if (waitingFor.length) return `No online runner has ${harnessList(waitingFor)}, which this job’s agents run, so it cannot start. Install ${waitingFor.length === 1 ? "it" : "them"} on a runner and restart the runner.`;
  if (waitingForLabels.length) return `No online runner has ${labelList(waitingForLabels)}, which this job targets, so it cannot start. Add ${waitingForLabels.length === 1 ? "it" : "them"} to a runner in runner.yaml and restart the runner.`;
  if (isolation) return `No online runner gives ${isolation}, which this job’s pipeline needs, so it cannot start. Connect a runner that gives it, or lower the pipeline’s isolation.`;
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
};

// JobView is one job: its title and actions, the facts about it, the gate it
// waits at or why it failed, then each attempt, newest first, the jobs it
// chained, and its history. What it does to the job, such as cancelling it, is
// read back by the page that loaded it, through the cache.
export function JobView({ detail, role = UserRole.ADMIN, error = "", onRetry, retrying = false }: JobViewProps) {
  const { job, history, runs, figures, steps: pipelineSteps, waitingForHarnesses: waitingFor, waitingForLabels, waitingForIsolation, children, deliveries } = detail;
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
  const warning = waitingWarning(waitingFor, waitingForLabels, waitingForIsolation);

  return <Frame>
    {error && <ErrorBanner message={error} onRetry={onRetry} retrying={retrying} />}
    <JobHeader job={job} state={state}>
      {canRun && finished && <RunAgain jobId={job.id} fromStep={retryStep} />}
      {canRun && canCancel && <CancelJob jobId={job.id} />}
      {isAdmin && finished && <DeleteJob jobId={job.id} />}
    </JobHeader>
    {state === "waiting" && <GatePanel key={`${job.id}:${job.gate?.step ?? ""}`} job={job} canRun={canRun} />}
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
        waitingForIsolation={index === 0 ? waitingForIsolation : undefined}
        held={index === 0 && state === "needs_you"}
        job={job}
        history={history}
        isLatest={index === 0}
        nextExecutionStartedAt={nextExecutionStartedAt}
      />
      {index === 0 && <ChainedPipelines children={children} parentTitle={job.title} />}
    </Fragment>) : <>
      <EmptyState title="No attempt yet">
        <p>{job.waitingForProjectCap ? waitingForPlace(job) : "Waiting for a runner"}. The first attempt shows here once a runner takes the job.</p>
      </EmptyState>
      {pipelineSteps.length > 0 && <Pipeline nodes={pipeline(pipelineSteps, [], "")} ariaLabel="Planned pipeline" />}
      <ChainedPipelines children={children} parentTitle={job.title} />
    </>}
    <Deliveries deliveries={deliveries} />
    <History entries={history} />
  </Frame>;
}

// JobPage loads one job and keeps it current from the job's stream. The job is
// cached under its ID, so a reply for a job someone has left never shows under
// another, going back to one shows what it last said at once, and anything
// that changes the job, here or on another screen, asks for it again.
export function JobPage({ jobID, role = UserRole.ADMIN }: { jobID: string; role?: UserRole }) {
  useLiveJob(jobID);
  const answer = useQuery(JobService.method.getJob, { jobId: jobID });
  const { retry, retrying } = useRetry(answer.refetch);
  const error = errorText(answer.error);
  const detail = answer.data;
  if (!detail) return <Frame>
    {error ? <ErrorBanner message={error} onRetry={retry} retrying={retrying} /> : <JobSkeleton />}
  </Frame>;
  return <JobView detail={detail} role={role} error={error} onRetry={retry} retrying={retrying} />;
}
