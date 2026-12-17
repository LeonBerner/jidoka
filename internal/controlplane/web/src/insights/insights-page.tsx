import { useCallback, useState, type ChangeEvent } from "react";
import { useQuery } from "@connectrpc/connect-query";
import { keepPreviousData } from "@tanstack/react-query";
import { Plus, RotateCcw } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Code } from "@/components/ui/code";
import { EmptyState } from "@/components/ui/empty-state";
import { ErrorBanner } from "@/components/ui/error-banner";
import { SegmentedControl } from "@/components/ui/segmented-control";
import { Select } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Stat, StatGrid } from "@/components/ui/stat";
import { TextLink } from "@/components/ui/text-link";
import { UserRole } from "@/gen/jidoka/v1/identity_pb";
import { InsightsService } from "@/gen/jidoka/v1/insights_pb";
import { SetupService } from "@/gen/jidoka/v1/setup_pb";
import { errorText, useRetry, useRevalidating } from "../query";
import { statsView } from "../stats";
import { AgreementTable } from "./agreement-table";
import { agreementRows, figureLabels, firstRange, insightsView, projects, ranges, widerDays, type Empty, type InsightsView, type Range } from "./insights";
import { ModelsTable } from "./models-table";
import { RunsChart } from "./runs-chart";

const rangeOptions = ranges.map(days => ({ value: days, label: `${days} days` }));
const longestRange = ranges[ranges.length - 1];

// useInsights also reads twice the range, to know the days before it. Both are
// read again when a job changes (live.ts). A change of range or project keeps
// the last numbers on screen, marked as updating, until the new ones arrive.
function useInsights(days: Range, project: string) {
  const wide = widerDays(days);
  const options = { placeholderData: keepPreviousData, select: statsView };
  const range = useQuery(InsightsService.method.getStats, { days, repository: project }, options);
  // Not skipToken: connect-query's comes from another copy of query-core than
  // react-query's, which does not know it and calls it as the read.
  const wider = useQuery(InsightsService.method.getStats, { days: wide ?? 0, repository: project }, { ...options, enabled: wide !== undefined });
  const { retry, retrying } = useRetry(() => Promise.all([range.refetch(), wide && wider.refetch()]));
  const updating = useRevalidating(range.isFetching || wider.isFetching, `${days}|${project}`);
  const stats = range.data;
  return {
    stats,
    view: stats && insightsView(stats, wide && !wider.isError ? wider.data : null),
    error: errorText(range.error) || errorText(wider.error),
    updating: Boolean(stats) && updating,
    retry,
    retrying,
  };
}

export function InsightsPage({ role = UserRole.ADMIN }: { role?: UserRole }) {
  const [days, setDays] = useState<Range>(firstRange);
  const [project, setProject] = useState("");
  const { stats, view, error, updating, retry, retrying } = useInsights(days, project);
  // The setup is an admin's to read. Without it the rows leave out auto-merge.
  const setup = useQuery(SetupService.method.getSetup, {}, { enabled: role === UserRole.ADMIN });
  const verdicts = stats ? agreementRows(stats, setup.data?.setup?.projects) : [];
  const loading = !view && !error;
  const choices = projects(stats, project);
  const reset = useCallback(() => {
    setProject("");
    setDays(longestRange);
  }, []);

  return <div data-page="insights" className="mx-auto flex w-full max-w-(--size-page) min-w-0 flex-col gap-6 px-4 pt-6 pb-12 md:px-8">
    <header className="flex flex-wrap items-end justify-between gap-x-4 gap-y-3">
      <div className="flex min-w-0 flex-col gap-1">
        <div className="flex items-baseline gap-3">
          <h1 className="text-lg font-medium text-balance">Insights</h1>
          {updating && <span role="status" aria-label="Updating Insights" data-refresh className="text-xs text-text-tertiary">Updating</span>}
        </div>
        {view?.empty !== "workspace" && <p data-range className="text-sm text-text-secondary">
          Last {days} days, {project || "all projects"}{widerDays(days) ? "" : ", with no earlier period to compare"}
        </p>}
      </div>
      <div className="flex min-w-0 flex-wrap items-center gap-2 max-sm:w-full">
        {choices.length > 0
          ? <Select className="w-52 max-sm:w-full" value={project} onChange={(event: ChangeEvent<HTMLSelectElement>) => setProject(event.target.value)} aria-label="Project">
            <option value="">All projects</option>
            {choices.map(name => <option key={name} value={name}>{name}</option>)}
          </Select>
          : loading && <Skeleton data-project-skeleton shape="control" className="w-52 max-sm:w-full" />}
        {view?.empty !== "workspace" && <SegmentedControl label="Range" options={rangeOptions} value={days} onChange={setDays} />}
      </div>
    </header>
    {error && <ErrorBanner message={error} onRetry={retry} retrying={retrying} />}
    {view?.empty
      ? <InsightsEmpty kind={view.empty} project={project} days={days} canRun={role !== UserRole.VIEWER} onReset={reset} />
      : (view || loading) && <div data-insights aria-busy={loading || undefined} data-refreshing={updating || undefined}
        className="flex min-w-0 flex-col gap-6 transition-opacity duration-(--duration-medium) ease-standard data-refreshing:opacity-70">
        {loading && <span role="status" className="sr-only">Loading Insights</span>}
        <Figures view={view} />
        <RunsChart days={view?.chart ?? []} loading={loading} empty={view && !view.chart.some(day => day.succeeded + day.failed) ? `No runs ended in the last ${view.days} days` : undefined} />
        <AgreementTable rows={verdicts} loading={loading} empty={view && !verdicts.some(row => row.verdicts) ? `No person has answered a merge gate verdict from the last ${view.days} days` : undefined} />
        <ModelsTable rows={view?.models ?? []} loading={loading} empty={view && !view.models.length ? `No agent step ran in the last ${view.days} days` : undefined} />
      </div>}
  </div>;
}

// While they load, each figure keeps its label and holds its place, so the row
// does not move when they arrive.
function Figures({ view }: { view?: InsightsView }) {
  const line = "h-(--text-xs--line-height)";
  return <StatGrid label="Figures">
    {view
      ? view.figures.map(figure => <Stat key={figure.label} label={figure.label} value={figure.value} title={figure.title} detail={<>
        {view.comparison === "pending" && <Skeleton className={`${line} w-2/3`} />}
        {figure.change && <span data-change className="block text-text-secondary">{figure.change}</span>}
        <span className="block">{figure.basis}</span>
      </>} />)
      : figureLabels.map(label => <Stat key={label} label={label} value={<Skeleton className="h-(--text-lg--line-height) w-16" />} detail={<Skeleton className={`${line} w-3/4`} />} />)}
  </StatGrid>;
}

// A workspace with no jobs yet gets the action that starts one. A range or
// project that matched nothing gets the way back to every project over the
// longest range.
function InsightsEmpty({ kind, project, days, canRun, onReset }: { kind: Empty; project: string; days: Range; canRun: boolean; onReset: () => void }) {
  if (kind === "workspace") {
    return <EmptyState title="No jobs yet" figure="jobs"
      action={canRun && <Button asChild variant="primary"><a href="#/new"><Plus aria-hidden="true" />New job</a></Button>}>
      <p>Jobs finished, success rate, merges without a person and spend show here once jobs run.</p>
    </EmptyState>;
  }
  const canReset = Boolean(project) || days < longestRange;
  return <EmptyState title={project ? "No jobs match these filters" : `No jobs in the last ${days} days`}
    action={canReset && <Button onClick={onReset}><RotateCcw aria-hidden="true" />Reset filters</Button>}>
    <p>{project
      ? <>No jobs ran for <Code>{project}</Code> in the last {days} days.</>
      : <>No jobs ran in the last {days} days. Older jobs are still in <TextLink href="#/jobs">Jobs</TextLink>.</>}</p>
  </EmptyState>;
}
