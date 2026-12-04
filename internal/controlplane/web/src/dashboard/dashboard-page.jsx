import { useCallback, useEffect, useRef, useState } from "react";
import { ErrorBanner } from "@/components/ui/error-banner";
import { SegmentedControl } from "@/components/ui/segmented-control";
import { Select } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { api, SignedOutError } from "../api.js";
import { availableRepos, dashboardEmptyState, ranges, statsPath, tabs } from "../dashboard.js";
import { DashboardEmpty } from "./dashboard-empty.jsx";
import { ModelsTab } from "./models-tab.jsx";
import { OverviewTab } from "./overview-tab.jsx";
import { SpendingTab } from "./spending-tab.jsx";

const refreshMillis = 15_000;
const rangeOptions = ranges.map(range => ({ value: range, label: `${range} days` }));

// useStats loads /api/v1/stats for a range and repository, then again every
// 15 seconds in the background. A change of range keeps the last numbers on
// screen, marked as refreshing, until the new ones arrive.
function useStats(days, repo, onSignedOut) {
  const [stats, setStats] = useState(null);
  const [error, setError] = useState("");
  const [refreshing, setRefreshing] = useState(false);
  const [retrying, setRetrying] = useState(false);
  const hasStatsRef = useRef(false);
  const reloadRef = useRef(null);

  useEffect(() => {
    let stopped = false;
    let timer;
    let controller;
    const load = async ({ background = false } = {}) => {
      window.clearTimeout(timer);
      timer = undefined;
      controller?.abort();
      const current = new AbortController();
      controller = current;
      if (!background && hasStatsRef.current) setRefreshing(true);
      try {
        const reply = await api(statsPath(days, repo), { signal: current.signal });
        if (stopped || controller !== current) return;
        hasStatsRef.current = true;
        setStats(reply);
        setError("");
      } catch (failure) {
        if (stopped || controller !== current || failure.name === "AbortError") return;
        if (failure instanceof SignedOutError) { onSignedOut(); return; }
        setError(failure.message);
      } finally {
        if (!stopped && controller === current) setRefreshing(false);
      }
      if (!stopped && controller === current) timer = window.setTimeout(() => load({ background: true }), refreshMillis);
    };
    reloadRef.current = load;
    load({ background: false });
    return () => { stopped = true; reloadRef.current = null; controller?.abort(); window.clearTimeout(timer); };
  }, [days, repo, onSignedOut]);

  const retry = useCallback(async () => {
    if (!reloadRef.current) return;
    setRetrying(true);
    try {
      await reloadRef.current({ background: false });
    } finally {
      setRetrying(false);
    }
  }, []);

  return { stats, error, refreshing, retrying, retry };
}

// DashboardPage is how the line runs: what merged, what ran, what it cost,
// over 7, 14 or 30 days, for every repository or one.
export function DashboardPage({ role = "admin", onSignedOut }) {
  const canRun = role !== "viewer";
  const [days, setDays] = useState(14);
  const [repo, setRepo] = useState("");
  const [tab, setTab] = useState("overview");
  const { stats, error, refreshing, retrying, retry } = useStats(days, repo, onSignedOut);

  const resetFilters = useCallback(() => {
    setRepo("");
    setDays(ranges[ranges.length - 1]);
  }, []);

  const loading = !stats && !error;
  const repos = availableRepos(stats, repo);
  const showRefreshing = Boolean(stats && refreshing);
  const emptyState = dashboardEmptyState(stats, { repo });
  const workspaceEmpty = emptyState === "workspace";

  return <div className="flex min-w-0 flex-col gap-6 px-4 pt-6 pb-12 md:px-8">
    <header className="flex flex-wrap items-center justify-between gap-x-4 gap-y-3">
      <div className="flex items-baseline gap-3">
        <h1 className="text-lg font-semibold text-balance">Dashboard</h1>
        {showRefreshing && <span role="status" aria-label="Refreshing Dashboard" data-refresh className="text-xs text-text-tertiary">Updating</span>}
      </div>
      <div className="flex min-w-0 flex-wrap items-center gap-2 max-sm:w-full">
        {repos.length > 0
          ? <Select className="w-52 max-sm:w-full" value={repo} onChange={event => setRepo(event.target.value)} aria-label="Repository">
            <option value="">All repositories</option>
            {repos.map(name => <option key={name} value={name}>{name}</option>)}
          </Select>
          : loading && <Skeleton data-repo-skeleton shape="control" className="w-52 max-sm:w-full" />}
        {!workspaceEmpty && <SegmentedControl label="Time range" options={rangeOptions} value={days} onChange={setDays} />}
      </div>
    </header>
    {error && <ErrorBanner message={error} onRetry={retry} retrying={retrying} />}
    {stats && workspaceEmpty
      ? <DashboardEmpty kind="workspace" repo={repo} days={days} canRun={canRun} onReset={resetFilters} />
      : (stats || loading) && <Tabs value={tab} onValueChange={setTab} className="flex min-w-0 flex-col">
        <TabsList aria-label="Dashboard sections">
          {tabs.map(([key, label]) => <TabsTrigger key={key} value={key}>{label}</TabsTrigger>)}
        </TabsList>
        {tabs.map(([key]) => <TabsContent key={key} value={key} data-tab={key} data-refreshing={showRefreshing || undefined}
          aria-busy={loading || undefined}
          className="flex min-w-0 flex-col gap-6 transition-opacity duration-(--duration-medium) ease-standard data-refreshing:opacity-70">
          {loading && <span role="status" className="sr-only">Loading the dashboard</span>}
          {emptyState === "filtered"
            ? <DashboardEmpty kind="filtered" repo={repo} days={days} canRun={canRun} onReset={resetFilters} />
            : <>
              {key === "overview" && <OverviewTab stats={stats} loading={loading} />}
              {key === "models" && <ModelsTab stats={stats} loading={loading} />}
              {key === "spending" && <SpendingTab stats={stats} loading={loading} days={days} />}
            </>}
        </TabsContent>)}
      </Tabs>}
  </div>;
}
