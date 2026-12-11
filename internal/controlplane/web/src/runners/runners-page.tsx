import { useCallback, useId, useState } from "react";
import { useQuery } from "@connectrpc/connect-query";
import { Plus } from "lucide-react";
import type { MessageInitShape } from "@bufbuild/protobuf";
import { JobService, JobState, type ListJobsRequestSchema } from "@/gen/jidoka/v1/jobs_pb";
import type { RunQueue, Runner } from "@/gen/jidoka/v1/runners_pb";
import { Button } from "@/components/ui/button";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Skeleton } from "@/components/ui/skeleton";
import { UserRole } from "@/gen/jidoka/v1/identity_pb";
import { cardGrid } from "@/lib/utils";
import { fleetSummary, missingLabels, queueLine, stalled } from "./fleet";
import { QueueWarnings } from "./queue-warnings";
import { RunnerCard } from "./runner-card";
import { ConnectRunner, RunnersEmpty } from "./runners-empty";
import { RunnersSkeleton } from "./runners-skeleton";

// The queued jobs, which say the labels each needs, so a label no online
// runner has can link the jobs that wait for it.
const queuedRequest: MessageInitShape<typeof ListJobsRequestSchema> = { states: [JobState.QUEUED], limit: 100 };

// Summary is the fleet in one line: how many runners answer, how many of
// their slots hold work, and how long runs have waited for one. When no runner
// answers, the wait is the warning's to say.
function Summary({ runners, queue, loading, now }: { runners: Runner[]; queue?: RunQueue; loading: boolean; now?: number }) {
  const waiting = stalled(runners, queue, now) ? "" : queueLine(queue, now);
  return <p data-runners-sub className="min-h-(--text-sm--line-height) text-sm text-text-secondary tabular-nums">
    {runners.length > 0 && <>{fleetSummary(runners, now)}{waiting && `. ${waiting}`}</>}
    {!runners.length && loading && <Skeleton className="w-64" />}
  </p>;
}

type RunnersPageProps = {
  runners?: Runner[];
  queue?: RunQueue;
  loaded?: boolean;
  error?: string;
  role?: UserRole;
  now?: number;
  onRetry?: () => Promise<unknown> | void;
};

// RunnersPage is every runner the control plane has heard from as a card,
// why queued runs are waiting when they are, and how to add a runner. The
// shell loads the runners; onRetry asks again after a failure.
export function RunnersPage({ runners = [], queue, loaded, error, role = UserRole.ADMIN, now, onRetry }: RunnersPageProps) {
  const [retrying, setRetrying] = useState(false);
  const [adding, setAdding] = useState(false);
  const addingId = useId();
  const queued = useQuery(JobService.method.listJobs, queuedRequest, { enabled: missingLabels(queue).length > 0 });
  const retry = useCallback(async () => {
    if (!onRetry) return;
    setRetrying(true);
    try {
      await onRetry();
    } finally {
      setRetrying(false);
    }
  }, [onRetry]);
  const isAdmin = role === UserRole.ADMIN;
  const loading = !loaded && !error;

  return <div data-page="runners" className="flex flex-col gap-6 px-4 pt-6 pb-12 md:px-8">
    <header className="flex flex-wrap items-start justify-between gap-x-4 gap-y-3">
      <div className="flex min-w-0 flex-col gap-1">
        <h1 className="text-lg font-medium text-balance">Runners</h1>
        <Summary runners={runners} queue={queue} loading={loading} now={now} />
      </div>
      {runners.length > 0 && <Button aria-expanded={adding} aria-controls={addingId} onClick={() => setAdding(open => !open)}>
        <Plus aria-hidden="true" />Add a runner
      </Button>}
    </header>
    {error && <ErrorBanner message={error} onRetry={onRetry ? retry : undefined} retrying={retrying} />}
    <QueueWarnings runners={runners} queue={queue} queued={queued.data?.jobs} now={now} />
    {runners.length > 0 && adding && <section id={addingId} aria-label="Add a runner" className="flex max-w-(--size-prose) flex-col gap-3 rounded-container border border-border-subtle bg-background-surface p-4 text-base text-pretty text-text-secondary">
      <ConnectRunner isAdmin={isAdmin} />
    </section>}
    {loading && <RunnersSkeleton />}
    {loaded && !runners.length && <RunnersEmpty isAdmin={isAdmin} />}
    {runners.length > 0 && <ul aria-label="Runners" className={cardGrid}>
      {runners.map(runner => <RunnerCard key={runner.name} runner={runner} canRemove={isAdmin} now={now} />)}
    </ul>}
  </div>;
}
