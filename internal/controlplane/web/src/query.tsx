// How the app holds what the control plane says: one QueryClient for every
// screen, so a read is cached under its call and a write refreshes every read
// it may have changed.
import { type DescMessage, type DescMethodUnary, type DescService, type MessageInitShape, type MessageShape } from "@bufbuild/protobuf";
import { createConnectQueryKey, TransportProvider, useMutation, useTransport, type UseMutationOptions } from "@connectrpc/connect-query";
import { focusManager, MutationCache, QueryCache, QueryClient, QueryClientProvider, useQueryClient } from "@tanstack/react-query";
import { useCallback, useState, type ReactNode } from "react";
import { describeError, SignedOutError, transport } from "./client";

// A read that was answered a moment ago is shown at once and asked again in the
// background whenever a screen opens, because the control plane changes under
// us: runs finish, runners come and go. So nothing is fresh (staleTime 0). Jobs
// are kept current by the streams in live.ts, and the fleet, the automations,
// the setup and a queued job on screen through refetchInterval on their own
// query.
// Unused answers are kept for five minutes, long enough to go Jobs, a job and
// back, or between Settings pages, and short enough that a screen opened after
// a long absence starts from a skeleton and not from yesterday. A failed read
// is not retried: the screen says so with a Retry button, and a polled one asks
// again on its next turn.
const gcTime = 5 * 60_000;

// answersSignedOut is the meta of a mutation that is refused for lack of a
// sign-in by design, such as signing in with a token that is no good: the
// refusal is its answer, not a sign-out.
export const answersSignedOut = { answersSignedOut: true };

// What each cache was told to do on a sign-out, for a screen that signs out by itself.
const signOuts = new WeakMap<QueryClient, () => void>();

// createQueryClient makes the cache for one run of the app. onSignedOut is told,
// once per failed call, that the control plane no longer knows the caller. A
// sign-out is never a message for a screen to show, so it is routed here, and no
// screen has to know which of its calls may raise it.
export function createQueryClient(onSignedOut: () => void): QueryClient {
  const routeSignedOut = (failure: unknown) => {
    if (failure instanceof SignedOutError) onSignedOut();
  };
  const client = new QueryClient({
    queryCache: new QueryCache({ onError: routeSignedOut }),
    mutationCache: new MutationCache({ onError: (failure, _variables, _result, mutation) => { if (!mutation.meta?.answersSignedOut) routeSignedOut(failure); } }),
    defaultOptions: { queries: { retry: false, staleTime: 0, gcTime }, mutations: { retry: false } },
  });
  signOuts.set(client, onSignedOut);
  return client;
}

// useEndSession is what a screen calls when it signs the person out itself:
// revoking the session this browser holds, or the token it signed in with. It
// does what a refused call does.
export function useEndSession() {
  const client = useQueryClient();
  return useCallback(() => signOuts.get(client)?.(), [client]);
}

// refetchOnWindowFocus makes every screen that is open ask again when the
// person comes back to the window, as well as to the tab, which is all the
// library listens for.
export function refetchOnWindowFocus() {
  focusManager.setEventListener(onFocus => {
    const listener = () => onFocus();
    window.addEventListener("visibilitychange", listener);
    window.addEventListener("focus", listener);
    return () => {
      window.removeEventListener("visibilitychange", listener);
      window.removeEventListener("focus", listener);
    };
  });
}

// DataProvider is the Connect transport and the cache, for everything under it.
export function DataProvider({ client, children }: { client: QueryClient; children: ReactNode }) {
  return <TransportProvider transport={transport}>
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  </TransportProvider>;
}

// errorText is what to tell a person about a failed call, or "" when nothing
// failed or the failure was a sign-out, which createQueryClient has routed to
// the sign-in screen already.
export function errorText(failure: unknown): string {
  if (!failure || failure instanceof SignedOutError) return "";
  return describeError(failure);
}

// pollEvery is a refetchInterval: ask again every millis. A query that was
// refused for lack of a sign-in stops. Only what no stream announces is polled:
// the fleet, the automations, the setup, and why a queued job on screen waits,
// which turns on the runners (job/use-job.ts). Every other read of a job is
// made when live.ts hears that it changed.
export function pollEvery(millis: number) {
  return ({ state }: { state: { error: unknown } }): number | false => state.error instanceof SignedOutError ? false : millis;
}

// Reads is what a write may have changed: every read of a service, or every
// read of one method.
export type Reads = DescService | DescMethodUnary;

// keyOf is the key of every read in reads, whatever it asks. Pass it to
// invalidateQueries to refresh them all. The cardinality is spelled out, since a
// key without it matches no filter that names one (connect-query-es#449). The
// overloads of createConnectQueryKey take a method or a service, not either, but
// the function tells them apart itself, by their kind.
export function keyOf(reads: Reads) {
  return createConnectQueryKey({ schema: reads as DescMethodUnary, cardinality: "finite" });
}

// A WriteOptions is what useMutation takes, and the reads the write may have
// changed. They default to every read of the method's own service.
export type WriteOptions<I extends DescMessage, O extends DescMessage> = UseMutationOptions<I, O> & { invalidates?: Reads[] };

// useWrite runs a method that changes something. When it succeeds, every read
// it may have changed is asked again, and the write is pending until the reads
// on screen have answered, so a screen never shows the old state next to a
// finished action. Where a write's answer is the new state itself, put it in the
// cache with useSeed and pass `invalidates: []`.
export function useWrite<I extends DescMessage, O extends DescMessage>(method: DescMethodUnary<I, O>, { invalidates = [method.parent], onSuccess, ...options }: WriteOptions<I, O> = {}) {
  const client = useQueryClient();
  return useMutation(method, {
    ...options,
    onSuccess: async (...settled) => {
      await Promise.all(invalidates.map(reads => client.invalidateQueries({ queryKey: keyOf(reads) })));
      await onSuccess?.(...settled);
    },
  });
}

// useSeed stores a reply as the answer to a read, for a write whose own answer
// is what the read would show. A read still on its way is cancelled first, so
// an answer that was true before the write cannot land over it.
export function useSeed() {
  const client = useQueryClient();
  const transport = useTransport();
  return async <I extends DescMessage, O extends DescMessage>(method: DescMethodUnary<I, O>, input: MessageInitShape<I>, answer: MessageShape<O>) => {
    const queryKey = createConnectQueryKey({ schema: method, input, transport, cardinality: "finite" });
    await client.cancelQueries({ queryKey });
    client.setQueryData(queryKey, answer);
  };
}

// useRevalidating says an answer is being refreshed because a screen just opened
// it, as a Refreshing mark should show, and not because a poll asked again, which
// should change nothing on screen. identity names what the screen shows, so a
// change of it, such as a new filter, starts over.
export function useRevalidating(fetching: boolean, identity = ""): boolean {
  const [settled, setSettled] = useState<string | null>(null);
  if (!fetching && settled !== identity) setSettled(identity);
  return fetching && settled !== identity;
}

// useRetry is the Retry button of an error banner: ask again, and say so until
// the answer is back. A poll asking again is not a retry, so it is kept apart
// from the query's own fetching state.
export function useRetry(refetch: () => Promise<unknown>) {
  const [retrying, setRetrying] = useState(false);
  const retry = useCallback(async () => {
    setRetrying(true);
    try {
      await refetch();
    } finally {
      setRetrying(false);
    }
  }, [refetch]);
  return { retry, retrying };
}
