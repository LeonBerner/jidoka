import { useCallback, useEffect, useRef, useState } from "react";
import { Columns3, List, Plus } from "lucide-react";
import { Button } from "@/components/ui/button";
import { ErrorBanner } from "@/components/ui/error-banner";
import { SegmentedControl } from "@/components/ui/segmented-control";
import type { Job, JobCounts } from "@/gen/jidoka/v1/jobs_pb";
import type { Runner } from "@/gen/jidoka/v1/runners_pb";
import { UserRole } from "@/gen/jidoka/v1/identity_pb";
import { described, jobs as jobsClient, SignedOutError } from "../client";
import {
  boardDoneLimit, filterJobs, listJobsRequest, listPageSize, newestFirst, paginationOf, quickCounts, quickFilters, runningJobs,
  sourcesOf, type QuickFilter,
} from "../jobs";
import { createStatusLoader } from "../status-loader.js";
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

// Snapshot is what one ListJobs reply says. The page keeps one per query, so
// switching views or filters shows the last answer at once and refreshes it
// behind.
type Snapshot = {
  queryKey: string;
  view: View | null;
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

const emptySnapshot: Snapshot = { queryKey: "", view: null, jobs: [], total: 0, offset: 0, hasMore: false, doneTotal: null, counts: null, every: 0, sources: null };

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

type JobsPageProps = {
  // jobs, when given, is every job to show. The page then filters and pages
  // them itself instead of asking the API, and loaded, error and onRetry
  // say how that went.
  jobs?: Job[];
  runners?: Runner[];
  loaded?: boolean;
  error?: string;
  role?: UserRole;
  onSignedOut?: () => void;
  onRetry?: () => void;
  pageSize?: number;
};

// JobsPage is every job, as a board of columns by state or as a paged list,
// under one toolbar of filters.
export function JobsPage({ jobs, runners = [], loaded, error, role = UserRole.ADMIN, onSignedOut, onRetry, pageSize = listPageSize }: JobsPageProps) {
  const controlled = jobs !== undefined;
  const [view, setView] = useState<View>(savedView);
  const [source, setSource] = useState(() => savedFilters().source);
  const [quick, setQuick] = useState<QuickFilter | "">(() => savedFilters().quick);
  const [page, setPage] = useState(0);
  const [fetched, setFetched] = useState<Snapshot>(emptySnapshot);
  const [fetchedLoaded, setFetchedLoaded] = useState(false);
  const [fetchedError, setFetchedError] = useState("");
  const [refreshing, setRefreshing] = useState(false);
  const [retrying, setRetrying] = useState(false);
  const onSignedOutRef = useRef(onSignedOut);
  onSignedOutRef.current = onSignedOut;
  const loaderRef = useRef<ReturnType<typeof createStatusLoader> | null>(null);
  const fetchedLoadedRef = useRef(false);
  const viewCacheRef = useRef(new Map<string, Snapshot>());

  const queryKey = `${view}|${source}|${quick}|${page}|${pageSize}`;

  const retryFetch = useCallback(async () => {
    if (!loaderRef.current) return;
    setRetrying(true);
    try {
      await loaderRef.current.refresh();
    } finally {
      setRetrying(false);
    }
  }, []);

  useEffect(() => {
    if (controlled) return undefined;
    let stopped = false;
    let timer: number | undefined;
    let initialDone = false;
    const request = listJobsRequest({ view, source, quick, page, pageSize, doneLimit: boardDoneLimit });
    const cached = viewCacheRef.current.get(queryKey);
    if (cached) setFetched(cached);
    if (fetchedLoadedRef.current) setRefreshing(true);
    const loader = createStatusLoader({
      request: () => described(jobsClient.listJobs(request)),
      apply: result => {
        if (!initialDone) {
          initialDone = true;
          setRefreshing(false);
        }
        if (result.kind === "success") {
          const { jobs: list, total, offset, hasMore, doneTotal, counts, sources } = result.status;
          if (view === "list" && page > 0 && list.length === 0 && total > 0) {
            setPage(Math.max(0, Math.ceil(total / pageSize) - 1));
            return;
          }
          const snapshot: Snapshot = {
            queryKey,
            view,
            jobs: list,
            total,
            offset,
            hasMore,
            doneTotal: doneTotal ?? null,
            counts: counts ? quickCountsOf(counts) : null,
            every: counts ? everyJob(counts) : 0,
            sources: sources.length ? sources : null,
          };
          viewCacheRef.current.set(queryKey, snapshot);
          fetchedLoadedRef.current = true;
          setFetched(snapshot);
          setFetchedError("");
          setFetchedLoaded(true);
        } else if (result.message === new SignedOutError().message) {
          onSignedOutRef.current?.();
        } else {
          setFetchedError(result.message);
        }
      },
    });
    loaderRef.current = loader;
    const load = async () => {
      await loader.refresh();
      if (!stopped) timer = window.setTimeout(load, pollMillis);
    };
    load();
    return () => { stopped = true; loaderRef.current = null; loader.cancel(); window.clearTimeout(timer); };
  }, [controlled, queryKey, view, source, quick, page, pageSize]);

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

  const isLoaded = controlled ? loaded : fetchedLoaded;
  const pageError = controlled ? error : fetchedError;
  const activeFetched = fetched.queryKey === queryKey ? fetched : (viewCacheRef.current.get(queryKey) ?? fetched);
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
    const active = activeFetched.jobs;
    counts = activeFetched.counts ?? quickCounts(active, source);
    sources = activeFetched.sources ?? sourcesOf(active);
    boardJobs = active;
    boardDoneTotal = activeFetched.view === "board" ? activeFetched.doneTotal ?? undefined : undefined;
    const ordered = newestFirst(active);
    listJobs = activeFetched.view === "list" ? ordered : ordered.slice(0, pageSize);
    pagination = paginationOf({
      total: activeFetched.total,
      offset: activeFetched.view === "list" ? activeFetched.offset : 0,
      count: listJobs.length,
      pageSize,
      hasMore: activeFetched.view === "list" ? activeFetched.hasMore : activeFetched.total > listJobs.length,
    });
    hasAnyJobs = Boolean(source || quick) || activeFetched.total > 0 || active.length > 0 || activeFetched.every > 0 || sources.length > 0;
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
    {pageError && <ErrorBanner message={pageError} onRetry={controlled ? onRetry : retryFetch} retrying={retrying} />}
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
