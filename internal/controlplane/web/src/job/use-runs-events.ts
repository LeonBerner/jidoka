import { create } from "@bufbuild/protobuf";
import { callUnaryMethod, createConnectQueryKey, useTransport } from "@connectrpc/connect-query";
import { useQueries, useQueryClient, type QueryFunctionContext } from "@tanstack/react-query";
import type { Transport } from "@connectrpc/connect";
import type { Run } from "@/gen/jidoka/v1/jobs_pb";
import { ListRunEventsResponseSchema, RunService, type ListRunEventsResponse, type RunEvent } from "@/gen/jidoka/v1/runs_pb";
import { errorText } from "../query";

const eventPage = 128;

// eventsKey is the key of a run's events, every one from its first. The
// cached answer under it is a ListRunEvents reply asked from the start, grown
// as the run goes on: all the events so far, and the cursor to ask for the next
// from. live.ts asks for it again when the run says it sent more.
export function eventsKey(transport: Transport, runId: string) {
  return createConnectQueryKey({ schema: RunService.method.listRunEvents, input: { runId }, transport, cardinality: "finite" });
}

// fetchEvents asks for the events a run has sent since the last answer, and
// returns them after the ones already held. A run's events never change once
// sent, so only the new ones are asked for, and with the cursor of the last
// answer, not from the start: a log of thousands of lines is not fetched again
// each time. A page that came back full means more are waiting, so the
// next page is asked for at once, and each page shows as it arrives. When the
// first page has nothing new, the answer held stays as it is. When an earlier
// page did bring events, the empty page that ends the read must not discard
// them.
async function fetchEvents(transport: Transport, runId: string, { client, queryKey, signal }: QueryFunctionContext<ReturnType<typeof eventsKey>>): Promise<ListRunEventsResponse> {
  const held = client.getQueryData<ListRunEventsResponse>(queryKey);
  let events = held?.events ?? [];
  let cursor = held?.nextCursor ?? 0n;
  let grew = false;
  for (;;) {
    const page = await callUnaryMethod(transport, RunService.method.listRunEvents, { runId, afterCursor: cursor }, { signal });
    if (!page.events.length && held && !grew && page.nextCursor === cursor) return held;
    events = [...events, ...page.events];
    grew ||= page.events.length > 0;
    cursor = page.nextCursor;
    const grown = create(ListRunEventsResponseSchema, { events, nextCursor: cursor });
    if (page.events.length !== eventPage) return grown;
    client.setQueryData(queryKey, grown);
  }
}

// useRunsEvents reads events for every run in one logical execution. A run's
// events are read when it is shown and again each time the job's stream says the
// run sent more, so a run that ended has had its last events read by the notice
// of its end. A read that failed is asked again by retry. The events of a run
// already read are kept, so coming back to a job, or a continuation run starting
// after a gate, shows its earlier log at once.
export function useRunsEvents(runs: Run[] = []) {
  const client = useQueryClient();
  const transport = useTransport();
  const { error, loaded, eventsByRun } = useQueries({
    queries: runs.map(run => ({
      queryKey: eventsKey(transport, run.id),
      queryFn: (context: QueryFunctionContext<ReturnType<typeof eventsKey>>) => fetchEvents(transport, run.id, context),
      structuralSharing: false,
    })),
    combine: results => {
      const eventsByRun: Record<string, RunEvent[]> = {};
      let error = "";
      runs.forEach((run, index) => {
        eventsByRun[run.id] = results[index].data?.events ?? [];
        error = errorText(results[index].error) || error;
      });
      return { eventsByRun, error, loaded: runs.length > 0 && results.every(result => result.data !== undefined) };
    },
  });
  const retry = () => Promise.all(runs.map(run => client.refetchQueries({ queryKey: eventsKey(transport, run.id), exact: true, predicate: query => query.state.status === "error" })));

  return { eventsByRun, error, loaded, retry };
}
