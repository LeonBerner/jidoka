// The one Connect transport to the control plane's API. Every call the app makes
// goes through it, by way of the query client in query.tsx, so the types it
// reads are the ones generated from api/jidoka/v1.
import { Code, ConnectError, type Transport } from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-web";

// SignedOutError says the control plane no longer knows the caller, so the app
// shows the sign-in screen.
export class SignedOutError extends Error {
  constructor() {
    super("Sign in to continue.");
    this.name = "SignedOutError";
  }
}

// Methods with no side effects are GETs, so a read can be cached and a fixture
// can match it by URL.
const connectTransport = createConnectTransport({ baseUrl: "/api", useHttpGet: true });

function signedOutOnUnauthenticated(failure: unknown): never {
  throw ConnectError.from(failure).code === Code.Unauthenticated ? new SignedOutError() : failure;
}

// An error thrown from a Connect interceptor is wrapped in a ConnectError, so
// the mapping from Unauthenticated to SignedOutError wraps the transport, and a
// caller can still ask `failure instanceof SignedOutError`.
export const transport: Transport = {
  ...connectTransport,
  unary: (...call) => connectTransport.unary(...call).catch(signedOutOnUnauthenticated),
};

// describeError is what to tell a person about a failed call: the server's own
// words, without the "[code]" a Connect error puts in front of them.
export function describeError(failure: unknown): string {
  if (failure instanceof ConnectError) return failure.rawMessage;
  return failure instanceof Error ? failure.message : String(failure);
}
