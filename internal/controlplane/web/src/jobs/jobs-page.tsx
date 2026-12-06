import { useState } from "react";
import { create } from "@bufbuild/protobuf";
import { useQuery } from "@connectrpc/connect-query";
import { keepPreviousData } from "@tanstack/react-query";
import { Columns3, List, Plus } from "lucide-react";
import { Button } from "@/components/ui/button";
import { ErrorBanner } from "@/components/ui/error-banner";
import { SegmentedControl } from "@/components/ui/segmented-control";
import { JobService, ListJobsResponseSchema, type Job, type JobCounts, type ListJobsResponse } from "@/gen/jidoka/v1/jobs_pb";
import type { Runner } from "@/gen/jidoka/v1/runners_pb";
import { UserRole } from "@/gen/jidoka/v1/identity_pb";
import { errorText, pollEvery, useRetry, useRevalidating } from "../query";
import {
  boardDoneLimit, filterJobs, listJobsRequest, listPageSize, newestFirst, paginationOf, quickCounts, quickFilters, runningJobs,
  sourcesOf, type QuickFilter,
} from "../jobs";
import { JobBoard } from "./job-board";
import { JobFilters } from "./job-filters";
import { JobList } from "./job-list";
import { JobsEmpty, NoMatches } from "./jobs-empty";
import { JobsSkeleton } from "./jobs-skeleton";

const viewKey = "jidoka-jobs-view";
const filtersKey = "jidoka-jobs-filters";
const pollMillis = 2000;

type View = "board" | "list";
type Filters = { source: string; quick: QuickFilter | "" };

const views: { value: View; label: string; icon: typeof List }[] = [
  { value: "board", label: "Board", icon: Columns3 },
  { value: "list", label: "List", icon: List },
];

// Snapshot is what one ListJobs reply says, for the view it was asked for.
type Snapshot = {
  view: View;
  jobs: Job[];
  total: number;
  offset: number;
  hasMore: boolean;
  doneTotal: number | null;
  counts: Record<QuickFilter, number> | null;
  // every is how many jobs the counts add up to, whatever the filters.
  every: number;
  sources: string[] | null;
};

// quickCountsOf is the reply's counts, in the groups the quick filters show.
function quickCountsOf({ running, done, failed, needsPerson, cancelled }: JobCounts): Record<QuickFilter, number> {
  return { running, done, failed, needs_person: needsPerson, cancelled };
}

// everyJob is the jobs the counts add up to, over the states that do not
// overlap.
function everyJob({ queued, running, waiting, done, failed, cancelled }: JobCounts): number {
  return queued + running + waiting + done + failed + cancelled;
}

function savedView(): View {
  try {
    return localStorage.getItem(viewKey) === "list" ? "list" : "board";
  } catch { return "board"; }
}

// The filters last for the visit, so leaving Jobs for a job and coming back
// finds the same jobs. A new tab starts with every job.
function savedFilters(): Filters {
  try {
    const saved = JSON.parse(window.sessionStorage.getItem(filtersKey) || "{}");
    const quick = quickFilters.find(({ key }) => key === saved.quick)?.key ?? "";
    return { source: typeof saved.source === "string" ? saved.source : "", quick };
  } catch { return { source: "", quick: "" }; }
}

function saveFilters(filters: Filters) {
  try { window.sessionStorage.setItem(filtersKey, JSON.stringify(filters)); } catch { /* The filters last for this page. */ }
}

// snapshotOf is what a reply says about the jobs of one view.
function snapshotOf(reply: ListJobsResponse, view: View): Snapshot {
  const { jobs, total, offset, hasMore, doneTotal, counts, sources } = reply;
  return {
    view,
    jobs,
    total,
    offset,
    hasMore,
    doneTotal: doneTotal ?? null,
    counts: counts ? quickCountsOf(counts) : null,
    every: counts ? everyJob(counts) : 0,
    sources: sources.length ? sources : null,
  };
}

type JobsPageProps = {
  // jobs, when given, is every job to show. The page then filters and pages
  // them itself instead of asking the API, and loaded, error and onRetry
  // say how that went.
  jobs?: Job[];
  runners?: Runner[];
  loaded?: boolean;
  error?: string;
  role?: UserRole;
  onRetry?: () => void;
  pageSize?: number;
};

// JobsPage is every job, as a board of columns by state or as a paged list,
// under one toolbar of filters. Each view, filter and page is a read of its
// own, so going back to one shows its last answer at once and asks again behind
// it, and a change of any of them keeps the jobs on screen, marked as
// refreshing, until the new ones arrive.
export function JobsPage({ jobs, runners = [], loaded, error, role = UserRole.ADMIN, onRetry, pageSize = listPageSize }: JobsPageProps) {
  const controlled = jobs !== undefined;
  const [view, setView] = useState<View>(savedView);
  const [source, setSource] = useState(() => savedFilters().source);
  const [quick, setQuick] = useState<QuickFilter | "">(() => savedFilters().quick);
  const [page, setPage] = useState(0);
  const request = listJobsRequest({ view, source, quick, page, pageSize, doneLimit: boardDoneLimit });
  const answer = useQuery(JobService.method.listJobs, request, { enabled: !controlled, placeholderData: keepPreviousData, refetchInterval: pollEvery(pollMillis) });
  const { retry, retrying } = useRetry(answer.refetch);
  const refreshing = useRevalidating(answer.isFetching, `${view}|${source}|${quick}|${page}|${pageSize}`);

  // A page past the end, such as the last one after its jobs went, is no answer:
  // go to the last page there is, and show nothing meanwhile. A reply that is
  // empty on the last page itself has nowhere to go, and shows as it is.
  const reply = answer.data;
  const lastPage = reply ? Math.max(0, Math.ceil(reply.total / pageSize) - 1) : 0;
  const pastTheEnd = Boolean(reply && !answer.isPlaceholderData && view === "list" && page > 0 && reply.jobs.length === 0 && reply.total > 0 && lastPage !== page);
  if (pastTheEnd) setPage(lastPage);

  // What the jobs on screen were asked for. While a new view loads the last
  // answer stays, and is read as the view it was for.
  const [shownView, setShownView] = useState(view);
  if (!answer.isPlaceholderData && shownView !== view) setShownView(view);
  const fetched = reply && !pastTheEnd ? snapshotOf(reply, shownView) : null;

  const progress = runningJobs(runners);

  function choose(next: View) {
    setView(next);
    setPage(0);
    try { localStorage.setItem(viewKey, next); } catch { /* The choice lasts for this visit. */ }
    if (typeof document !== "undefined") document.documentElement.scrollTop = 0;
  }

  function changeFilters(next: Partial<Filters>) {
    const filters = { source, quick, ...next };
    setSource(filters.source);
    setQuick(filters.quick);
    setPage(0);
    saveFilters(filters);
  }

  function goToPage(next: number) {
    const maxPage = Math.max(0, pagination.totalPages - 1);
    setPage(Math.min(maxPage, Math.max(0, next)));
    if (typeof document !== "undefined") document.documentElement.scrollTop = 0;
  }

  const isLoaded = controlled ? loaded : fetched !== null;
  const pageError = controlled ? error : errorText(answer.error);
  const showRefreshing = !controlled && isLoaded && refreshing;

  let counts: Record<QuickFilter, number>;
  let sources: string[];
  let boardJobs: Job[];
  let boardDoneTotal: number | undefined;
  let listJobs: Job[];
  let pagination: ReturnType<typeof paginationOf>;
  let hasAnyJobs: boolean;

  if (controlled) {
    counts = quickCounts(jobs, source);
    sources = sourcesOf(jobs);
    boardJobs = filterJobs(jobs, { source, quick });
    boardDoneTotal = undefined;
    const ordered = newestFirst(boardJobs);
    const total = ordered.length;
    const maxPage = Math.max(0, Math.ceil(total / pageSize) - 1);
    const currentPage = Math.min(page, maxPage);
    const offset = currentPage * pageSize;
    listJobs = ordered.slice(offset, offset + pageSize);
    pagination = paginationOf({ total, offset, count: listJobs.length, pageSize });
    hasAnyJobs = jobs.length > 0;
  } else {
    const shown = fetched ?? snapshotOf(create(ListJobsResponseSchema), shownView);
    counts = shown.counts ?? quickCounts(shown.jobs, source);
    sources = shown.sources ?? sourcesOf(shown.jobs);
    boardJobs = shown.jobs;
    boardDoneTotal = shown.view === "board" ? shown.doneTotal ?? undefined : undefined;
    const ordered = newestFirst(shown.jobs);
    listJobs = shown.view === "list" ? ordered : ordered.slice(0, pageSize);
    pagination = paginationOf({
      total: shown.total,
      offset: shown.view === "list" ? shown.offset : 0,
      count: listJobs.length,
      pageSize,
      hasMore: shown.view === "list" ? shown.hasMore : shown.total > listJobs.length,
    });
    hasAnyJobs = Boolean(source || quick) || shown.total > 0 || shown.jobs.length > 0 || shown.every > 0 || sources.length > 0;
  }

  const canRun = role !== UserRole.VIEWER;
  const shownCount = view === "board" ? boardJobs.length : listJobs.length;
  const coldLoading = !isLoaded && !pageError;

  return <div data-page="jobs" className="flex flex-col gap-6 px-4 pt-6 pb-12 md:px-8">
    <header className="flex flex-wrap items-center justify-between gap-3">
      <div className="flex items-center gap-3">
        <h1 className="text-lg font-semibold text-balance">Jobs</h1>
        {showRefreshing && <span role="status" aria-label="Refreshing Jobs" className="text-xs text-text-secondary">Refreshing</span>}
      </div>
      <div className="flex flex-wrap items-center gap-3">
        <SegmentedControl label="Show jobs as" options={views} value={view} onChange={choose} />
        {canRun && <Button asChild variant="primary"><a href="#/new" title="New job (n)"><Plus aria-hidden="true" />New job</a></Button>}
      </div>
    </header>
    {pageError && <ErrorBanner message={pageError} onRetry={controlled ? onRetry : retry} retrying={retrying} />}
    {coldLoading && <JobsSkeleton view={view} />}
    {isLoaded && !hasAnyJobs && !pageError && <JobsEmpty canRun={canRun} />}
    {hasAnyJobs && <JobFilters counts={counts} sources={sources} source={source} quick={quick} onSource={next => changeFilters({ source: next })} onQuick={next => changeFilters({ quick: next })} />}
    {isLoaded && <div data-jobs-body data-refreshing={showRefreshing || undefined} className="flex flex-col gap-4 transition-opacity duration-(--duration-medium) ease-standard data-refreshing:opacity-70">
      {hasAnyJobs && shownCount === 0 && <NoMatches onClear={() => changeFilters({ source: "", quick: "" })} />}
      {shownCount > 0 && (view === "board"
        ? <JobBoard jobs={boardJobs} progress={progress} doneTotal={boardDoneTotal} onViewList={() => choose("list")} />
        : <JobList jobs={listJobs} pagination={pagination} onPrev={() => goToPage(page - 1)} onNext={() => goToPage(page + 1)} />)}
    </div>}
  </div>;
}
