import React, { useCallback, useEffect, useRef, useState } from "react";
import { Columns3, List, Plus } from "lucide-react";
import { Button } from "@/components/ui/button";
import { ErrorBanner } from "@/components/ui/error-banner";
import { SegmentedControl } from "@/components/ui/segmented-control";
import { api, SignedOutError } from "../api.js";
import {
  boardDoneLimit, filterJobs, listPageSize, newestFirst, paginationOf, quickCounts, quickFilters, runningJobs,
  sourcesOf, ticketsPath,
} from "../jobs.js";
import { createStatusLoader } from "../status-loader.js";
import { JobBoard } from "./job-board.jsx";
import { JobFilters } from "./job-filters.jsx";
import { JobList } from "./job-list.jsx";
import { JobsEmpty, NoMatches } from "./jobs-empty.jsx";
import { JobsSkeleton } from "./jobs-skeleton.jsx";

const viewKey = "jidoka-jobs-view";
const filtersKey = "jidoka-jobs-filters";
const pollMillis = 2000;

const views = [
  { value: "board", label: "Board", icon: Columns3 },
  { value: "list", label: "List", icon: List },
];

function savedView() {
  try {
    return localStorage.getItem(viewKey) === "list" ? "list" : "board";
  } catch { return "board"; }
}

// The filters last for the visit, so leaving Jobs for a job and coming back
// finds the same jobs. A new tab starts with every job.
function savedFilters() {
  try {
    const saved = JSON.parse(window.sessionStorage.getItem(filtersKey) || "{}");
    const quick = quickFilters.some(({ key }) => key === saved.quick) ? saved.quick : "";
    return { source: typeof saved.source === "string" ? saved.source : "", quick };
  } catch { return { source: "", quick: "" }; }
}

function saveFilters(filters) {
  try { window.sessionStorage.setItem(filtersKey, JSON.stringify(filters)); } catch { /* The filters last for this page. */ }
}

// JobsPage is every job, as a board of columns by state or as a paged list,
// under one toolbar of filters.
export function JobsPage({ tickets, runners = [], loaded, error, role = "admin", onSignedOut, onRetry, pageSize = listPageSize }) {
  const controlled = tickets !== undefined;
  const [view, setView] = useState(savedView);
  const [source, setSource] = useState(() => savedFilters().source);
  const [quick, setQuick] = useState(() => savedFilters().quick);
  const [page, setPage] = useState(0);
  const [fetched, setFetched] = useState({ queryKey: "", view: null, tickets: [], total: 0, offset: 0, hasMore: false, doneTotal: null, counts: null, sources: null });
  const [fetchedLoaded, setFetchedLoaded] = useState(false);
  const [fetchedError, setFetchedError] = useState("");
  const [refreshing, setRefreshing] = useState(false);
  const [retrying, setRetrying] = useState(false);
  const onSignedOutRef = useRef(onSignedOut);
  onSignedOutRef.current = onSignedOut;
  const loaderRef = useRef(null);
  const fetchedLoadedRef = useRef(false);
  const viewCacheRef = useRef(new Map());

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
    let timer;
    let initialDone = false;
    const path = ticketsPath({ view, source, quick, page, pageSize, doneLimit: boardDoneLimit });
    const cached = viewCacheRef.current.get(queryKey);
    if (cached) setFetched(cached);
    if (fetchedLoadedRef.current) setRefreshing(true);
    const loader = createStatusLoader({
      request: () => api(path),
      apply: result => {
        if (!initialDone) {
          initialDone = true;
          setRefreshing(false);
        }
        if (result.kind === "success") {
          const data = result.status || {};
          const list = Array.isArray(data.tickets) ? data.tickets : [];
          const total = typeof data.total === "number" ? data.total : list.length;
          const offset = typeof data.offset === "number" ? data.offset : (view === "list" ? page * pageSize : 0);
          if (view === "list" && page > 0 && list.length === 0 && total > 0) {
            setPage(Math.max(0, Math.ceil(total / pageSize) - 1));
            return;
          }
          const snapshot = {
            queryKey,
            view,
            tickets: list,
            total,
            offset,
            hasMore: typeof data.has_more === "boolean" ? data.has_more : offset + list.length < total,
            doneTotal: typeof data.done_total === "number" ? data.done_total : null,
            counts: data.counts || null,
            sources: Array.isArray(data.sources) ? data.sources : null,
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
  const running = new Set(progress.keys());

  function choose(next) {
    setView(next);
    setPage(0);
    try { localStorage.setItem(viewKey, next); } catch { /* The choice lasts for this visit. */ }
    if (typeof document !== "undefined") document.documentElement.scrollTop = 0;
  }

  function changeFilters(next) {
    const filters = { source, quick, ...next };
    setSource(filters.source);
    setQuick(filters.quick);
    setPage(0);
    saveFilters(filters);
  }

  function goToPage(next) {
    const maxPage = Math.max(0, pagination.totalPages - 1);
    setPage(Math.min(maxPage, Math.max(0, next)));
    if (typeof document !== "undefined") document.documentElement.scrollTop = 0;
  }

  const isLoaded = controlled ? loaded : fetchedLoaded;
  const pageError = controlled ? error : fetchedError;
  const activeFetched = controlled
    ? null
    : (fetched.queryKey === queryKey ? fetched : (viewCacheRef.current.get(queryKey) || fetched));
  const showRefreshing = !controlled && isLoaded && refreshing;

  let counts;
  let sources;
  let boardTickets;
  let boardDoneTotal;
  let listJobs;
  let pagination;
  let hasAnyJobs;

  if (controlled) {
    const all = tickets;
    counts = quickCounts(all, source, running);
    sources = sourcesOf(all);
    const shown = filterJobs(all, { source, quick }, running);
    boardTickets = shown;
    boardDoneTotal = undefined;
    const ordered = newestFirst(shown);
    const total = ordered.length;
    const maxPage = Math.max(0, Math.ceil(total / pageSize) - 1);
    const currentPage = Math.min(page, maxPage);
    const offset = currentPage * pageSize;
    listJobs = ordered.slice(offset, offset + pageSize);
    pagination = paginationOf({ total, offset, count: listJobs.length, pageSize });
    hasAnyJobs = all.length > 0;
  } else {
    const activeList = activeFetched.tickets;
    counts = activeFetched.counts || quickCounts(activeList, source, running);
    sources = activeFetched.sources || sourcesOf(activeList);
    boardTickets = activeList;
    boardDoneTotal = activeFetched.view === "board" ? activeFetched.doneTotal : undefined;
    const orderedList = newestFirst(activeList);
    listJobs = activeFetched.view === "list" ? orderedList : orderedList.slice(0, pageSize);
    pagination = paginationOf({
      total: activeFetched.total,
      offset: activeFetched.view === "list" ? activeFetched.offset : 0,
      count: listJobs.length,
      pageSize,
      hasMore: activeFetched.view === "list" ? activeFetched.hasMore : activeFetched.total > listJobs.length,
    });
    const totalFromCounts = activeFetched.counts
      ? Object.values(activeFetched.counts).reduce((sum, n) => sum + (n || 0), 0)
      : 0;
    hasAnyJobs = Boolean(source || quick) || activeFetched.total > 0 || activeList.length > 0 || totalFromCounts > 0 || sources.length > 0;
  }

  const canRun = role !== "viewer";
  const shownCount = view === "board" ? boardTickets.length : listJobs.length;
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
        ? <JobBoard tickets={boardTickets} running={running} progress={progress} doneTotal={boardDoneTotal} onViewList={() => choose("list")} />
        : <JobList jobs={listJobs} running={running} pagination={pagination} onPrev={() => goToPage(page - 1)} onNext={() => goToPage(page + 1)} />)}
    </div>}
  </div>;
}
