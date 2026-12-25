import { type DescMessage, type DescMethodUnary, type DescService, type MessageInitShape, type MessageShape } from "@bufbuild/protobuf";
import { createConnectQueryKey, TransportProvider, useMutation, useTransport, type UseMutationOptions } from "@connectrpc/connect-query";
import { focusManager, MutationCache, QueryCache, QueryClient, QueryClientProvider, useQueryClient } from "@tanstack/react-query";
import { useCallback, useState, type ReactNode } from "react";
import { describeError, SignedOutError, transport } from "./client";
import { sentence } from "@/shared/sentence";

// The control plane changes under us, so nothing is fresh (staleTime 0). A
// failed read is not retried: the screen shows a Retry button.
const gcTime = 5 * 60_000;

// answersSignedOut marks a mutation that the control plane refuses by design
// for lack of a sign-in. The refusal is its answer, not a sign-out.
export const answersSignedOut = { answersSignedOut: true };

const signOuts = new WeakMap<QueryClient, () => void>();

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

export function useEndSession() {
  const client = useQueryClient();
  return useCallback(() => signOuts.get(client)?.(), [client]);
}

// The library listens only for a return to the tab.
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

export function DataProvider({ client, children }: { client: QueryClient; children: ReactNode }) {
  return <TransportProvider transport={transport}>
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  </TransportProvider>;
}

export function errorText(failure: unknown): string {
  if (!failure || failure instanceof SignedOutError) return "";
  return describeError(failure);
}

export function pollEvery(millis: number) {
  return ({ state }: { state: { error: unknown } }): number | false => state.error instanceof SignedOutError ? false : millis;
}

export type Reads = DescService | DescMethodUnary;

// The cardinality is spelled out, since a key without it matches no filter
// that names one (connect-query-es#449).
export function keyOf(reads: Reads) {
  return createConnectQueryKey({ schema: reads as DescMethodUnary, cardinality: "finite" });
}

export type WriteOptions<I extends DescMessage, O extends DescMessage> = UseMutationOptions<I, O> & { invalidates?: Reads[] };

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

// A read still on its way is cancelled first, so an answer from before the
// write cannot land over it.
export function useSeed() {
  const client = useQueryClient();
  const transport = useTransport();
  return async <I extends DescMessage, O extends DescMessage>(method: DescMethodUnary<I, O>, input: MessageInitShape<I>, answer: MessageShape<O>) => {
    const queryKey = createConnectQueryKey({ schema: method, input, transport, cardinality: "finite" });
    await client.cancelQueries({ queryKey });
    client.setQueryData(queryKey, answer);
  };
}

export function useRevalidating(fetching: boolean, identity = ""): boolean {
  const [settled, setSettled] = useState<string | null>(null);
  if (!fetching && settled !== identity) setSettled(identity);
  return fetching && settled !== identity;
}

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

// busy is the key of the action still on its way. Pass onError for an error
// that shows somewhere other than error.
export function useAction<Key = string>() {
  const [busy, setBusy] = useState<Key | null>(null);
  const [error, setError] = useState("");
  async function run(key: Key, request: () => Promise<unknown>, onError: (reason: string) => void = setError): Promise<boolean> {
    setBusy(key);
    setError("");
    try {
      await request();
      return true;
    } catch (failure) {
      onError(sentence(errorText(failure)));
      return false;
    } finally {
      setBusy(null);
    }
  }
  return { busy, error, run, clearError: () => setError("") };
}
