import { useCallback, useState } from "react";
import type { RunQueue, Runner } from "@/gen/jidoka/v1/runners_pb";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Skeleton } from "@/components/ui/skeleton";
import { UserRole } from "@/gen/jidoka/v1/identity_pb";
import { fleetSummary, queueLine, stalled } from "./fleet";
import { QueueWarnings } from "./queue-warnings";
import { RunnerList } from "./runner-list";
import { RunnersEmpty } from "./runners-empty";
import { RunnersSkeleton } from "./runners-skeleton";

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
  onChange?: () => Promise<void> | void;
  onSignedOut?: () => void;
};

// RunnersPage is every runner the control plane has heard from, what each is
// doing, and why queued runs are waiting when they are. The shell loads the
// runners; onChange asks it again.
export function RunnersPage({ runners = [], queue, loaded, error, role = UserRole.ADMIN, now, onChange, onSignedOut }: RunnersPageProps) {
  const [retrying, setRetrying] = useState(false);
  const retry = useCallback(async () => {
    if (!onChange) return;
    setRetrying(true);
    try {
      await onChange();
    } finally {
      setRetrying(false);
    }
  }, [onChange]);
  const canRemove = role === UserRole.ADMIN;
  const loading = !loaded && !error;

  return <div data-page="runners" className="flex flex-col gap-6 px-4 pt-6 pb-12 md:px-8">
    <header className="flex flex-col gap-1">
      <h1 className="text-lg font-semibold text-balance">Runners</h1>
      <Summary runners={runners} queue={queue} loading={loading} now={now} />
    </header>
    {error && <ErrorBanner message={error} onRetry={onChange ? retry : undefined} retrying={retrying} />}
    <QueueWarnings runners={runners} queue={queue} now={now} />
    {loading && <RunnersSkeleton />}
    {loaded && !runners.length && <RunnersEmpty isAdmin={canRemove} />}
    {runners.length > 0 && <RunnerList runners={runners} canRemove={canRemove} now={now} onChange={onChange} onSignedOut={onSignedOut} />}
  </div>;
}
