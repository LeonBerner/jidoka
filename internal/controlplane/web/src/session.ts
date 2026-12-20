// Who is signed in, as two reads: whether the control plane knows this browser,
// and, once it does, who it is. Signed out means that the first read says no.
// So a call that is refused for lack of a sign-in ends the session by writing
// that answer. Every screen that read for the person drops out with it.
import { createConnectQueryKey, useQuery } from "@connectrpc/connect-query";
import { matchQuery, type QueryClient } from "@tanstack/react-query";
import { useCallback } from "react";
import { AuthMethod, IdentityService, type GetAuthStatusResponse } from "@/gen/jidoka/v1/identity_pb";
import { errorText } from "./query";

// Until the control plane says how to sign in, token sign-in is offered, so a
// failed check still leaves a way in.
const defaultMethods: Pick<GetAuthStatusResponse, "methods"> = { methods: [AuthMethod.TOKEN] };

const authStatusKey = createConnectQueryKey({ schema: IdentityService.method.getAuthStatus, cardinality: "finite" });

// Everything the cache held but the session is forgotten, so the next person never
// sees what the last one loaded. It is safe to repeat, since several calls can be
// refused at once.
export function endSession(client: QueryClient) {
  client.setQueriesData<GetAuthStatusResponse>({ queryKey: authStatusKey }, status => status && { ...status, authenticated: false });
  client.removeQueries({ predicate: query => !matchQuery({ queryKey: authStatusKey }, query) });
}

// useSession asks who is signed in. checking is true until the first answers
// come, about the session and then about the person. So a person who is signed
// in never sees the sign-in screen flash by. me is set once the person is known.
//
// error says why asking failed. After that, Retry asks again behind the sign-in
// screen. A sign-in calls Retry too, to learn who it signed in.
export function useSession() {
  // The session lasts until a sign-out says otherwise, so it is never stale.
  const status = useQuery(IdentityService.method.getAuthStatus, {}, { staleTime: Infinity });
  const authenticated = status.data?.authenticated === true;
  const who = useQuery(IdentityService.method.getMe, {}, { staleTime: Infinity, enabled: authenticated });
  const { refetch: askStatus } = status;
  const { refetch: askWho, isError: whoFailed } = who;
  const retry = useCallback(async () => {
    await Promise.all([askStatus(), whoFailed ? askWho() : undefined]);
  }, [askStatus, askWho, whoFailed]);
  const firstAsk = (query: { isPending: boolean; errorUpdateCount: number }) => query.isPending && query.errorUpdateCount === 0;
  return {
    checking: firstAsk(status) || (authenticated && firstAsk(who)),
    me: authenticated ? who.data : undefined,
    methods: status.data?.methods ?? defaultMethods.methods,
    proxyRefusal: status.data?.proxyRefusal ?? "",
    error: errorText(status.error) || errorText(who.error),
    retry,
  };
}
