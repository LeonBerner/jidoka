// The one Connect transport to the control plane's API, and a typed client per
// service. Every call the app makes goes through a client here, so the types it
// reads are the ones generated from api/jidoka/v1.
import { Code, ConnectError, createClient, type Transport } from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-web";
import { AgentService } from "./gen/jidoka/v1/agents_pb";
import { AutomationService } from "./gen/jidoka/v1/automations_pb";
import { IdentityService } from "./gen/jidoka/v1/identity_pb";
import { InsightsService } from "./gen/jidoka/v1/insights_pb";
import { JobService } from "./gen/jidoka/v1/jobs_pb";
import { PipelineService } from "./gen/jidoka/v1/pipelines_pb";
import { RunnerService } from "./gen/jidoka/v1/runners_pb";
import { RunService } from "./gen/jidoka/v1/runs_pb";
import { SetupService } from "./gen/jidoka/v1/setup_pb";
import { TeamService } from "./gen/jidoka/v1/team_pb";
import { TokenService } from "./gen/jidoka/v1/tokens_pb";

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

export const agents = createClient(AgentService, transport);
export const automations = createClient(AutomationService, transport);
export const identity = createClient(IdentityService, transport);
export const insights = createClient(InsightsService, transport);
export const jobs = createClient(JobService, transport);
export const pipelines = createClient(PipelineService, transport);
export const runners = createClient(RunnerService, transport);
export const runs = createClient(RunService, transport);
export const setup = createClient(SetupService, transport);
export const team = createClient(TeamService, transport);
export const tokens = createClient(TokenService, transport);

// described waits for a call and, when it fails, throws an Error that holds the
// server's own words, for a status loader that keeps only a message. A sign-out
// passes through untouched, so the loader can still tell it apart.
export async function described<T>(call: Promise<T>): Promise<T> {
  try {
    return await call;
  } catch (failure) {
    throw failure instanceof SignedOutError ? failure : new Error(describeError(failure));
  }
}

// describeError is what to tell a person about a failed call: the server's own
// words, without the "[code]" a Connect error puts in front of them.
export function describeError(failure: unknown): string {
  if (failure instanceof ConnectError) return failure.rawMessage;
  return failure instanceof Error ? failure.message : String(failure);
}
