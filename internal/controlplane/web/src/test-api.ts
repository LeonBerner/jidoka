// The control plane's Connect API as a test sees it: a stand-in for fetch that
// answers each method from the handler the test gave it, with the request
// parsed by the method's input schema and the reply checked against its
// output. Not a test file, so Vitest does not run it.
//
//   const api = mockApi()
//     .on(JobService.method.getJob, ({ jobId }) => ({ job: job({ id: jobId }) }))
//     .on(JobService.method.cancelJob, () => connectFailure("failed_precondition", "job has already ended"));
//   ...
//   expect(api.calls(JobService.method.cancelJob).map(call => call.wire)).toStrictEqual([{ jobId: "t_1" }]);
import { create, fromJson, toJson, type DescMessage, type DescMethodUnary, type JsonObject, type MessageInitShape, type MessageShape } from "@bufbuild/protobuf";
import { vi } from "vitest";
import { AgentService } from "@/gen/jidoka/v1/agents_pb";
import { AutomationService } from "@/gen/jidoka/v1/automations_pb";
import { IdentityService } from "@/gen/jidoka/v1/identity_pb";
import { InsightsService } from "@/gen/jidoka/v1/insights_pb";
import { JobService, JobState, JobListView, ListJobsRequestSchema, ListJobsResponseSchema, type Job } from "@/gen/jidoka/v1/jobs_pb";
import { PipelineService } from "@/gen/jidoka/v1/pipelines_pb";
import { RunnerService } from "@/gen/jidoka/v1/runners_pb";
import { RunService } from "@/gen/jidoka/v1/runs_pb";
import { SetupService } from "@/gen/jidoka/v1/setup_pb";
import { TeamService } from "@/gen/jidoka/v1/team_pb";
import { TokenService } from "@/gen/jidoka/v1/tokens_pb";

// connectReply answers a Connect call with message, written as protobuf JSON:
// camelCase names and RFC 3339 timestamps.
export function connectReply(message: unknown = {}): Response {
  return new Response(JSON.stringify(message), { status: 200, headers: { "Content-Type": "application/json" } });
}

const statuses: Record<string, number> = { unauthenticated: 401, permission_denied: 403, not_found: 404, failed_precondition: 400, invalid_argument: 400, already_exists: 409, internal: 500 };

// connectFailure answers a Connect call with an error, as the control plane
// does: an HTTP status that follows the code, and the code and message in JSON.
export function connectFailure(code: string, message: string): Response {
  return new Response(JSON.stringify({ code, message }), { status: statuses[code] ?? 500, headers: { "Content-Type": "application/json" } });
}

// A call the app made: its request, parsed by the method's input schema, and the
// message as the control plane got it, in protobuf JSON, where a field left at
// its default is not (so a call with no reason sends no reason). Also the HTTP
// method (a read is a GET), the address, the signal that aborts it, and the name
// of the method it was made to.
export type Call<I extends DescMessage = DescMessage> = { procedure: string; request: MessageShape<I>; wire: JsonObject; http: string; url: string; signal: AbortSignal | null | undefined };

// What a handler answers with: the reply, or what it is made from, or a Response
// for a failure. It may take its time.
type Answer<O extends DescMessage> = MessageInitShape<O> | Response;
export type Handler<I extends DescMessage, O extends DescMessage> = (request: MessageShape<I>, call: Call<I>) => Answer<O> | Promise<Answer<O>>;

const services = [AgentService, AutomationService, IdentityService, InsightsService, JobService, PipelineService, RunnerService, RunService, SetupService, TeamService, TokenService];
const methods = new Map<string, DescMethodUnary>(services.flatMap(service => service.methods.filter((method): method is DescMethodUnary => method.methodKind === "unary").map(method => [`/api/${service.typeName}/${method.name}`, method])));

// mockApi puts a fake control plane in place of fetch for the test. A call to a
// method with no handler fails the call, as an internal error that says which.
export function mockApi() {
  const handlers = new Map<DescMethodUnary, Handler<DescMessage, DescMessage>>();
  const received = new Map<DescMethodUnary, Call[]>();
  const everyCall: Call[] = [];

  vi.stubGlobal("fetch", async (input: string | URL | Request, init: RequestInit = {}) => {
    const url = String(input);
    const method = methods.get(url.split("?")[0]);
    if (!method) return connectFailure("internal", `unexpected ${url}`);
    const wire: JsonObject = init.body
      ? JSON.parse(typeof init.body === "string" ? init.body : new TextDecoder().decode(init.body as BufferSource))
      : JSON.parse(new URL(url, "http://localhost").searchParams.get("message") ?? "{}");
    const call: Call = { procedure: method.name, request: fromJson(method.input, wire), wire, http: init.method ?? "GET", url, signal: init.signal };
    received.set(method, [...(received.get(method) ?? []), call]);
    everyCall.push(call);
    const handler = handlers.get(method);
    if (!handler) return connectFailure("internal", `no handler for ${method.name}`);
    const answer = await handler(call.request, call);
    return answer instanceof Response ? answer : connectReply(toJson(method.output, create(method.output, answer)));
  });

  const api = {
    // on answers method with handler, in place of any it had.
    on<I extends DescMessage, O extends DescMessage>(method: DescMethodUnary<I, O>, handler: Handler<I, O>) {
      handlers.set(method as DescMethodUnary, handler as unknown as Handler<DescMessage, DescMessage>);
      return api;
    },
    // calls are those made to method, oldest first.
    calls<I extends DescMessage>(method: DescMethodUnary<I>): Call<I>[] {
      return (received.get(method as DescMethodUnary) ?? []) as Call<I>[];
    },
    // writes are the calls that change something, as [method name, message], oldest first.
    writes: () => everyCall.filter(call => call.http !== "GET").map(call => [call.procedure, call.wire] as const),
  };
  return api;
}

// listJobsFrom answers ListJobs from every job there is, as the API does: by the
// states and source asked for, as the board (the jobs that are not done, and
// the latest done ones up to doneLimit) or as a page of the list, with the
// counts and sources of the source's jobs.
//
//   mockApi().on(JobService.method.listJobs, listJobsFrom(jobs))
export const listJobsFrom = (jobs: Job[]): Handler<typeof ListJobsRequestSchema, typeof ListJobsResponseSchema> => ({ source, states, view, limit, offset, doneLimit }) => {
  const inSource = jobs.filter(job => !source || job.source === source);
  const matching = inSource.filter(job => !states.length || states.includes(job.state));
  const count = (...of: JobState[]) => inSource.filter(job => of.includes(job.state)).length;
  const { QUEUED, RUNNING, WAITING, PR_READY, DONE, FAILED, CANCELLED } = JobState;
  const counts = { queued: count(QUEUED), running: count(RUNNING), waiting: count(WAITING), done: count(DONE, PR_READY), failed: count(FAILED), needsPerson: count(PR_READY, WAITING), cancelled: count(CANCELLED) };
  const sources = [...new Set(jobs.map(job => job.source))];
  if (view === JobListView.BOARD) {
    const open = matching.filter(job => [QUEUED, RUNNING, WAITING, PR_READY].includes(job.state));
    const ended = matching.filter(job => !open.includes(job));
    const shown = [...open, ...ended.slice(0, doneLimit || 20)];
    return { jobs: shown, total: matching.length, limit: shown.length, hasMore: ended.length > (doneLimit || 20), doneTotal: ended.length, doneLimit: doneLimit || 20, counts, sources };
  }
  const page = matching.slice(offset, offset + (limit || matching.length));
  return { jobs: page, total: matching.length, limit, offset, hasMore: offset + page.length < matching.length, counts, sources };
};
