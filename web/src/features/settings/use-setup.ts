import { useQuery } from "@connectrpc/connect-query";
import { SetupService, type Setup } from "@/gen/jidoka/v1/setup_pb";
import { errorText, pollEvery, useRetry, useRevalidating } from "@/api/query";
import { sentence } from "@/shared/settings";

const pollMillis = 10_000;

export function setupOf(reply: { setup?: Setup }): Setup {
  if (!reply.setup) throw new Error("The control plane sent no setup.");
  return reply.setup;
}

export function useSetup() {
  const query = useQuery(SetupService.method.getSetup, {}, { select: setupOf, refetchInterval: pollEvery(pollMillis) });
  const { retry, retrying } = useRetry(query.refetch);
  const refreshing = useRevalidating(query.isFetching);
  return {
    setup: query.data ?? null,
    loadError: sentence(errorText(query.error)),
    refreshing,
    retrying,
    retry,
  };
}
