import { useEffect, useRef, type MouseEvent } from "react";
import { callUnaryMethod, createConnectQueryKey, useQuery, useTransport } from "@connectrpc/connect-query";
import { keepPreviousData, useQueries } from "@tanstack/react-query";
import { Plus } from "lucide-react";
import { Button } from "@/components/ui/button";
import { ErrorBanner } from "@/components/ui/error-banner";
import { UserRole, type GetMeResponse } from "@/gen/jidoka/v1/identity_pb";
import { JobListView, JobService, type GetJobResponse } from "@/gen/jidoka/v1/jobs_pb";
import type { Runner } from "@/gen/jidoka/v1/runners_pb";
import { viewerHandle } from "../inbox";
import { runningJobs } from "../jobs";
import { errorText, useRetry } from "../query";
import { jobHref } from "../routes";
import { isBareKey } from "../shortcuts";
import type { PipelineNode } from "../step-log";
import { JobFilters } from "./job-filters";
import { JobList } from "./job-list";
import { JobPreview } from "./job-preview";
import { JobViews } from "./job-views";
import { JobsEmpty, NoMatches } from "./jobs-empty";
import { JobsSkeleton } from "./jobs-skeleton";
import { currentTab, endedMost, endedPage, groupJobs, hasFilters, matchesState, stateOfTab, suggestedLabel, tabsOf, type ListState } from "./list";
import { latestSteps } from "./steps";
import { useKeptList, useSavedViews } from "./use-list-state";

// useDetails reads each job as its page does, so a live job's row can show its
// steps, and the cache that holds them opens its preview and its page at once.
function useDetails(ids: string[]): Map<string, GetJobResponse> {
  const transport = useTransport();
  const answers = useQueries({
    queries: ids.map(jobId => ({
      queryKey: createConnectQueryKey({ schema: JobService.method.getJob, input: { jobId }, transport, cardinality: "finite" }),
      queryFn: ({ signal }) => callUnaryMethod(transport, JobService.method.getJob, { jobId }, { signal }),
      structuralSharing: false,
    })),
  });
  return new Map(ids.flatMap((id, index) => {
    const detail = answers[index].data;
    return detail ? [[id, detail] as const] : [];
  }));
}

function rowLink(id: string): HTMLAnchorElement | null {
  const row = [...document.querySelectorAll<HTMLElement>("[data-job-row]")].find(item => item.dataset.jobRow === id);
  return row?.querySelector<HTMLAnchorElement>("a[data-job-title]") ?? null;
}

// A control takes Enter for itself; anywhere else Enter opens the selected job.
const controls = "a[href], button, input, select, textarea, summary, [role='button'], [contenteditable]";

type JobsPageProps = {
  runners?: Runner[];
  role?: UserRole;
  me?: Pick<GetMeResponse, "identity">;
};

// JobsPage is every job that has not ended, and the latest that have, in a
// list beside a preview of the one selected. Views and filters narrow the list
// in the browser, so changing them asks the control plane for nothing. The
// list reads its jobs once, and again whenever WatchJobs says one changed.
export function JobsPage({ runners = [], role = UserRole.ADMIN, me }: JobsPageProps) {
  const [kept, setKept] = useKeptList();
  const [saved, setSaved] = useSavedViews();
  const answer = useQuery(JobService.method.listJobs, { view: JobListView.BOARD, doneLimit: kept.ended }, { placeholderData: keepPreviousData });
  const { retry, retrying } = useRetry(answer.refetch);
  const preview = useRef<HTMLElement>(null);

  const reply = answer.data;
  const jobs = reply?.jobs ?? [];
  const context = { me: viewerHandle(me) };
  const state: ListState = { view: kept.view, filters: kept.filters };
  const groups = groupJobs(jobs.filter(job => matchesState(job, state, context)));
  const rows = groups.flatMap(group => group.jobs);
  const selected = rows.some(job => job.id === kept.selected) ? kept.selected : rows[0]?.id ?? "";
  const progress = runningJobs(runners);
  const live = groups.find(group => group.id === "on_the_line")?.jobs.map(job => job.id) ?? [];
  const details = useDetails(live);
  const steps = new Map<string, PipelineNode[]>([...details].map(([id, detail]) => [id, latestSteps(detail, progress.get(id))]));
  const now = Date.now();

  const select = (id: string) => setKept(previous => ({ ...previous, selected: id }));

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      const step = isBareKey("j", event, document) ? 1 : isBareKey("k", event, document) ? -1 : 0;
      if (step && rows.length) {
        event.preventDefault();
        const at = rows.findIndex(job => job.id === selected);
        const next = rows[Math.min(rows.length - 1, Math.max(0, at + step))];
        select(next.id);
        rowLink(next.id)?.focus();
        return;
      }
      const target = event.target instanceof Element ? event.target : null;
      if (selected && isBareKey("Enter", event, document) && !target?.closest(controls)) {
        event.preventDefault();
        window.location.hash = jobHref(selected);
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  });

  // A click on a row shows the job beside the list. A click on the row shown,
  // a key, a click that opens a new tab, or any click while the window is too
  // narrow for the preview, follows the row's link to the job.
  function openOrSelect(event: MouseEvent<HTMLAnchorElement>, id: string) {
    const plain = event.detail > 0 && event.button === 0 && !event.metaKey && !event.ctrlKey && !event.shiftKey && !event.altKey;
    const shown = preview.current !== null && getComputedStyle(preview.current).display !== "none";
    if (!plain || !shown || id === selected) return;
    event.preventDefault();
    select(id);
  }

  const change = (next: ListState) => setKept(previous => ({ ...previous, ...next }));
  const tab = currentTab(state, saved);
  const savedTab = saved.find(view => view.id === tab);
  const canRun = role !== UserRole.VIEWER;
  const error = errorText(answer.error);

  if (!reply) return <div data-page="jobs" className="@container/page flex min-w-0 flex-col md:h-full">
    <h1 className="sr-only">Jobs</h1>
    {error ? <ErrorBanner className="m-4" message={error} onRetry={retry} retrying={retrying} /> : <JobsSkeleton />}
  </div>;

  if (reply.total === 0 && jobs.length === 0) return <div data-page="jobs" className="flex min-w-0 flex-col gap-6 px-4 pt-6 pb-12 md:px-8">
    <h1 className="text-lg font-medium text-balance">Jobs</h1>
    {error && <ErrorBanner message={error} onRetry={retry} retrying={retrying} />}
    <JobsEmpty canRun={canRun} />
  </div>;

  const ended = Math.min(reply.doneLimit ?? kept.ended, reply.doneTotal ?? 0);

  return <div data-page="jobs" className="@container/page flex min-w-0 flex-col md:h-full">
    <h1 className="sr-only">Jobs</h1>
    <JobViews
      tabs={tabsOf(jobs, state, saved, context)}
      current={tab}
      onChoose={id => change(stateOfTab(id, state, saved))}
      suggested={!savedTab && hasFilters(state.filters) ? suggestedLabel(state) : ""}
      onSave={label => setSaved([...saved, { id: `v${Date.now().toString(36)}`, label, ...state }])}
      onRemove={savedTab && (() => setSaved(saved.filter(view => view.id !== savedTab.id)))}
    >
      {canRun && <Button asChild size="sm" variant="primary" className="md:hidden"><a href="#/new"><Plus aria-hidden="true" />New job</a></Button>}
    </JobViews>
    <JobFilters jobs={jobs} filters={state.filters} onChange={filters => change({ ...state, filters })} />
    {error && <ErrorBanner className="mx-4 mt-3" message={error} onRetry={retry} retrying={retrying} />}
    <div className="grid min-h-0 flex-1 grid-rows-1 @4xl/page:grid-cols-[minmax(0,5fr)_minmax(0,3fr)]">
      <div data-jobs-list className="@container min-w-0 md:overflow-y-auto">
        {rows.length
          ? <JobList groups={groups} selected={selected} chosen={selected === kept.selected} steps={steps} now={now} onOpen={openOrSelect} />
          : <div className="p-4"><NoMatches filtered={hasFilters(state.filters)} onClear={() => change(hasFilters(state.filters) ? { ...state, filters: {} } : { view: "all", filters: {} })} /></div>}
        {reply.hasMore && <div data-older-jobs className="flex flex-wrap items-center justify-between gap-3 px-4 py-3 text-xs text-text-secondary">
          <span className="tabular-nums">Showing the {ended} latest of {reply.doneTotal} jobs that ended</span>
          {kept.ended < endedMost && <Button size="sm" disabled={answer.isFetching} onClick={() => setKept(previous => ({ ...previous, ended: Math.min(endedMost, previous.ended + endedPage) }))}>Show older jobs</Button>}
        </div>}
      </div>
      <JobPreview ref={preview} jobId={selected} progress={progress.get(selected)} className="hidden @4xl/page:flex" />
    </div>
  </div>;
}
