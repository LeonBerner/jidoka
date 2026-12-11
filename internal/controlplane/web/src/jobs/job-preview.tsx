import type { Ref } from "react";
import { skipToken, useQuery } from "@connectrpc/connect-query";
import { CornerDownLeft } from "lucide-react";
import { StatusBadge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Code } from "@/components/ui/code";
import { Description, DescriptionList } from "@/components/ui/description-list";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Skeleton } from "@/components/ui/skeleton";
import { StatusIcon } from "@/components/ui/status-icon";
import { JobService, type GetJobResponse, type Job } from "@/gen/jidoka/v1/jobs_pb";
import type { RunnerJob } from "@/gen/jidoka/v1/runners_pb";
import { durationMillis, timestampISO } from "@/lib/timestamp";
import { cn } from "@/lib/utils";
import { Kbd } from "../app-shell";
import { relativeTime, useNow } from "../display";
import { jobAndon, stepAndon, stepStatusText, stepTone } from "../job/states";
import { formatDuration, jobState, noPullRequest, waitingForPlace } from "../jobs";
import { PRChip } from "../pr-chip";
import { errorText, useRetry } from "../query";
import { RiskBadge } from "../risk-badge";
import { jobHref } from "../routes";
import { Source } from "../source-mark";
import { spend } from "../step-log";
import { latestSteps } from "./steps";

// Preview is one job beside the list: its state and ID, the way to open it,
// its title, the facts about it and the steps of its latest attempt.
function Preview({ job, detail, progress }: { job: Job; detail: GetJobResponse; progress?: RunnerJob }) {
  const { runs, figures } = detail;
  const steps = latestSteps(detail, progress);
  const now = useNow(steps.some(step => step.state === "running"));
  const state = jobState(job);
  const andon = jobAndon(state, job);
  const elapsedMillis = durationMillis(figures?.elapsed) ?? 0;
  const spent = figures ? spend({ tokens: figures.tokens, costUsd: figures.costUsd }) : "";
  const runner = runs.at(-1)?.runner;
  const doing = state === "running" && progress?.step && progress.action ? progress : undefined;
  return <>
    <header className="flex min-w-0 items-center gap-2">
      <StatusBadge state={andon.state} icon={andon.icon}>{andon.label}</StatusBadge>
      <span data-preview-id className="min-w-0 truncate font-mono text-xs text-text-secondary">{job.id}</span>
      <Button asChild size="sm" className="ml-auto">
        <a href={jobHref(job.id)}>Open job<Kbd><CornerDownLeft className="size-3" aria-hidden="true" /></Kbd></a>
      </Button>
    </header>
    <h2 className="text-md font-medium text-balance [overflow-wrap:anywhere] text-text-primary">{job.title || job.id}</h2>
    {job.waitingForProjectCap > 0 && <p data-waiting-for-place className="text-sm text-text-secondary">{waitingForPlace(job)}</p>}
    <DescriptionList label="Job" data-preview-facts>
      <Description term="Project">{job.repository}</Description>
      <Description term="Pipeline"><Code>{job.pipeline}</Code></Description>
      <Description term="Source"><Source source={job.source} /></Description>
      <Description term="Started by">{job.createdBy}</Description>
      <Description term="Pull request">
        {job.pullRequest ? <span className="inline-flex flex-wrap items-center gap-2"><PRChip job={job} /><RiskBadge job={job} /></span> : noPullRequest(state)}
      </Description>
      {elapsedMillis > 0 && <Description term="Run time"><span className="tabular-nums">{formatDuration(elapsedMillis)}</span></Description>}
      {spent && <Description term="Spend"><span className="tabular-nums">{spent}</span></Description>}
      <Description term="Updated"><time dateTime={timestampISO(job.updatedAt)} title={timestampISO(job.updatedAt)}>{relativeTime(job.updatedAt, now)}</time></Description>
    </DescriptionList>
    {steps.length > 0 && <section aria-labelledby="preview-steps" className="flex min-w-0 flex-col gap-2">
      <h3 id="preview-steps" className="flex items-baseline gap-2 text-sm font-medium text-text-primary">
        {runs.length ? "Latest run" : "Planned steps"}
        {runner && <span className="font-normal text-text-secondary">on {runner}</span>}
      </h3>
      {doing && <p data-preview-now className="flex min-w-0 items-center gap-2 text-sm">
        <Code className="shrink-0 font-medium">{doing.step}</Code>
        <span className="min-w-0 truncate font-mono text-text-secondary" title={doing.action}>{doing.action}</span>
      </p>}
      <ol data-preview-steps className="flex flex-col">
        {steps.map(step => {
          const { state: lamp, icon } = stepAndon(step.state);
          return <li key={step.name} data-step={step.name} data-state={step.state} className="flex h-(--size-row-compact) min-w-0 items-center gap-2 text-sm">
            <StatusIcon state={lamp} icon={icon} className="size-(--size-icon-sm)" />
            <span className="min-w-0 truncate font-mono text-text-primary">{step.name}</span>
            <span className={cn("ml-auto shrink-0 text-xs tabular-nums", stepTone(step.state))}>{stepStatusText(step, now, true)}</span>
          </li>;
        })}
      </ol>
    </section>}
  </>;
}

// PreviewSkeleton holds the preview's shape while the job loads.
function PreviewSkeleton() {
  return <div data-preview-skeleton role="status" aria-busy="true" className="flex flex-col gap-6">
    <span className="sr-only">Loading the job</span>
    <div className="flex items-center gap-2"><Skeleton className="w-20" /><Skeleton className="w-16" /><Skeleton shape="control" className="ml-auto w-24" /></div>
    <Skeleton className="h-(--text-md--line-height) w-3/4" />
    <div className="flex flex-col gap-2">{["w-1/2", "w-1/3", "w-2/5", "w-1/3", "w-1/4"].map((width, index) => <Skeleton key={index} className={width} />)}</div>
  </div>;
}

// JobPreview shows the selected job beside the list. It reads the job as its
// page does, so opening it shows what the preview showed at once.
export function JobPreview({ jobId, progress, className, ref }: { jobId: string; progress?: RunnerJob; className?: string; ref?: Ref<HTMLElement> }) {
  const answer = useQuery(JobService.method.getJob, jobId ? { jobId } : skipToken);
  const { retry, retrying } = useRetry(answer.refetch);
  const error = errorText(answer.error);
  const detail = answer.data;
  const job = detail?.job;
  return <aside ref={ref} data-job-preview aria-label="Job preview" className={cn("min-w-0 flex-col gap-6 overflow-y-auto border-l border-border-subtle p-6", className)}>
    {error && <ErrorBanner message={error} onRetry={retry} retrying={retrying} />}
    {!jobId
      ? <p className="m-auto text-sm text-text-tertiary">No job selected</p>
      : detail && job?.id === jobId
        ? <Preview job={job} detail={detail} progress={progress} />
        : !error && <PreviewSkeleton />}
  </aside>;
}
