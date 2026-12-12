import { useQuery } from "@connectrpc/connect-query";
import { EmptyState } from "@/components/ui/empty-state";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Skeleton } from "@/components/ui/skeleton";
import { EvalService } from "@/gen/jidoka/v1/evals_pb";
import { UserRole } from "@/gen/jidoka/v1/identity_pb";
import { FactoryChanges } from "../factory/factory-changes";
import { FactoryPage } from "../factory/page";
import { errorText, pollEvery, useRetry } from "../query";
import { sentence } from "../settings";
import { EvalDetail } from "./eval-detail";
import { evalPollMillis, isRunning, shownName } from "./evals";
import { PastEvals } from "./past-evals";

function EvalsSkeleton() {
  return <div data-evals-skeleton role="status" aria-busy="true" className="flex flex-col gap-2">
    <span className="sr-only">Loading evals</span>
    <Skeleton shape="block" />
    {[0, 1, 2].map(row => <Skeleton key={row} shape="row" />)}
  </div>;
}

function NoEvals() {
  return <EmptyState title="No evals yet" figure="evals">
    <p>An eval replays past jobs with a candidate factory, such as your edits not yet reloaded, and compares what each replay does with what its job did on the live factory. Edit the factory directory, then choose Run eval.</p>
  </EmptyState>;
}

// EvalsPage is where a change to the factory is tried on past jobs before it
// is reloaded: the factory directory's changes, with Run eval, then the eval
// the address names, or else the newest that runs, or else the newest, then
// the evals before it. It asks again every evalPollMillis while one runs.
export function EvalsPage({ role = UserRole.ADMIN, name }: { role?: UserRole; name?: string }) {
  const listed = useQuery(EvalService.method.listEvals, {}, {
    refetchInterval: query => query.state.data?.evals.some(isRunning) ? pollEvery(evalPollMillis)(query) : false,
  });
  const { retry, retrying } = useRetry(listed.refetch);
  const error = sentence(errorText(listed.error));
  const evals = listed.data?.evals ?? [];
  const shown = shownName(evals, name);
  const others = evals.filter(item => item.name !== shown);

  return <FactoryPage page="evals" title="Evals" sub={<p>Try a change to the factory on past jobs before you reload it</p>}>
    <FactoryChanges role={role} />
    {error && <ErrorBanner message={error} onRetry={retry} retrying={retrying} />}
    {!listed.data && !listed.error && <EvalsSkeleton />}
    {listed.data && !shown && <NoEvals />}
    {shown && <EvalDetail key={shown} name={shown} />}
    {others.length > 0 && <PastEvals title={name ? "Other evals" : "Past evals"} evals={others} />}
  </FactoryPage>;
}
