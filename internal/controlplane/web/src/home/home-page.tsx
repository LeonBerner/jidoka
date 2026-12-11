import { useMemo } from "react";
import { useQuery } from "@connectrpc/connect-query";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Skeleton } from "@/components/ui/skeleton";
import { UserRole } from "@/gen/jidoka/v1/identity_pb";
import { JobService, JobState } from "@/gen/jidoka/v1/jobs_pb";
import type { Runner } from "@/gen/jidoka/v1/runners_pb";
import type { SetupCheck } from "@/gen/jidoka/v1/setup_pb";
import { useNow } from "../display";
import type { InboxItem } from "../inbox";
import { runningJobs } from "../jobs";
import { errorText } from "../query";
import { Composer } from "./composer";
import { detailIds, headline, homeJobs, homeSections, lineRequest } from "./home";
import { NeedsYou } from "./needs-you";
import { OnTheLine, ShippedToday } from "./on-the-line";
import { SideColumn } from "./side-column";
import { useJobDetails } from "./use-job-details";

const noProblems: SetupCheck[] = [];

type HomePageProps = {
  inbox: { items: InboxItem[]; loaded: boolean; error: string; retrying: boolean };
  fleet: { runners: Runner[]; loaded: boolean; error: string };
  setup?: SetupCheck[];
  role?: UserRole;
  onRefresh?: () => unknown;
};

// HomePage answers what waits on the person signed in and what is running:
// the composer to start a job, what needs them, what is on the line and what
// shipped today, with the fleet, the week and the next automations beside.
// The app shell loads the inbox, the setup's problems and the fleet, so the
// nav count and Needs you never disagree. Home reads the line itself, and the
// runs of the jobs it shows.
export function HomePage({ inbox, fleet, setup = noProblems, role = UserRole.ADMIN, onRefresh }: HomePageProps) {
  const line = useQuery(JobService.method.listJobs, lineRequest);
  const now = useNow(Boolean(line.data?.jobs.some(job => job.state === JobState.RUNNING)));
  const jobs = useMemo(() => homeJobs({ setup, inbox: inbox.items, line: line.data?.jobs, now }), [setup, inbox.items, line.data, now]);
  const { details, loading } = useJobDetails(detailIds(jobs));
  const running = useMemo(() => runningJobs(fleet.runners), [fleet.runners]);
  const { needsYou, onTheLine, shippedToday } = homeSections(jobs, { details, loading, running });
  const lineLoaded = line.data !== undefined;
  const lineError = errorText(line.error);
  const error = inbox.error || lineError;

  return <div data-page="home" className="mx-auto flex w-full max-w-(--size-page) min-w-0 flex-col gap-6 px-4 pt-6 pb-12 md:px-8">
    <header className="flex flex-col gap-1">
      <p className="text-xs text-text-tertiary">{new Date(now).toLocaleDateString(undefined, { weekday: "long", month: "long", day: "numeric" })}</p>
      <h1 className="text-lg font-medium text-balance">
        {inbox.loaded && lineLoaded ? headline(jobs.needsYou.length, onTheLine.total, jobs.setup.length) : error ? "Home" : <><span className="sr-only">Home</span><Skeleton shape="title" className="w-2/3" /></>}
      </h1>
    </header>
    {error && <ErrorBanner message={error} onRetry={() => { onRefresh?.(); if (lineError) line.refetch(); }} retrying={inbox.retrying || (line.isError && line.isFetching)} />}
    <div className="grid min-w-0 items-start gap-8 xl:grid-cols-[minmax(0,1fr)_20rem]">
      <div className="flex min-w-0 flex-col gap-8">
        {role !== UserRole.VIEWER && <Composer isAdmin={role === UserRole.ADMIN} />}
        {!inbox.error && <NeedsYou rows={needsYou} loaded={inbox.loaded} role={role} now={now} />}
        {!lineError && <OnTheLine section={onTheLine} loaded={lineLoaded} now={now} />}
        {!lineError && <ShippedToday section={shippedToday} loaded={lineLoaded} now={now} />}
      </div>
      <SideColumn fleet={fleet} now={now} />
    </div>
  </div>;
}
