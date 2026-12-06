import { useCallback, useState, type ChangeEvent } from "react";
import { useQuery } from "@connectrpc/connect-query";
import { keepPreviousData } from "@tanstack/react-query";
import { ErrorBanner } from "@/components/ui/error-banner";
import { SegmentedControl } from "@/components/ui/segmented-control";
import { Select } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { UserRole } from "@/gen/jidoka/v1/identity_pb";
import { InsightsService } from "@/gen/jidoka/v1/insights_pb";
import { availableRepos, dashboardEmptyState, ranges, statsView, tabs } from "../dashboard";
import { errorText, pollEvery, useRetry, useRevalidating } from "../query";
import { DashboardEmpty } from "./dashboard-empty";
import { ModelsTab } from "./models-tab";
import { OverviewTab } from "./overview-tab";
import { SpendingTab } from "./spending-tab";

const refreshMillis = 15_000;
const rangeOptions = ranges.map(range => ({ value: range, label: `${range} days` }));

// useStats loads InsightsService.GetStats for a range and repository, then again every
// 15 seconds in the background. Each range and repository is a read of its own,
// so going back to one shows its last numbers at once. A change of range keeps
// the last numbers on screen, marked as refreshing, until the new ones arrive.
function useStats(days: number, repo: string) {
  const answer = useQuery(InsightsService.method.getStats, { days, repository: repo }, { placeholderData: keepPreviousData, refetchInterval: pollEvery(refreshMillis), select: statsView });
  const { retry, retrying } = useRetry(answer.refetch);
  const refreshing = useRevalidating(answer.isFetching, `${days}|${repo}`);
  return { stats: answer.data ?? null, error: errorText(answer.error), refreshing, retrying, retry };
}

// DashboardPage is how the line runs: what merged, what ran, what it cost,
// over 7, 14 or 30 days, for every repository or one.
export function DashboardPage({ role = UserRole.ADMIN }: { role?: UserRole }) {
  const canRun = role !== UserRole.VIEWER;
  const [days, setDays] = useState(14);
  const [repo, setRepo] = useState("");
  const [tab, setTab] = useState("overview");
  const { stats, error, refreshing, retrying, retry } = useStats(days, repo);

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
          ? <Select className="w-52 max-sm:w-full" value={repo} onChange={(event: ChangeEvent<HTMLSelectElement>) => setRepo(event.target.value)} aria-label="Repository">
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
