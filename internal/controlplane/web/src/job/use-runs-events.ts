import { create } from "@bufbuild/protobuf";
import { callUnaryMethod, createConnectQueryKey, useTransport } from "@connectrpc/connect-query";
import { useCallback } from "react";
import { useQueries, useQueryClient, type QueryFunctionContext, type UseQueryResult } from "@tanstack/react-query";
import type { Transport } from "@connectrpc/connect";
import type { Run } from "@/gen/jidoka/v1/jobs_pb";
import { ListRunEventsResponseSchema, RunService, type ListRunEventsResponse, type RunEvent } from "@/gen/jidoka/v1/runs_pb";
import { errorText } from "../query";

const eventPage = 128;

export function eventsKey(transport: Transport, runId: string) {
  return createConnectQueryKey({ schema: RunService.method.listRunEvents, input: { runId }, transport, cardinality: "finite" });
}

// When an earlier page brought events, the empty page that ends the read must
// not discard them.
async function fetchEvents(transport: Transport, runId: string, { client, queryKey, signal }: QueryFunctionContext<ReturnType<typeof eventsKey>>): Promise<ListRunEventsResponse> {
  const held = client.getQueryData<ListRunEventsResponse>(queryKey);
  const pages = [held?.events ?? []];
  let cursor = held?.nextCursor ?? 0n;
  for (;;) {
    const page = await callUnaryMethod(transport, RunService.method.listRunEvents, { runId, afterCursor: cursor }, { signal });
    if (!page.events.length && held && pages.length === 1 && page.nextCursor === cursor) return held;
    pages.push(page.events);
    cursor = page.nextCursor;
    if (page.events.length !== eventPage) return create(ListRunEventsResponseSchema, { events: pages.flat(), nextCursor: cursor });
  }
}

export function useRunsEvents(runs: Run[] = []) {
  const client = useQueryClient();
  const transport = useTransport();
  // A stable combine keeps eventsByRun the same object until an answer changes.
  const ids = runs.map(run => run.id).join(" ");
  const combine = useCallback((results: UseQueryResult<ListRunEventsResponse>[]) => {
    const eventsByRun: Record<string, RunEvent[]> = {};
    let error = "";
    (ids ? ids.split(" ") : []).forEach((id, index) => {
      const events = results[index].data?.events;
      if (events) eventsByRun[id] = events;
      error = errorText(results[index].error) || error;
    });
    return { eventsByRun, error };
  }, [ids]);
  const { error, eventsByRun } = useQueries({
    queries: runs.map(run => ({
      queryKey: eventsKey(transport, run.id),
      queryFn: (context: QueryFunctionContext<ReturnType<typeof eventsKey>>) => fetchEvents(transport, run.id, context),
      structuralSharing: false,
    })),
    combine,
  });
  const retry = () => Promise.all(runs.map(run => client.refetchQueries({ queryKey: eventsKey(transport, run.id), exact: true, predicate: query => query.state.status === "error" })));

  return { eventsByRun, error, retry };
}
