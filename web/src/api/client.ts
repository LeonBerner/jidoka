import { Code, ConnectError, type Transport } from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-web";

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

// Connect wraps an error thrown from an interceptor in a ConnectError. So the
// mapping from Unauthenticated to SignedOutError wraps the transport, and a
// caller can still ask `failure instanceof SignedOutError`.
export const transport: Transport = {
  ...connectTransport,
  unary: (...call) => connectTransport.unary(...call).catch(signedOutOnUnauthenticated),
};

// A second try of the same call gives the same refusal.
export const refusedByState = (failure: unknown) => failure instanceof ConnectError && failure.code === Code.FailedPrecondition;

export function describeError(failure: unknown): string {
  if (failure instanceof ConnectError) return failure.rawMessage;
  return failure instanceof Error ? failure.message : String(failure);
}
