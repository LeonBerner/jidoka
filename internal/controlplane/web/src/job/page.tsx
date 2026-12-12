import React, { useRef, useState, type ReactNode } from "react";
import { useQuery } from "@connectrpc/connect-query";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Notice } from "@/components/ui/notice";
import { HistoryKind, JobService, type GetJobResponse } from "@/gen/jidoka/v1/jobs_pb";
import { UserRole } from "@/gen/jidoka/v1/identity_pb";
import type { Isolation } from "@/gen/jidoka/v1/runners_pb";
import { harnessList, isolationNeed, labelList, runnerNeeds, waitingForRunner } from "../agents";
import { useNow } from "../display";
import { useLiveJob } from "../live";
import { errorText, useRetry } from "../query";
import { failureReason, isFinished, jobState, waitingForPlace } from "../jobs";
import { blankStep, runViews } from "../step-log";
import { CancelJob, DeleteJob, RunAgain, StartLikeThis } from "./actions";
import { Deliveries } from "./deliveries";
import { JobFacts } from "./facts";
import { GatePanel } from "./gate-panel";
import { JobHeader } from "./header";
import { History } from "./history";
import { LinkedJobs } from "./linked-jobs";
import { HeldMerge, MergeGateVerdict } from "./merge-gate";
import { FailurePanel, Prompt, Queued, ResultPanel } from "./outcome";
import { ReplyBox } from "./reply";
import { NextRun, PlannedSteps, RunList } from "./run-list";
import { firstChoice, pickStep, pickTab, repliesByRun, resumableSteps, runLabel, runsColumn, selectionOf } from "./runs";
import { JobSkeleton } from "./skeleton";
import { StepPanel } from "./step-panel";
import { useRunsEvents } from "./use-runs-events";

export { formatCountdown } from "./gate-panel";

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

// Frame is the page's column while the job loads, or when it cannot be shown.
function Frame({ children }: { children: ReactNode }) {
  return <div data-job-page className="flex min-w-0 flex-col gap-6 px-4 pt-6 pb-12 md:px-8">{children}</div>;
}

type JobViewProps = {
  detail: GetJobResponse;
  role?: UserRole;
  error?: string;
  onRetry?: () => Promise<void> | void;
  retrying?: boolean;
};

// JobView is one job. Under its title and facts, it reads as runs, then
// steps, then what the picked step did: the runs column on the left, newest
// first, and the step panel on the right. A decision waiting on a person, or
// why the job stopped, comes before the step panel, and on a phone before the
// runs. What it does to the job, such as cancelling it, is read back by the
// page that loaded it, through the cache.
export function JobView({ detail, role = UserRole.ADMIN, error = "", onRetry, retrying = false }: JobViewProps) {
  const { job, history, runs, figures, steps: planned, waitingForHarnesses: waitingFor, waitingForLabels, waitingForIsolation, children, deliveries } = detail;
  const [choice, setChoice] = useState(firstChoice);
  const stepColumn = useRef<HTMLDivElement>(null);
  const latest = runs.at(-1);
  const picked = choice.step?.latestRunId === latest?.id ? runs.find(run => run.id === choice.step?.runId) : undefined;
  const { eventsByRun, error: eventsError, retry: retryEvents } = useRunsEvents([...new Set([latest, picked])].filter(run => run !== undefined));
  const state = jobState(job);
  const views = runViews(runs, eventsByRun, { job, history, planned, held: state === "needs_you" });
  const now = useNow(views.some(view => view.outcome === "running"));
  if (!job) return <Frame><ErrorBanner message="The control plane sent no job." /></Frame>;

  const selection = selectionOf(choice, views);
  const selected = views.find(view => view.run.id === selection?.runId);
  const step = selected?.steps.find(each => each.name === selection?.step);
  const canRun = role !== UserRole.VIEWER;
  const isAdmin = role === UserRole.ADMIN;
  const finished = isFinished(state);
  const canCancel = !finished || state === "needs_you";
  const prompt = history.find(entry => entry.kind === HistoryKind.REQUEST)?.body || "";
  const result = [...runs].reverse().map(run => run.report?.summary ?? "").find(Boolean) ?? "";
  const failure = state === "failed" ? failureReason(history) : "";
  const resumable = resumableSteps(state, latest, planned);
  const warning = waitingWarning(waitingFor, waitingForLabels, waitingForIsolation);
  const queued = job.waitingForProjectCap ? waitingForPlace(job) : waitingForRunner(waitingFor, waitingForLabels, waitingForIsolation);
  const replies = repliesByRun(history);
  // A reply that a running or paused job has not read waits for its next run.
  const latestView = views.at(-1);
  const unread = latestView && (state === "running" || state === "waiting") ? replies.get("") ?? [] : [];
  const nextRunAfter = state === "waiting" ? "After the gate" : `After ${latestView ? runLabel(latestView).toLowerCase() : "this run"}`;
  // A picked step shows at the top of the step panel. When that top is off
  // screen or low on it, as under the runs on a phone, the panel comes into
  // view, or the pick would change nothing a person can see.
  const showPanel = () => requestAnimationFrame(() => {
    const top = stepColumn.current?.getBoundingClientRect().top ?? 0;
    if (top < 0 || top > window.innerHeight / 2) stepColumn.current?.scrollIntoView?.({ block: "start" });
  });
  const pick = (runId: string, name?: string) => {
    setChoice(current => pickStep(current, views, runId, name));
    showPanel();
  };
  const showChanges = (runId: string) => {
    setChoice(current => pickTab(pickStep(current, views, runId), "changes"));
    showPanel();
  };

  const decisions = [
    state === "waiting" && <GatePanel key={`gate:${job.gate?.step ?? ""}`} job={job} canRun={canRun} />,
    state === "needs_you" && <HeldMerge key="held" job={job} />,
    failure && <FailurePanel key="failure" reason={failure} />,
    (state === "queued" || !runs.length) && <Queued key="queued" words={queued} runsOn={job.runsOn} />,
    warning && <Notice key="warning" state="attention">{warning}</Notice>,
  ].filter(Boolean);

  return <div data-job-page className="flex min-w-0 flex-col">
    <div className="flex min-w-0 flex-col gap-4 px-4 pt-6 pb-5 md:px-8">
      {error && <ErrorBanner message={error} onRetry={onRetry} retrying={retrying} />}
      <JobHeader job={job} state={state}>
        {canRun && finished && <StartLikeThis jobId={job.id} />}
        {canRun && finished && <RunAgain jobId={job.id} primary={!resumable.length} />}
        {canRun && canCancel && <CancelJob jobId={job.id} />}
        {isAdmin && finished && <DeleteJob jobId={job.id} />}
      </JobHeader>
      <JobFacts job={job} state={state} runs={runs} figures={figures} />
    </div>
    <div data-job-body className="grid min-w-0 border-t border-border-subtle lg:grid-cols-[auto_minmax(0,1fr)]">
      {decisions.length > 0 && <div data-decisions className="flex min-w-0 flex-col gap-4 px-4 pt-5 md:px-8 lg:col-start-2 lg:row-start-1 lg:pl-6">{decisions}</div>}
      <div data-runs-column className="flex min-w-0 flex-col gap-6 border-b border-border-subtle px-2 py-5 md:px-6 lg:col-start-1 lg:row-span-2 lg:row-start-1 lg:w-72 lg:border-r lg:border-b-0 lg:px-3">
        {unread.length > 0 && <NextRun replies={unread} after={nextRunAfter} />}
        {views.length
          ? <RunList entries={runsColumn(views, selection)} replies={replies} selection={selection} now={now} queued={queued} loaded={eventsByRun} onPick={pick} onChanges={showChanges} />
          : <div data-no-run className="flex min-w-0 flex-col gap-3">
            <p className="px-2 text-sm text-pretty text-text-secondary">No run yet. The first run shows here once a runner takes the job.</p>
            <PlannedSteps steps={planned.map(each => blankStep(each.name, "pending", { agents: each.agents }))} now={now} />
          </div>}
        <LinkedJobs parentId={job.parentId} children={children} parentTitle={job.title} />
      </div>
      <div ref={stepColumn} data-step-column className="flex min-w-0 scroll-mt-(--size-row-touch) flex-col gap-6 px-4 pt-5 pb-12 md:px-8 lg:col-start-2 lg:pl-6">
        {selected && selection && <StepPanel
          view={selected}
          step={step}
          tab={selection.tab}
          onTab={tab => setChoice(current => pickTab(current, tab))}
          now={now}
          loaded={selected.run.id in eventsByRun}
          error={eventsError}
          onRetry={retryEvents}
          jobId={job.id}
          rerunFrom={canRun && selected.run.id === latest?.id && resumable.includes(step?.name ?? "")}
          pullRequest={job.pullRequest}
        />}
        {canRun && job.source !== "eval" && <ReplyBox jobId={job.id} state={state} />}
        {result && !failure && finished && <ResultPanel result={result} />}
        {state !== "needs_you" && <MergeGateVerdict job={job} />}
        {prompt && <Prompt text={prompt} />}
        <Deliveries deliveries={deliveries} />
        <History entries={history} />
      </div>
    </div>
  </div>;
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
