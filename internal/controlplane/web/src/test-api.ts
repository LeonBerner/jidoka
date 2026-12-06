// The control plane's Connect API as a test sees it: a stand-in for fetch that
// answers each method from the handler the test gave it, with the request
// parsed by the method's input schema and the reply checked against its
// output. Not a test file, so Vitest does not run it.
//
//   const api = mockApi()
//     .on(JobService.method.getJob, ({ jobId }) => ({ job: job({ id: jobId }) }))
//     .on(JobService.method.cancelJob, () => connectFailure("failed_precondition", "job has already ended"));
//   ...
//   expect(api.calls(JobService.method.cancelJob).map(call => call.wire)).toStrictEqual([{ jobId: "j_1" }]);
//
// A server-streaming method is answered with a stream that stays open until the
// app closes it, so a screen that listens to one needs nothing set up. A test
// that wants to say something on it reaches for it once the app has opened it:
//
//   await eventually(() => expect(api.streams(JobService.method.watchJobs)).toHaveLength(1));
//   api.streams(JobService.method.watchJobs)[0].push({ jobId: "j_1" });
import { create, fromJson, toJson, type DescMessage, type DescMethodServerStreaming, type DescMethodUnary, type DescService, type JsonObject, type MessageInitShape, type MessageShape } from "@bufbuild/protobuf";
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
type Known = { method: DescMethodUnary | DescMethodServerStreaming; label: string };
const methods = new Map<string, Known>(services.flatMap(service => service.methods.filter((method): method is DescMethodUnary | DescMethodServerStreaming => method.methodKind === "unary" || method.methodKind === "server_streaming").map(method => [`/api/${service.typeName}/${method.name}`, { method, label: `${service.name}/${method.name}` }] as const)));

// A frame of a Connect stream: a flag byte (2 marks the last), the length of the
// message as four big-endian bytes, then the message as JSON.
function frame(flag: number, message: unknown): Uint8Array {
  const json = new TextEncoder().encode(JSON.stringify(message));
  const bytes = new Uint8Array(5 + json.length);
  bytes[0] = flag;
  new DataView(bytes.buffer).setUint32(1, json.length);
  bytes.set(json, 5);
  return bytes;
}

// messageOf is the JSON of the one framed message a stream is opened with.
function messageOf(body: BodyInit | null | undefined): JsonObject {
  const bytes = body instanceof Uint8Array ? body : new Uint8Array(body as ArrayBuffer);
  const length = new DataView(bytes.buffer, bytes.byteOffset).getUint32(1);
  return JSON.parse(new TextDecoder().decode(bytes.subarray(5, 5 + length)));
}

// A Stream is one server stream the app opened: the request it was opened with,
// and a way to say something on it, end it and fail it, as the control plane
// would. open is false once it has ended, failed or been closed by the app.
export type Stream<I extends DescMessage = DescMessage, O extends DescMessage = DescMessage> = {
  call: Call<I>;
  readonly open: boolean;
  push(message: MessageInitShape<O>): void;
  end(): void;
  fail(code: string, message: string): void;
};

// mockApi puts a fake control plane in place of fetch for the test. What it
// cannot answer fails the test, naming what was asked: a call to an address
// that is no method of any service, a request its method's schema rejects (the
// message names the field), a handler that throws and a reply its schema
// rejects. The app is answered with an error meanwhile, and the failure
// surfaces on the next calls() or writes() and again when the test ends. A call
// to a method with no handler is answered with an internal error that says which.
export function mockApi() {
  const handlers = new Map<DescMethodUnary, Handler<DescMessage, DescMessage>>();
  const refusals = new Map<DescMethodServerStreaming, (request: MessageShape<DescMessage>) => Response | undefined>();
  const received = new Map<DescMethodUnary | DescMethodServerStreaming, Call[]>();
  const opened = new Map<DescMethodServerStreaming, Stream[]>();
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
      const wire: JsonObject = method.methodKind === "server_streaming"
        ? messageOf(init.body)
        : init.body
        ? JSON.parse(typeof init.body === "string" ? init.body : new TextDecoder().decode(init.body as BufferSource))
        : JSON.parse(new URL(url, "http://localhost").searchParams.get("message") ?? "{}");
      call = { procedure: method.name, label, request: fromJson(method.input, wire), wire, http: init.method ?? "GET", url, signal: init.signal };
    } catch (error) {
      return fail("invalid_argument", `${label} was sent a request its schema rejects: ${error instanceof Error ? error.message : error}`);
    }
    received.set(method, [...(received.get(method) ?? []), call]);
    if (method.methodKind === "server_streaming") return openStream(method, call, init.signal);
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

  function openStream(method: DescMethodServerStreaming, call: Call, signal: AbortSignal | null | undefined): Response {
    const refused = refusals.get(method)?.(call.request);
    if (refused) return refused;
    let controller!: ReadableStreamDefaultController<Uint8Array>;
    const body = new ReadableStream<Uint8Array>({ start: started => { controller = started; } });
    const stream: Stream & { isOpen: boolean } = {
      call,
      isOpen: true,
      get open() { return this.isOpen; },
      push(message) {
        if (!this.isOpen) throw new Error(`${call.label} is no longer open`);
        controller.enqueue(frame(0, toJson(method.output, create(method.output, message))));
      },
      end() {
        controller.enqueue(frame(2, {}));
        controller.close();
        this.isOpen = false;
      },
      fail(code, message) {
        controller.enqueue(frame(2, { error: { code, message } }));
        controller.close();
        this.isOpen = false;
      },
    };
    signal?.addEventListener("abort", () => {
      if (!stream.isOpen) return;
      stream.isOpen = false;
      controller.error(new DOMException("This operation was aborted", "AbortError"));
    });
    opened.set(method, [...(opened.get(method) ?? []), stream]);
    return new Response(body, { status: 200, headers: { "Content-Type": "application/connect+json" } });
  }

  const api = {
    // on answers method with handler, in place of any it had.
    on<I extends DescMessage, O extends DescMessage>(method: DescMethodUnary<I, O>, handler: Handler<I, O>) {
      handlers.set(method as DescMethodUnary, handler as unknown as Handler<DescMessage, DescMessage>);
      return api;
    },
    // refuse answers each stream opened to method with answer, a failure from
    // connectFailure, in place of opening it. The stream is not opened, so it
    // is not among streams.
    refuse<I extends DescMessage>(method: DescMethodServerStreaming<I>, answer: (request: MessageShape<I>) => Response | undefined) {
      refusals.set(method as DescMethodServerStreaming, answer as (request: MessageShape<DescMessage>) => Response | undefined);
      return api;
    },
    // calls are those made to method, oldest first. A stream is one call.
    calls<I extends DescMessage>(method: DescMethodUnary<I> | DescMethodServerStreaming<I>): Call<I>[] {
      surface();
      return (received.get(method as DescMethodUnary) ?? []) as Call<I>[];
    },
    // streams are those the app opened to method, oldest first, each one to say
    // something on, end or fail. They stay open until a test ends them or the
    // app closes them.
    streams<I extends DescMessage, O extends DescMessage>(method: DescMethodServerStreaming<I, O>): Stream<I, O>[] {
      surface();
      return (opened.get(method as DescMethodServerStreaming) ?? []) as unknown as Stream<I, O>[];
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
