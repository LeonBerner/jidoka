import { create, fromJson, toJson, type DescMessage, type DescMethodServerStreaming, type DescMethodUnary, type DescService, type JsonObject, type MessageInitShape, type MessageShape } from "@bufbuild/protobuf";
import { onTestFinished, vi } from "vitest";
import { JobGroup, JobState, JobListView, ListJobsRequestSchema, ListJobsResponseSchema, type Job } from "@/gen/tsune/v1/jobs_pb";

export function connectReply(message: unknown = {}): Response {
  return new Response(JSON.stringify(message), { status: 200, headers: { "Content-Type": "application/json" } });
}

const statuses: Record<string, number> = { unauthenticated: 401, permission_denied: 403, not_found: 404, failed_precondition: 400, invalid_argument: 400, already_exists: 409, internal: 500 };

export function connectFailure(code: string, message: string): Response {
  return new Response(JSON.stringify({ code, message }), { status: statuses[code] ?? 500, headers: { "Content-Type": "application/json" } });
}

export type Call<I extends DescMessage = DescMessage> = { procedure: string; label: string; request: MessageShape<I>; wire: JsonObject; http: string; url: string; signal: AbortSignal | null | undefined };

type Answer<O extends DescMessage> = MessageInitShape<O> | Response;
export type Handler<I extends DescMessage, O extends DescMessage> = (request: MessageShape<I>, call: Call<I>) => Answer<O> | Promise<Answer<O>>;

const generated = import.meta.glob<Record<string, unknown>>("../gen/tsune/v1/*_pb.ts", { eager: true });
const isService = (value: unknown): value is DescService => typeof value === "object" && value !== null && (value as { kind?: unknown }).kind === "service";
const services = Object.values(generated).flatMap(module => Object.values(module).filter(isService));
type Known = { method: DescMethodUnary | DescMethodServerStreaming; label: string };
const methods = new Map<string, Known>(services.flatMap(service => service.methods.filter((method): method is DescMethodUnary | DescMethodServerStreaming => method.methodKind === "unary" || method.methodKind === "server_streaming").map(method => [`/api/${service.typeName}/${method.name}`, { method, label: `${service.name}/${method.name}` }] as const)));

function frame(flag: number, message: unknown): Uint8Array {
  const json = new TextEncoder().encode(JSON.stringify(message));
  const bytes = new Uint8Array(5 + json.length);
  bytes[0] = flag;
  new DataView(bytes.buffer).setUint32(1, json.length);
  bytes.set(json, 5);
  return bytes;
}

function messageOf(body: BodyInit | null | undefined): JsonObject {
  const bytes = body instanceof Uint8Array ? body : new Uint8Array(body as ArrayBuffer);
  const length = new DataView(bytes.buffer, bytes.byteOffset).getUint32(1);
  return JSON.parse(new TextDecoder().decode(bytes.subarray(5, 5 + length)));
}

export type Stream<I extends DescMessage = DescMessage, O extends DescMessage = DescMessage> = {
  call: Call<I>;
  readonly open: boolean;
  push(message: MessageInitShape<O>): void;
  end(): void;
  fail(code: string, message: string): void;
};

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
    on<I extends DescMessage, O extends DescMessage>(method: DescMethodUnary<I, O>, handler: Handler<I, O>) {
      handlers.set(method as DescMethodUnary, handler as unknown as Handler<DescMessage, DescMessage>);
      return api;
    },
    refuse<I extends DescMessage>(method: DescMethodServerStreaming<I>, answer: (request: MessageShape<I>) => Response | undefined) {
      refusals.set(method as DescMethodServerStreaming, answer as (request: MessageShape<DescMessage>) => Response | undefined);
      return api;
    },
    calls<I extends DescMessage>(method: DescMethodUnary<I> | DescMethodServerStreaming<I>): Call<I>[] {
      surface();
      return (received.get(method as DescMethodUnary) ?? []) as Call<I>[];
    },
    streams<I extends DescMessage, O extends DescMessage>(method: DescMethodServerStreaming<I, O>): Stream<I, O>[] {
      surface();
      return (opened.get(method as DescMethodServerStreaming) ?? []) as unknown as Stream<I, O>[];
    },
    writes: () => {
      surface();
      return everyCall.filter(call => call.http !== "GET").map(call => [call.label, call.wire] as const);
    },
  };
  return api;
}

export const listJobsFrom = (jobs: Job[]): Handler<typeof ListJobsRequestSchema, typeof ListJobsResponseSchema> => ({ repository, source, states, view, limit, offset, doneLimit }) => {
  const inRepository = jobs.filter(job => !repository || job.repository === repository);
  const inSource = inRepository.filter(job => !source || job.source === source);
  const matching = inSource.filter(job => !states.length || states.includes(job.state));
  const count = (...of: JobState[]) => inSource.filter(job => of.includes(job.state)).length;
  const { QUEUED, RUNNING, WAITING, PR_READY, DONE, FAILED, CANCELLED } = JobState;
  const counts = { queued: count(QUEUED), running: count(RUNNING), waiting: count(WAITING), done: count(DONE, PR_READY), failed: count(FAILED), needsPerson: inSource.filter(job => job.group === JobGroup.NEEDS_PERSON).length, cancelled: count(CANCELLED) };
  const sources = [...new Set(inRepository.map(job => job.source))];
  if (view === JobListView.BOARD) {
    const open = matching.filter(job => [QUEUED, RUNNING, WAITING, PR_READY].includes(job.state));
    const ended = matching.filter(job => !open.includes(job));
    const shown = [...open, ...ended.slice(0, doneLimit || 20)];
    return { jobs: shown, total: matching.length, limit: shown.length, hasMore: ended.length > (doneLimit || 20), doneTotal: ended.length, doneLimit: doneLimit || 20, counts, sources };
  }
  const page = matching.slice(offset, offset + (limit || matching.length));
  return { jobs: page, total: matching.length, limit, offset, hasMore: offset + page.length < matching.length, counts, sources };
};
