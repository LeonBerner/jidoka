import { useQuery } from "@connectrpc/connect-query";
import { SetupService } from "@/gen/jidoka/v1/setup_pb";
import { errorText, pollEvery, useRetry, useRevalidating } from "@/api/query";
import { sentence } from "@/shared/settings";
import { setupOf } from "@/shared/setup";

const pollMillis = 10_000;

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
