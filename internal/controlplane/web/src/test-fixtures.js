// What tests need to stand in for the control plane's Connect API: messages as
// the generated client hands them over, and replies as its transport reads
// them. Not a test file, so `node --test src/*.test.js` does not run it.
import { toJson } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";

// at is a protobuf Timestamp for an ISO string, a Date or milliseconds.
export function at(value) {
  return timestampFromMs(typeof value === "number" ? value : Date.parse(value instanceof Date ? value.toISOString() : value));
}

// A Runner message, with what the generated type fills in left empty.
export function runner({ lastContact, jobs = [], ...rest }) {
  return { name: "", kind: "", harnesses: [], labels: [], probed: false, slots: 0, ...rest, lastContact: lastContact === undefined ? undefined : at(lastContact), jobs: jobs.map(runnerJob) };
}

// A RunnerJob message.
export function runnerJob({ startedAt, stepStartedAt, ...rest }) {
  return { runId: "", jobId: "", title: "", step: "", action: "", pipeline: "", harness: "", model: "", agents: [], ...rest, startedAt: startedAt === undefined ? undefined : at(startedAt), stepStartedAt: stepStartedAt === undefined ? undefined : at(stepStartedAt) };
}

// A RunQueue message.
export function runQueue({ oldestQueuedAt, ...rest } = {}) {
  const { blocked = [], ...counts } = rest;
  return {
    waiting: 0,
    ...counts,
    blocked: blocked.map(wait => ({ harnesses: [], labels: [], waiting: 0, ...wait })),
    oldestQueuedAt: oldestQueuedAt === undefined ? undefined : at(oldestQueuedAt),
  };
}

// isListRunners matches the request the web app makes for the fleet.
export const isListRunners = url => String(url).startsWith("/api/jidoka.v1.RunnerService/ListRunners");

// connectReply answers a Connect call with message, written as protobuf JSON:
// camelCase names and RFC 3339 timestamps.
export function connectReply(message = {}) {
  return new Response(JSON.stringify(message), { status: 200, headers: { "Content-Type": "application/json" } });
}

// connectFailure answers a Connect call with an error, as the control plane
// does: an HTTP status that follows the code, and the code and message in JSON.
export function connectFailure(code, message) {
  const status = { unauthenticated: 401, permission_denied: 403, not_found: 404, failed_precondition: 400, invalid_argument: 400, already_exists: 409, internal: 500 }[code] ?? 500;
  return new Response(JSON.stringify({ code, message }), { status, headers: { "Content-Type": "application/json" } });
}

// The messages of the services, as the generated client hands them
// over. They load through Vite, since the generated modules are TypeScript with
// enums, which Node cannot run as they are. Every builder fills what a test
// leaves out with the generated defaults, and takes times as ISO strings,
// Dates or milliseconds, and durations as milliseconds.
//
//   const { JobState, job } = await contract();
//   job({ id: "t_1", state: JobState.RUNNING, createdAt: "2026-06-01T12:00:00Z" })
export async function contract() {
  const { testVite } = await import("./test-vite.js");
  const { create } = await import("@bufbuild/protobuf");
  const server = await testVite();
  const modules = await Promise.all(["jobs", "runs", "runners", "automations", "pipelines", "agents"].map(name => server.ssrLoadModule(`/src/gen/jidoka/v1/${name}_pb.ts`)));
  const m = Object.assign({}, ...modules);
  const timeFields = ["createdAt", "updatedAt", "waitingSince", "timeoutAt", "decidedAt", "stateChangedAt", "startedAt", "endedAt", "time", "nextDue"];
  const durationFields = ["duration", "elapsed", "timeout", "idleTimeout"];
  const prepared = init => Object.fromEntries(Object.entries(init).map(([key, value]) => {
    if (timeFields.includes(key) && (typeof value === "string" || typeof value === "number" || value instanceof Date)) return [key, at(value)];
    if (durationFields.includes(key) && typeof value === "number") return [key, { seconds: BigInt(Math.floor(value / 1000)), nanos: (value % 1000) * 1e6 }];
    return [key, value];
  }));
  const build = (schema, init = {}) => create(schema, prepared(init));
  return {
    ...m,
    create,
    at,
    gate: init => build(m.GateSchema, init),
    job: ({ gate, pullRequest, mergeGate, ...init } = {}) => build(m.JobSchema, { state: m.JobState.QUEUED, ...init, gate: gate && build(m.GateSchema, gate), pullRequest: pullRequest && build(m.PullRequestSchema, pullRequest), mergeGate: mergeGate && build(m.MergeGateSchema, mergeGate) }),
    run: ({ steps = [], report, ...init } = {}) => build(m.RunSchema, { state: m.RunState.SUCCEEDED, ...init, report: report && build(m.RunReportSchema, report), steps: steps.map(step => build(m.StepResultSchema, { kind: m.StepKind.COMMAND, state: m.StepState.SUCCEEDED, ...step })) }),
    step: init => build(m.StepResultSchema, { kind: m.StepKind.COMMAND, state: m.StepState.SUCCEEDED, ...init }),
    historyEntry: init => build(m.HistoryEntrySchema, { kind: m.HistoryKind.COMMENT, ...init }),
    child: ({ steps = [], ...init } = {}) => build(m.ChildJobSchema, { state: m.JobState.RUNNING, ...init, steps: steps.map(step => build(m.ChildStepSchema, step)) }),
    figures: init => build(m.JobFiguresSchema, init),
    // listJobs is a ListJobsResponse: the jobs, their total, and whatever else
    // the reply holds, such as { counts, sources, doneTotal, hasMore }.
    listJobs: ({ jobs = [], counts, ...rest } = {}) => build(m.ListJobsResponseSchema, { jobs, total: jobs.length, counts: counts && build(m.JobCountsSchema, counts), ...rest }),
    // listJobsServer answers ListJobs from every job there is, as the API does:
    // by the states and source asked for, as the board (the jobs that are not
    // done, and the latest done ones up to doneLimit) or as a page of the list,
    // with the counts and sources of the source's jobs. Use it as a fetch:
    // `if (isJobsCall(url, "ListJobs")) return serve(url, init)`.
    listJobsServer: jobs => (url, init) => {
      const { source = "", states = [], view = "", limit, offset = 0, doneLimit = 20 } = connectRequest(url, init);
      const wanted = states.map(name => m.JobState[name.replace(/^JOB_STATE_/, "")]);
      const inSource = jobs.filter(job => !source || job.source === source);
      const matching = inSource.filter(job => !wanted.length || wanted.includes(job.state));
      const count = (...of) => inSource.filter(job => of.includes(job.state)).length;
      const { QUEUED, RUNNING, WAITING, PR_READY, DONE, FAILED, CANCELLED } = m.JobState;
      const counts = { queued: count(QUEUED), running: count(RUNNING), waiting: count(WAITING), done: count(DONE, PR_READY), failed: count(FAILED), needsPerson: count(PR_READY, WAITING), cancelled: count(CANCELLED) };
      const sources = [...new Set(jobs.map(job => job.source))];
      if (view === "JOB_LIST_VIEW_BOARD") {
        const open = matching.filter(job => [QUEUED, RUNNING, WAITING, PR_READY].includes(job.state));
        const ended = matching.filter(job => !open.includes(job));
        const shown = [...open, ...ended.slice(0, doneLimit)];
        return connectReply(toJson(m.ListJobsResponseSchema, create(m.ListJobsResponseSchema, { jobs: shown, total: matching.length, limit: shown.length, hasMore: ended.length > doneLimit, doneTotal: ended.length, doneLimit, counts, sources })));
      }
      const page = matching.slice(offset, offset + (limit ?? matching.length));
      return connectReply(toJson(m.ListJobsResponseSchema, create(m.ListJobsResponseSchema, { jobs: page, total: matching.length, limit: limit ?? 0, offset, hasMore: offset + page.length < matching.length, counts, sources })));
    },
    pipelineStep: init => build(m.PipelineStepSchema, init),
    // An automation, with its spec and the job it started last: { spec: {
    // repository, pipeline, ... }, lastJob: { job: job({ ... }), outcome } }.
    automation: ({ spec = {}, lastJob, ...init } = {}) => build(m.AutomationSchema, {
      ...init,
      spec: build(m.AutomationSpecSchema, spec),
      lastJob: lastJob && build(m.LastJobSchema, lastJob),
    }),
    listAutomations: (automations = []) => build(m.ListAutomationsResponseSchema, { automations }),
    // A pipeline, with the inputs, triggers and steps it declares as plain
    // objects. A step names its gate, trigger, scripts and agents the same way.
    pipelineSpec: ({ inputs = [], onMerge = [], steps = [], ...init } = {}) => build(m.PipelineSchema, {
      ...init,
      inputs: inputs.map(input => build(m.PipelineInputSchema, input)),
      onMerge: onMerge.map(trigger => build(m.PipelineTriggerSchema, trigger)),
      steps: steps.map(({ gate, trigger, scripts = [], agents = [], ...step }) => build(m.StepDefinitionSchema, {
        ...step,
        gate: gate && build(m.StepGateSchema, prepared(gate)),
        trigger: trigger && build(m.PipelineTriggerSchema, trigger),
        scripts: scripts.map(script => build(m.StepScriptSchema, script)),
        agents: agents.map(agent => build(m.AgentRefSchema, agent)),
      })),
    }),
    // listPipelines is a ListPipelinesResponse: { pipelines, defaultPipeline, factoryUpdates }.
    listPipelines: ({ pipelines = [], ...rest } = {}) => build(m.ListPipelinesResponseSchema, { pipelines, ...rest }),
    // An agent file, with the pipeline steps that run it in uses.
    agent: ({ uses = [], ...init } = {}) => build(m.AgentSchema, { ...init, uses: uses.map(use => build(m.AgentUseSchema, use)) }),
    listAgents: (agents = []) => build(m.ListAgentsResponseSchema, { agents }),
    runEvent: init => build(m.RunEventSchema, init),
    // getJob is a GetJobResponse. Pass the messages built above.
    getJob: ({ job, history = [], runs = [], figures, steps = [], children = [], ...rest } = {}) => build(m.GetJobResponseSchema, { job, history, runs, figures, steps, children, ...rest }),
    // json is a message as the control plane sends it: protobuf JSON, with
    // camelCase names, enum names as strings, RFC 3339 times and int64 as
    // strings. Tests answer a fetch with connectReply(json(schema, message)).
    json: (schema, message) => toJson(schema, message),
    // reply answers a Connect call with a message: connectReply(json(...)).
    reply: (schema, message) => connectReply(toJson(schema, message)),
    // The events of a run. stepStarted opens a step; processOutput is what it
    // printed, as the bytes the runner read. runEvents is a ListRunEvents reply.
    stepStarted: (name, time) => build(m.RunEventSchema, { type: "step.started", message: `name=${name}`, time }),
    processOutput: (text, stream = "stdout") => build(m.RunEventSchema, { type: "process.output", stream, data: typeof text === "string" ? new TextEncoder().encode(text) : text }),
    runEvents: ({ events = [], nextCursor = BigInt(events.length) } = {}) => build(m.ListRunEventsResponseSchema, { events, nextCursor }),
    runPatch: init => build(m.GetRunPatchResponseSchema, init),
  };
}

// connectRequest is the message of a request the app made to a Connect method,
// as protobuf JSON: the query of a GET, the body of a POST. A field left at its
// default is not in it, so a call with no reason sends no reason.
export function connectRequest(url, init = {}) {
  if (init.body) return JSON.parse(new TextDecoder().decode(init.body));
  return JSON.parse(new URL(String(url), "http://localhost").searchParams.get("message") ?? "{}");
}

// isJobsCall and isRunsCall match the requests the web app makes to the job and
// run services; procedure is the method's name, such as "GetJob".
export const isJobsCall = (url, procedure) => String(url).startsWith(`/api/jidoka.v1.JobService/${procedure}`);
export const isRunsCall = (url, procedure) => String(url).startsWith(`/api/jidoka.v1.RunService/${procedure}`);
export const isAutomationsCall = (url, procedure) => String(url).startsWith(`/api/jidoka.v1.AutomationService/${procedure}`);
export const isPipelinesCall = (url, procedure) => String(url).startsWith(`/api/jidoka.v1.PipelineService/${procedure}`);
export const isAgentsCall = (url, procedure) => String(url).startsWith(`/api/jidoka.v1.AgentService/${procedure}`);
