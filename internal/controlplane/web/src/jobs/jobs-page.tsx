import { useEffect, useRef, type MouseEvent } from "react";
import { callUnaryMethod, createConnectQueryKey, useQuery, useTransport } from "@connectrpc/connect-query";
import { keepPreviousData, useQueries } from "@tanstack/react-query";
import { Plus } from "lucide-react";
import { Button } from "@/components/ui/button";
import { ErrorBanner } from "@/components/ui/error-banner";
import { UserRole, type GetMeResponse } from "@/gen/jidoka/v1/identity_pb";
import { JobListView, JobService, type GetJobResponse } from "@/gen/jidoka/v1/jobs_pb";
import type { Runner } from "@/gen/jidoka/v1/runners_pb";
import { SetupService } from "@/gen/jidoka/v1/setup_pb";
import { viewerHandle } from "../inbox";
import { runningJobs } from "../jobs";
import { errorText, useRetry } from "../query";
import { jobHref } from "../routes";
import { isBareKey } from "../shortcuts";
import { jobSteps, type StepView } from "../step-log";
import { JobFilters } from "./job-filters";
import { JobList } from "./job-list";
import { JobPreview } from "./job-preview";
import { JobViews } from "./job-views";
import { JobsEmpty, NoMatches } from "./jobs-empty";
import { JobRowsSkeleton, JobsSkeleton } from "./jobs-skeleton";
import { currentTab, endedMost, endedPage, groupJobs, hasFilters, joinJobs, matchesState, stateOfTab, suggestedLabel, tabsOf, type Kept, type ListState } from "./list";
import { useKeptList, useSavedViews } from "./use-list-state";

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

function useJobs({ filters, ended }: Kept) {
  const repository = filters.project ?? "";
  const source = filters.source ?? "";
  const narrows = Boolean(repository || source);
  const request = { view: JobListView.BOARD, doneLimit: ended };
  // The tabs count saved views of other projects, so the request without a filter stays.
  const every = useQuery(JobService.method.listJobs, request, { placeholderData: keepPreviousData });
  const narrowed = useQuery(JobService.method.listJobs, { ...request, repository, source }, {
    enabled: narrows,
    placeholderData: (previous, query) => {
      const asked = query?.queryKey[1].input;
      const same = typeof asked === "object" && (asked.repository ?? "") === repository && (asked.source ?? "") === source;
      return same ? previous : undefined;
    },
  });
  const repositories = useQuery(SetupService.method.listRepositories);
  const { retry, retrying } = useRetry(() => Promise.all([every.refetch(), repositories.refetch(), narrows && narrowed.refetch()]));

  const everyJob = every.data?.jobs ?? [];
  const narrowedJobs = narrows ? narrowed.data?.jobs ?? [] : [];
  return {
    reply: every.data,
    jobs: narrowed.dataUpdatedAt < every.dataUpdatedAt ? joinJobs(narrowedJobs, everyJob) : joinJobs(everyJob, narrowedJobs),
    choices: { project: repositories.data?.repositories, source: every.data?.sources },
    older: narrows ? narrowed : every,
    loadError: errorText(every.error),
    error: errorText(every.error) || (narrows ? errorText(narrowed.error) : "") || errorText(repositories.error),
    retry,
    retrying,
  };
}

function rowLink(id: string): HTMLAnchorElement | null {
  const row = [...document.querySelectorAll<HTMLElement>("[data-job-row]")].find(item => item.dataset.jobRow === id);
  return row?.querySelector<HTMLAnchorElement>("a[data-job-title]") ?? null;
}

const controls = "a[href], button, input, select, textarea, summary, [role='button'], [contenteditable]";

type JobsPageProps = {
  runners?: Runner[];
  role?: UserRole;
  me?: Pick<GetMeResponse, "identity">;
};

export function JobsPage({ runners = [], role = UserRole.ADMIN, me }: JobsPageProps) {
  const [kept, setKept] = useKeptList();
  const [saved, setSaved] = useSavedViews();
  const { reply, jobs, choices, older, loadError, error, retry, retrying } = useJobs(kept);
  const preview = useRef<HTMLElement>(null);

  const context = { me: viewerHandle(me) };
  const state: ListState = { view: kept.view, filters: kept.filters };
  const groups = groupJobs(jobs.filter(job => matchesState(job, state, context)));
  const rows = groups.flatMap(group => group.jobs);
  const selected = rows.some(job => job.id === kept.selected) ? kept.selected : rows[0]?.id ?? "";
  const progress = runningJobs(runners);
  const live = groups.find(group => group.id === "on_the_line")?.jobs.map(job => job.id) ?? [];
  const details = useDetails(live);
  const steps = new Map<string, StepView[]>([...details].map(([id, detail]) => [id, jobSteps(detail, progress.get(id))]));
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

  if (!reply) return <div data-page="jobs" className="@container/page flex min-w-0 flex-col md:h-full">
    <h1 className="sr-only">Jobs</h1>
    {loadError ? <ErrorBanner className="m-4" message={loadError} onRetry={retry} retrying={retrying} /> : <JobsSkeleton />}
  </div>;

  if (reply.total === 0 && jobs.length === 0) return <div data-page="jobs" className="flex min-w-0 flex-col gap-6 px-4 pt-6 pb-12 md:px-8">
    <h1 className="text-lg font-medium text-balance">Jobs</h1>
    {error && <ErrorBanner message={error} onRetry={retry} retrying={retrying} />}
    <JobsEmpty canRun={canRun} seesAll={role === UserRole.ADMIN} />
  </div>;

  const ended = Math.min(older.data?.doneLimit ?? kept.ended, older.data?.doneTotal ?? 0);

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
    <JobFilters jobs={jobs} choices={choices} filters={state.filters} onChange={filters => change({ ...state, filters })} />
    {error && <ErrorBanner className="mx-4 mt-3" message={error} onRetry={retry} retrying={retrying} />}
    <div className="grid min-h-0 flex-1 grid-rows-1 @4xl/page:grid-cols-[minmax(0,5fr)_minmax(0,3fr)]">
      <div data-jobs-list className="@container min-w-0 md:overflow-y-auto">
        {rows.length
          ? <JobList groups={groups} selected={selected} chosen={selected === kept.selected} steps={steps} now={now} onOpen={openOrSelect} />
          : older.isPending ? <JobRowsSkeleton />
          : <div className="p-4"><NoMatches filtered={hasFilters(state.filters)} onClear={() => change(hasFilters(state.filters) ? { ...state, filters: {} } : { view: "all", filters: {} })} /></div>}
        {older.data?.hasMore && <div data-older-jobs className="flex flex-wrap items-center justify-between gap-3 px-4 py-3 text-xs text-text-secondary">
          <span className="tabular-nums">Showing the {ended} latest of {older.data.doneTotal} jobs that ended</span>
          {kept.ended < endedMost && <Button size="sm" disabled={older.isFetching} onClick={() => setKept(previous => ({ ...previous, ended: Math.min(endedMost, previous.ended + endedPage) }))}>Show older jobs</Button>}
        </div>}
      </div>
      <JobPreview ref={preview} jobId={selected} progress={progress.get(selected)} className="hidden @4xl/page:flex" />
    </div>
  </div>;
}
