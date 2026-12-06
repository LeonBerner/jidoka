// What tests need to stand in for the control plane's Connect API: messages as
// the generated client hands them over, and replies as its transport reads
// them. Not a test file, so Vitest does not run it.
//
// Every builder takes the generated message's own init type, so renaming a
// field in api/jidoka/v1 fails the type check where a test sets it.
import { create, isMessage, toJson, type DescMessage, type JsonObject, type MessageInitShape, type MessageShape } from "@bufbuild/protobuf";
import { durationFromMs, timestampFromMs, type Timestamp } from "@bufbuild/protobuf/wkt";
import * as agentsPb from "@/gen/jidoka/v1/agents_pb";
import * as automationsPb from "@/gen/jidoka/v1/automations_pb";
import * as identityPb from "@/gen/jidoka/v1/identity_pb";
import * as insightsPb from "@/gen/jidoka/v1/insights_pb";
import * as jobsPb from "@/gen/jidoka/v1/jobs_pb";
import * as pipelinesPb from "@/gen/jidoka/v1/pipelines_pb";
import * as runnersPb from "@/gen/jidoka/v1/runners_pb";
import * as runsPb from "@/gen/jidoka/v1/runs_pb";
import * as setupPb from "@/gen/jidoka/v1/setup_pb";
import * as teamPb from "@/gen/jidoka/v1/team_pb";
import * as tokensPb from "@/gen/jidoka/v1/tokens_pb";

// Every generated message type, enum and schema the tests build from.
export * from "@/gen/jidoka/v1/agents_pb";
export * from "@/gen/jidoka/v1/automations_pb";
export * from "@/gen/jidoka/v1/identity_pb";
export * from "@/gen/jidoka/v1/insights_pb";
export * from "@/gen/jidoka/v1/jobs_pb";
export * from "@/gen/jidoka/v1/pipelines_pb";
export * from "@/gen/jidoka/v1/runners_pb";
export * from "@/gen/jidoka/v1/runs_pb";
export * from "@/gen/jidoka/v1/setup_pb";
export * from "@/gen/jidoka/v1/team_pb";
export * from "@/gen/jidoka/v1/tokens_pb";
export { create };

const m = { ...agentsPb, ...automationsPb, ...identityPb, ...insightsPb, ...jobsPb, ...pipelinesPb, ...runnersPb, ...runsPb, ...setupPb, ...teamPb, ...tokensPb };

// A moment as a builder takes it: an ISO string, a Date or milliseconds.
export type Instant = string | number | Date;

// at is a protobuf Timestamp for an ISO string, a Date or milliseconds.
export function at(value: Instant): Timestamp {
  return timestampFromMs(typeof value === "number" ? value : Date.parse(value instanceof Date ? value.toISOString() : value));
}

// The builders fill what a test leaves out with the generated defaults, and take
// times as ISO strings, Dates or milliseconds, and durations as milliseconds.
//
//   job({ id: "t_1", state: JobState.RUNNING, createdAt: "2026-06-01T12:00:00Z" })
const timeFields = ["createdAt", "updatedAt", "waitingSince", "timeoutAt", "decidedAt", "stateChangedAt", "startedAt", "endedAt", "time", "nextDue", "lastSeenAt", "disabledAt", "expiresAt", "lastUsedAt", "revokedAt", "lastContact", "stepStartedAt", "oldestQueuedAt"] as const;
const durationFields = ["duration", "elapsed", "timeout", "idleTimeout", "pollInterval"] as const;
type TimeField = (typeof timeFields)[number];
type DurationField = (typeof durationFields)[number];

// The object a message is made from, without the message itself.
type Init<S extends DescMessage> = Exclude<MessageInitShape<S>, MessageShape<S>>;

// Init, with a time field taking an Instant and a duration field milliseconds.
type Loose<T> = { [K in keyof T]: K extends TimeField ? T[K] | Instant : K extends DurationField ? T[K] | number : T[K] };
export type Friendly<S extends DescMessage> = Loose<Init<S>>;

function prepared(init: object): Record<string, unknown> {
  return Object.fromEntries(Object.entries(init).map(([key, value]) => {
    if ((timeFields as readonly string[]).includes(key) && (typeof value === "string" || typeof value === "number" || value instanceof Date)) return [key, at(value)];
    if ((durationFields as readonly string[]).includes(key) && typeof value === "number") return [key, { seconds: BigInt(Math.floor(value / 1000)), nanos: (value % 1000) * 1e6 }];
    return [key, value];
  }));
}

// Part is a message as a test gives it to a builder: its init object, or the message itself.
export type Part<S extends DescMessage> = Friendly<S> | MessageShape<S>;

function build<S extends DescMessage>(schema: S, init: Part<S> = {} as Friendly<S>): MessageShape<S> {
  if (isMessage(init, schema)) return init;
  return create(schema, prepared(init) as unknown as MessageInitShape<S>);
}

export const gate = (init: Friendly<typeof m.GateSchema>) => build(m.GateSchema, init);

type JobInit = Omit<Friendly<typeof m.JobSchema>, "gate" | "pullRequest" | "mergeGate"> & {
  gate?: Part<typeof m.GateSchema>;
  pullRequest?: Part<typeof m.PullRequestSchema>;
  mergeGate?: Part<typeof m.MergeGateSchema>;
};

export const job = ({ gate, pullRequest, mergeGate, ...init }: JobInit = {}) => build(m.JobSchema, { state: m.JobState.QUEUED, ...init, gate: gate && build(m.GateSchema, gate), pullRequest: pullRequest && build(m.PullRequestSchema, pullRequest), mergeGate: mergeGate && build(m.MergeGateSchema, mergeGate) });

type StepInit = Friendly<typeof m.StepResultSchema>;
type RunInit = Omit<Friendly<typeof m.RunSchema>, "steps" | "report"> & { steps?: Part<typeof m.StepResultSchema>[]; report?: Part<typeof m.RunReportSchema> };

export const run = ({ steps = [], report, ...init }: RunInit = {}) => build(m.RunSchema, { state: m.RunState.SUCCEEDED, ...init, report: report && build(m.RunReportSchema, report), steps: steps.map(step => build(m.StepResultSchema, { kind: m.StepKind.COMMAND, state: m.StepState.SUCCEEDED, ...step })) });

export const step = (init: StepInit = {}) => build(m.StepResultSchema, { kind: m.StepKind.COMMAND, state: m.StepState.SUCCEEDED, ...init });

export const historyEntry = (init: Friendly<typeof m.HistoryEntrySchema> = {}) => build(m.HistoryEntrySchema, { kind: m.HistoryKind.COMMENT, ...init });

type ChildInit = Omit<Friendly<typeof m.ChildJobSchema>, "steps"> & { steps?: Part<typeof m.ChildStepSchema>[] };

export const child = ({ steps = [], ...init }: ChildInit = {}) => build(m.ChildJobSchema, { state: m.JobState.RUNNING, ...init, steps: steps.map(step => build(m.ChildStepSchema, step)) });

export const figures = (init: Friendly<typeof m.JobFiguresSchema> = {}) => build(m.JobFiguresSchema, init);

// A runner, the jobs it holds and the queue of runs no runner has taken.
type RunnerInit = Omit<Friendly<typeof m.RunnerSchema>, "jobs"> & { jobs?: Part<typeof m.RunnerJobSchema>[] };

export const runner = ({ jobs = [], ...init }: RunnerInit = {}) => build(m.RunnerSchema, { ...init, jobs: jobs.map(job => build(m.RunnerJobSchema, job)) });

export const runnerJob = (init: Friendly<typeof m.RunnerJobSchema> = {}) => build(m.RunnerJobSchema, init);

type RunQueueInit = Omit<Friendly<typeof m.RunQueueSchema>, "blocked"> & { blocked?: MessageInitShape<typeof m.BlockedRunsSchema>[] };

export const runQueue = ({ blocked = [], ...init }: RunQueueInit = {}) => build(m.RunQueueSchema, { ...init, blocked: blocked.map(wait => create(m.BlockedRunsSchema, wait)) });

// listJobs is a ListJobsResponse: the jobs, their total, and whatever else
// the reply holds, such as { counts, sources, doneTotal, hasMore }.
type ListJobsInit = Omit<Friendly<typeof m.ListJobsResponseSchema>, "jobs" | "counts"> & { jobs?: jobsPb.Job[]; counts?: Friendly<typeof m.JobCountsSchema> };

export const listJobs = ({ jobs = [], counts, ...rest }: ListJobsInit = {}) => build(m.ListJobsResponseSchema, { jobs, total: jobs.length, counts: counts && build(m.JobCountsSchema, counts), ...rest });

// The request a test's fetch got, as the page sent it.
export type FetchInput = Parameters<typeof fetch>[0];

// listJobsServer answers ListJobs from every job there is, as the API does:
// by the states and source asked for, as the board (the jobs that are not
// done, and the latest done ones up to doneLimit) or as a page of the list,
// with the counts and sources of the source's jobs. Use it as a fetch:
// `if (isJobsCall(url, "ListJobs")) return serve(url, init)`.
export const listJobsServer = (jobs: jobsPb.Job[]) => (url: FetchInput, init?: RequestInit) => {
  const { source = "", states = [], view = "", limit, offset = 0, doneLimit = 20 } = connectRequest<{ source?: string; states?: string[]; view?: string; limit?: number; offset?: number; doneLimit?: number }>(url, init);
  const wanted = states.map(name => m.JobState[name.replace(/^JOB_STATE_/, "") as keyof typeof m.JobState]);
  const inSource = jobs.filter(job => !source || job.source === source);
  const matching = inSource.filter(job => !wanted.length || wanted.includes(job.state));
  const count = (...of: jobsPb.JobState[]) => inSource.filter(job => of.includes(job.state)).length;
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
};

export const pipelineStep = (init: Friendly<typeof m.PipelineStepSchema> = {}) => build(m.PipelineStepSchema, init);

// An automation, with its spec and the job it started last: { spec: {
// repository, pipeline, ... }, lastJob: { job: job({ ... }), outcome } }.
type AutomationInit = Omit<Friendly<typeof m.AutomationSchema>, "spec" | "lastJob"> & { spec?: Part<typeof m.AutomationSpecSchema>; lastJob?: Part<typeof m.LastJobSchema> };

export const automation = ({ spec = {}, lastJob, ...init }: AutomationInit = {}) => build(m.AutomationSchema, {
  ...init,
  spec: build(m.AutomationSpecSchema, spec),
  lastJob: lastJob && build(m.LastJobSchema, lastJob),
});

export const listAutomations = (automations: automationsPb.Automation[] = []) => build(m.ListAutomationsResponseSchema, { automations });

// A pipeline, with the inputs, triggers and steps it declares as plain
// objects. A step names its gate, trigger, scripts and agents the same way.
type StepDefinitionInit = Omit<Friendly<typeof m.StepDefinitionSchema>, "gate" | "trigger" | "scripts" | "agents"> & {
  gate?: Part<typeof m.StepGateSchema>;
  trigger?: Part<typeof m.PipelineTriggerSchema>;
  scripts?: Part<typeof m.StepScriptSchema>[];
  agents?: Part<typeof m.AgentRefSchema>[];
};
type PipelineInit = Omit<Friendly<typeof m.PipelineSchema>, "inputs" | "onMerge" | "steps"> & {
  inputs?: Part<typeof m.PipelineInputSchema>[];
  onMerge?: Part<typeof m.PipelineTriggerSchema>[];
  steps?: StepDefinitionInit[];
};

export const pipelineSpec = ({ inputs = [], onMerge = [], steps = [], ...init }: PipelineInit = {}) => build(m.PipelineSchema, {
  ...init,
  inputs: inputs.map(input => build(m.PipelineInputSchema, input)),
  onMerge: onMerge.map(trigger => build(m.PipelineTriggerSchema, trigger)),
  steps: steps.map(({ gate, trigger, scripts = [], agents = [], ...step }) => build(m.StepDefinitionSchema, {
    ...step,
    gate: gate && build(m.StepGateSchema, gate),
    trigger: trigger && build(m.PipelineTriggerSchema, trigger),
    scripts: scripts.map(script => build(m.StepScriptSchema, script)),
    agents: agents.map(agent => build(m.AgentRefSchema, agent)),
  })),
});

// listPipelines is a ListPipelinesResponse: { pipelines, defaultPipeline, factoryUpdates }.
export const listPipelines = ({ pipelines = [], ...rest }: Omit<Friendly<typeof m.ListPipelinesResponseSchema>, "pipelines"> & { pipelines?: pipelinesPb.Pipeline[] } = {}) => build(m.ListPipelinesResponseSchema, { pipelines, ...rest });

// An agent file, with the pipeline steps that run it in uses.
export const agent = ({ uses = [], ...init }: Omit<Friendly<typeof m.AgentSchema>, "uses"> & { uses?: Part<typeof m.AgentUseSchema>[] } = {}) => build(m.AgentSchema, { ...init, uses: uses.map(use => build(m.AgentUseSchema, use)) });

export const listAgents = (agents: agentsPb.Agent[] = []) => build(m.ListAgentsResponseSchema, { agents });

export const runEvent = (init: Friendly<typeof m.RunEventSchema> = {}) => build(m.RunEventSchema, init);

// getJob is a GetJobResponse. Pass the messages built above.
export const getJob = (init: MessageInitShape<typeof m.GetJobResponseSchema> = {}) => create(m.GetJobResponseSchema, init);

// reply answers a Connect call with a message, or with what a message is made
// from: reply(ListRunnersResponseSchema, { runners: [] }). The init is checked
// against the method's output, so a field the API does not send fails the type check.
export const reply = <S extends DescMessage>(schema: S, message: MessageInitShape<S>) => connectReply(toJson(schema, create(schema, message)));

// The events of a run. stepStarted opens a step; processOutput is what it
// printed, as the bytes the runner read. runEvents is a ListRunEvents reply.
export const stepStarted = (name: string, time: Instant) => build(m.RunEventSchema, { type: "step.started", message: `name=${name}`, time });

// utf8 is text as bytes. They are the environment's own Uint8Array, as the
// protobuf runtime wants for a bytes field, and not the one TextEncoder makes.
export const utf8 = (text: string) => new Uint8Array(new TextEncoder().encode(text));

export const processOutput = (text: string | Uint8Array, stream = "stdout") => build(m.RunEventSchema, { type: "process.output", stream, data: typeof text === "string" ? utf8(text) : text });

export const runEvents = ({ events = [], nextCursor = BigInt(events.length) }: { events?: runsPb.RunEvent[]; nextCursor?: bigint } = {}) => build(m.ListRunEventsResponseSchema, { events, nextCursor });

export const runPatch = (init: Friendly<typeof m.GetRunPatchResponseSchema> = {}) => build(m.GetRunPatchResponseSchema, init);

// authStatus is a GetAuthStatusResponse. By default someone is signed in and
// token sign-in is on. Pass methods: [AuthMethod.GITHUB, AuthMethod.TOKEN] to
// change how a person can sign in.
export const authStatus = ({ authenticated = true, methods = [m.AuthMethod.TOKEN] }: { authenticated?: boolean; methods?: identityPb.AuthMethod[] } = {}) => build(m.GetAuthStatusResponseSchema, { authenticated, methods });

// me is a GetMeResponse: an admin signed in with a token named alice. Pass
// user: { githubLogin, name, ... } to be a person signed in with GitHub.
type MeInit = { role?: identityPb.UserRole; user?: Friendly<typeof m.ProfileSchema>; tokenName?: string; version?: string; authMethod?: identityPb.AuthMethod };

export const me = ({ role = m.UserRole.ADMIN, user, tokenName = "alice", version = "v1.0.0", authMethod = user ? m.AuthMethod.GITHUB : m.AuthMethod.TOKEN }: MeInit = {}) => build(m.GetMeResponseSchema, {
  authMethod, role, version, identity: user ? { case: "user", value: build(m.ProfileSchema, user) } : { case: "tokenName", value: tokenName },
});

// getSetup is a GetSetupResponse: a ready install unless told otherwise.
export const getSetup = ({ ready = true, checks = [], projects = [], ...rest }: Friendly<typeof m.SetupSchema> = {}) => build(m.GetSetupResponseSchema, { setup: { ready, checks, projects, ...rest } });

// listRepositories is a ListRepositoriesResponse.
export const listRepositories = (repositories: string[] = []) => build(m.ListRepositoriesResponseSchema, { repositories });

// stats is a GetStatsResponse for a range of days. Durations (runTime,
// waitTime, a model's stepTime, the cycle's spreads) take milliseconds, or
// { median, p90 } in milliseconds, and token counts take numbers. What it
// leaves out is the generated default.
const spreadFields = ["runTime", "waitTime", "stepTime", "toMerge", "toPullRequest", "toReview", "reviewToMerge"] as const;
type Millis = number | { median?: number; p90?: number };
type Stats<T> = T extends (infer Item)[] ? Stats<Item>[]
  : T extends bigint ? number | bigint
  : T extends object ? { [K in keyof T as K extends "$typeName" | "$unknown" ? never : K]?: K extends (typeof spreadFields)[number] ? Millis : Stats<T[K]> }
  : T;

export const stats = (init: Stats<insightsPb.GetStatsResponse> = {}) => {
  const spread = (value: Millis) => (typeof value === "number" ? durationFromMs(value) : Object.fromEntries(Object.entries(value).map(([key, millis]) => [key, millis === undefined ? undefined : durationFromMs(millis)])));
  const convert = (value: unknown): unknown => {
    if (Array.isArray(value)) return value.map(convert);
    if (!value || typeof value !== "object") return value;
    return Object.fromEntries(Object.entries(value).map(([key, item]) => {
      if (key === "tokens" && typeof item === "number") return [key, BigInt(item)];
      if ((spreadFields as readonly string[]).includes(key) && item !== undefined) return [key, spread(item as Millis)];
      return [key, convert(item)];
    }));
  };
  return create(m.GetStatsResponseSchema, convert({ days: 14, ...init }) as MessageInitShape<typeof m.GetStatsResponseSchema>);
};

// A member of the team, an invite no one has accepted, an API token and a
// browser session, as the Team, Tokens and My Account pages list them.
export const teamMember = ({ role = m.UserRole.MEMBER, ...init }: Friendly<typeof m.MemberSchema> = {}) => build(m.MemberSchema, { role, ...init });

export const teamInvite = ({ role = m.UserRole.MEMBER, ...init }: Friendly<typeof m.InviteSchema> = {}) => build(m.InviteSchema, { role, ...init });

export const apiToken = ({ role = m.TokenRole.OPERATOR, ...init }: Friendly<typeof m.TokenSchema> = {}) => build(m.TokenSchema, { role, ...init });

export const browserSession = ({ authMethod = m.AuthMethod.GITHUB, ...init }: Friendly<typeof m.BrowserSessionSchema> = {}) => build(m.BrowserSessionSchema, { authMethod, ...init });

// The setup checklist and the projects: { checks: [{ name, ok, required }],
// projects: [{ repository, source, addedBy }], installUrl, factoryUpdates }.
type SetupPageInit = Omit<Friendly<typeof m.SetupSchema>, "checks" | "projects" | "factoryUpdates"> & {
  checks?: Part<typeof m.SetupCheckSchema>[];
  projects?: Part<typeof m.ProjectSchema>[];
  factoryUpdates?: Part<typeof m.FactoryUpdateSchema>[];
};

export const setupPage = ({ checks = [], projects = [], factoryUpdates = [], ...init }: SetupPageInit = {}) => build(m.SetupSchema, {
  ...init,
  checks: checks.map(check => build(m.SetupCheckSchema, check)),
  projects: projects.map(project => build(m.ProjectSchema, project)),
  factoryUpdates: factoryUpdates.map(update => build(m.FactoryUpdateSchema, update)),
});

// The GitHub and Linear settings. A duration is milliseconds, as in the
// builders above.
type GitHubSettingsInit = Omit<Friendly<typeof m.GetGitHubSettingsResponseSchema>, "app" | "issues" | "repositories"> & {
  app?: Friendly<typeof m.GitHubAppSchema>;
  issues?: Friendly<typeof m.GitHubIssuesSettingsSchema>;
  repositories?: Part<typeof m.RepositoryAccessSchema>[];
};

export const githubSettings = ({ app, issues, repositories = [], ...init }: GitHubSettingsInit = {}) => build(m.GetGitHubSettingsResponseSchema, {
  ...init,
  app: app && build(m.GitHubAppSchema, app),
  issues: issues && build(m.GitHubIssuesSettingsSchema, issues),
  repositories: repositories.map(repository => build(m.RepositoryAccessSchema, repository)),
});

type LinearSettingsInit = Omit<Friendly<typeof m.GetLinearSettingsResponseSchema>, "projects" | "teams"> & {
  projects?: Part<typeof m.LinearProjectRouteSchema>[];
  teams?: Part<typeof m.LinearTeamRouteSchema>[];
};

export const linearSettings = ({ projects = [], teams = [], ...init }: LinearSettingsInit = {}) => build(m.GetLinearSettingsResponseSchema, {
  ...init,
  projects: projects.map(route => build(m.LinearProjectRouteSchema, route)),
  teams: teams.map(route => build(m.LinearTeamRouteSchema, route)),
});

// isListRunners matches the request the web app makes for the fleet.
export const isListRunners = (url: FetchInput) => String(url).startsWith("/api/jidoka.v1.RunnerService/ListRunners");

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

// connectRequest is the message of a request the app made to a Connect method,
// as protobuf JSON: the query of a GET, the body of a POST. A field left at its
// default is not in it, so a call with no reason sends no reason. A test that
// reads fields names the ones it expects: connectRequest<{ jobId: string }>(url, init).
export function connectRequest<T extends JsonObject = JsonObject>(url: FetchInput, init: RequestInit = {}): T {
  const { body } = init;
  if (body) return JSON.parse(typeof body === "string" ? body : new TextDecoder().decode(body as BufferSource));
  return JSON.parse(new URL(String(url), "http://localhost").searchParams.get("message") ?? "{}");
}

// isJobsCall and isRunsCall match the requests the web app makes to the job and
// run services; procedure is the method's name, such as "GetJob".
const isCall = (service: string) => (url: FetchInput, procedure: string) => String(url).startsWith(`/api/jidoka.v1.${service}/${procedure}`);
export const isJobsCall = isCall("JobService");
export const isRunsCall = isCall("RunService");
export const isAutomationsCall = isCall("AutomationService");
export const isPipelinesCall = isCall("PipelineService");
export const isIdentityCall = isCall("IdentityService");
export const isInsightsCall = isCall("InsightsService");
export const isAgentsCall = isCall("AgentService");
export const isSetupCall = isCall("SetupService");
export const isTeamCall = isCall("TeamService");
export const isTokensCall = isCall("TokenService");
