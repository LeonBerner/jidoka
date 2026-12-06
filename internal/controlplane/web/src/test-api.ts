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
import { create, fromJson, toJson, type DescMessage, type DescMethodUnary, type DescService, type JsonObject, type MessageInitShape, type MessageShape } from "@bufbuild/protobuf";
import { onTestFinished, vi } from "vitest";
import { JobState, JobListView, ListJobsRequestSchema, ListJobsResponseSchema, type Job } from "@/gen/jidoka/v1/jobs_pb";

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
// method (a read is a GET), the address, the signal that aborts it, the name of
// the method it was made to, and that name with its service's, as Service/Method.
export type Call<I extends DescMessage = DescMessage> = { procedure: string; label: string; request: MessageShape<I>; wire: JsonObject; http: string; url: string; signal: AbortSignal | null | undefined };

// What a handler answers with: the reply, or what it is made from, or a Response
// for a failure. It may take its time.
type Answer<O extends DescMessage> = MessageInitShape<O> | Response;
export type Handler<I extends DescMessage, O extends DescMessage> = (request: MessageShape<I>, call: Call<I>) => Answer<O> | Promise<Answer<O>>;

// Every service the app's generated clients expose, read from the generated
// descriptors, so a service added to the API is known here without a list to keep.
const generated = import.meta.glob<Record<string, unknown>>("./gen/jidoka/v1/*_pb.ts", { eager: true });
const isService = (value: unknown): value is DescService => typeof value === "object" && value !== null && (value as { kind?: unknown }).kind === "service";
const services = Object.values(generated).flatMap(module => Object.values(module).filter(isService));
const methods = new Map<string, { method: DescMethodUnary; label: string }>(services.flatMap(service => service.methods.filter((method): method is DescMethodUnary => method.methodKind === "unary").map(method => [`/api/${service.typeName}/${method.name}`, { method, label: `${service.name}/${method.name}` }] as const)));

// mockApi puts a fake control plane in place of fetch for the test. What it
// cannot answer fails the test, naming what was asked: a call to an address
// that is no method of any service, a request its method's schema rejects (the
// message names the field), a handler that throws and a reply its schema
// rejects. The app is answered with an error meanwhile, and the failure
// surfaces on the next calls() or writes() and again when the test ends. A call
// to a method with no handler is answered with an internal error that says which.
export function mockApi() {
  const handlers = new Map<DescMethodUnary, Handler<DescMessage, DescMessage>>();
  const received = new Map<DescMethodUnary, Call[]>();
  const everyCall: Call[] = [];
  const problems: string[] = [];

  const surface = () => {
    if (problems.length) throw new Error(`mockApi could not answer the app:\n${problems.map(problem => `  ${problem}`).join("\n")}`);
  };
  onTestFinished(surface);
  const fail = (code: string, problem: string) => {
    problems.push(problem);
    return connectFailure(code, problem);
  };

  vi.stubGlobal("fetch", async (input: string | URL | Request, init: RequestInit = {}) => {
    const url = String(input);
    const known = methods.get(url.split("?")[0]);
    if (!known) return fail("internal", `unexpected call to ${url}: no method of any service`);
    const { method, label } = known;
    let call: Call;
    try {
      const wire: JsonObject = init.body
        ? JSON.parse(typeof init.body === "string" ? init.body : new TextDecoder().decode(init.body as BufferSource))
        : JSON.parse(new URL(url, "http://localhost").searchParams.get("message") ?? "{}");
      call = { procedure: method.name, label, request: fromJson(method.input, wire), wire, http: init.method ?? "GET", url, signal: init.signal };
    } catch (error) {
      return fail("invalid_argument", `${label} was sent a request its schema rejects: ${error instanceof Error ? error.message : error}`);
    }
    received.set(method, [...(received.get(method) ?? []), call]);
    everyCall.push(call);
    const handler = handlers.get(method);
    if (!handler) return connectFailure("internal", `no handler for ${method.name}`);
    try {
      const answer = await handler(call.request, call);
      return answer instanceof Response ? answer : connectReply(toJson(method.output, create(method.output, answer)));
    } catch (error) {
      return fail("internal", `the handler for ${label} failed: ${error instanceof Error ? error.message : error}`);
    }
  });

  const api = {
    // on answers method with handler, in place of any it had.
    on<I extends DescMessage, O extends DescMessage>(method: DescMethodUnary<I, O>, handler: Handler<I, O>) {
      handlers.set(method as DescMethodUnary, handler as unknown as Handler<DescMessage, DescMessage>);
      return api;
    },
    // calls are those made to method, oldest first.
    calls<I extends DescMessage>(method: DescMethodUnary<I>): Call<I>[] {
      surface();
      return (received.get(method as DescMethodUnary) ?? []) as Call<I>[];
    },
    // writes are the calls that change something, as [Service/Method, message], oldest first.
    writes: () => {
      surface();
      return everyCall.filter(call => call.http !== "GET").map(call => [call.label, call.wire] as const);
    },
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
