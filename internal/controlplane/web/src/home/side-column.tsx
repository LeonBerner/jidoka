import type { ReactNode } from "react";
import { useQuery } from "@connectrpc/connect-query";
import { Skeleton } from "@/components/ui/skeleton";
import { TextLink } from "@/components/ui/text-link";
import { AutomationService } from "@/gen/jidoka/v1/automations_pb";
import { InsightsService } from "@/gen/jidoka/v1/insights_pb";
import type { Runner } from "@/gen/jidoka/v1/runners_pb";
import { formatDueAt, formatNextDue } from "../automations";
import { errorText, pollEvery } from "../query";
import { fleetFigures, statsRequest, upNext, weekFigures } from "./home";

// A schedule's next run changes only when it fires, which starts a job, so
// the automations are asked again once a minute rather than every second.
const automationsPollMillis = 60_000;

// Glance is one block of the side column: a heading, the page it sums up,
// and numbers. While they load it holds their place; when they fail it says so.
function Glance({ id, title, href, link, loading, error, children }: { id: string; title: string; href: string; link: string; loading: boolean; error: string; children?: ReactNode }) {
  return <section aria-labelledby={id} aria-busy={loading || undefined} className="flex min-w-0 flex-col gap-3 rounded-container border border-border-subtle bg-background-surface p-4">
    <div className="flex items-baseline gap-3">
      <h2 id={id} className="text-base font-medium">{title}</h2>
      <TextLink href={href} className="ml-auto text-sm">{link}</TextLink>
    </div>
    {loading && <div className="flex flex-col gap-2"><Skeleton /><Skeleton /></div>}
    {!loading && error && <p className="text-sm text-(--status-stopped-fg)">{error}</p>}
    {!loading && !error && children}
  </section>;
}

// FigureRow is one number: what it is, its value, and optionally a fuller
// form of it for a tooltip.
type FigureRow = [term: ReactNode, value: ReactNode, title?: string];

// Figures is a block's numbers, each named on the left and set on the right.
function Figures({ label, rows }: { label: string; rows: FigureRow[] }) {
  return <dl aria-label={label} className="m-0 grid grid-cols-[minmax(0,1fr)_auto] gap-x-3 gap-y-2 text-sm">
    {rows.map(([term, value, title], index) => <div key={index} className="col-span-2 grid grid-cols-subgrid items-baseline">
      <dt className="min-w-0 truncate text-text-secondary">{term}</dt>
      <dd className="m-0 text-right text-text-primary tabular-nums" title={title}>{value}</dd>
    </div>)}
  </dl>;
}

// SideColumn sums up what Home's lists leave out: the fleet, the last seven
// days, and the automations a schedule starts next. Numbers only.
export function SideColumn({ fleet, now }: { fleet: { runners: Runner[]; loaded: boolean; error: string }; now: number }) {
  const stats = useQuery(InsightsService.method.getStats, statsRequest);
  const automations = useQuery(AutomationService.method.listAutomations, {}, { refetchInterval: pollEvery(automationsPollMillis) });
  const runners = fleetFigures(fleet.runners, now);
  const runnerRows: FigureRow[] = [["Busy", `${runners.busy} of ${runners.total}`]];
  if (runners.notResponding.length) runnerRows.push(["Not responding", <span className="text-(--status-stopped-fg)">{runners.notResponding.join(", ")}</span>]);
  const week = stats.data && weekFigures(stats.data);
  const next = upNext(automations.data?.automations);

  return <aside aria-label="At a glance" className="flex min-w-0 flex-col gap-3">
    <Glance id="home-runners" title="Runners" href="#/runners" link="All runners" loading={!fleet.loaded && !fleet.error} error={fleet.error}>
      {runners.total
        ? <Figures label="Runners" rows={runnerRows} />
        : <p className="text-sm text-text-secondary">No runner has connected yet.</p>}
    </Glance>
    <Glance id="home-week" title="Last 7 days" href="#/insights" link="Insights" loading={stats.isPending && !stats.isError} error={errorText(stats.error)}>
      {week && <Figures label="Last 7 days" rows={[
        ["Merged without a person", week.handsFree],
        ["Success rate", week.successRate],
        ["Median time to merge", week.timeToMerge],
        ["Spend", week.spend],
      ]} />}
    </Glance>
    <Glance id="home-up-next" title="Up next" href="#/automations" link="Automations" loading={automations.isPending && !automations.isError} error={errorText(automations.error)}>
      {next.length
        ? <Figures label="Up next" rows={next.map((automation): FigureRow => [<span className="font-mono">{automation.name}</span>, formatNextDue(automation.nextDue, now), formatDueAt(automation.nextDue, automation.spec?.timezone)])} />
        : <p className="text-sm text-text-secondary">No automation runs on a schedule.</p>}
    </Glance>
  </aside>;
}
