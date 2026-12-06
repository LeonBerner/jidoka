import { useQuery } from "@connectrpc/connect-query";
import { SetupService, type Setup } from "../gen/jidoka/v1/setup_pb";
import { errorText, pollEvery, useRetry, useRevalidating } from "../query";
import { sentence } from "../settings";

// How often the checklist is asked for again while a page that shows it is open.
const pollMillis = 10_000;

// setupOf is the Setup a reply carries. The control plane always sends one, so
// a reply without it is a fault worth showing.
export function setupOf(reply: { setup?: Setup }): Setup {
  if (!reply.setup) throw new Error("The control plane sent no setup.");
  return reply.setup;
}

// useSetup loads the checklist and the projects. Runners start and the app gets
// installed outside the app, so it asks again every few seconds while a page is
// open, and when the window comes back into focus. The shell reads the same
// answer for its nav, so a page and the nav never disagree.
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
