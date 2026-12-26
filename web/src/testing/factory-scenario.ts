import type { DescMethodUnary } from "@bufbuild/protobuf";
import { loadScenario, respond } from "../../e2e/fixtures.js";
import { mockApi } from "./api";
import { AgentService, AutomationService, IdentityService, InsightsService, job, JobListView, JobService, JobState, listJobs, PipelineService, RunnerService, RunService, SetupService, TeamService, TokenService } from "./fixtures";

export const gateJob = job({
  id: "j_gate",
  title: "Backfill the customer region column before the EU split",
  state: JobState.WAITING,
  repository: "acme/api",
  source: "api",
  createdBy: "deploy-bot",
  updatedAt: "2026-06-01T11:21:26.8Z",
  gate: {
    runId: "run_gate_1",
    step: "approve-migration",
    message: "Apply this backfill to production? It rewrites every customer row in batches of 5,000.",
    waitingSince: "2026-06-01T11:21:26.8Z",
    timeoutAt: "2026-06-02T11:21:26.8Z",
  },
});
const factoryJobs = [
  job({ id: "j_queued", title: "Migrate the settings form to the shared validation schema", state: JobState.QUEUED, repository: "acme/web", source: "web", createdBy: "mlindqvist", updatedAt: "2026-06-01T11:48:10Z" }),
  gateJob,
  job({ id: "j_failed", title: "Backport the invoice rounding fix to the June release", state: JobState.FAILED, repository: "acme/api", source: "web", createdBy: "mlindqvist", updatedAt: "2026-06-01T10:12:50Z" }),
  job({ id: "j_long_output", title: "nightly-e2e", state: JobState.FAILED, repository: "acme/web", source: "schedule", createdBy: "schedule", updatedAt: "2026-06-01T02:41:24Z" }),
];

export const unary = [AgentService, AutomationService, IdentityService, InsightsService, JobService, PipelineService, RunnerService, RunService, SetupService, TeamService, TokenService]
  .flatMap(service => service.methods.filter((method): method is DescMethodUnary => method.methodKind === "unary"));

export function fromFixtures(scenario = "factory") {
  const fixtures = loadScenario(scenario);
  const api = mockApi();
  for (const method of unary) {
    api.on(method, (_, call) => {
      const { status, body } = respond(fixtures, call.http, call.url);
      return Response.json(body, { status });
    });
  }
  return api;
}

export function serve(scenario = "factory") {
  const api = fromFixtures(scenario);
  if (scenario === "error") return api;
  const jobs = ["empty", "no-jobs"].includes(scenario) ? [] : factoryJobs;
  const decided = new Set<string>();
  const decide = ({ jobId }: { jobId: string }) => { decided.add(jobId); return {}; };
  return api
    .on(JobService.method.approveGate, decide)
    .on(JobService.method.denyGate, decide)
    .on(JobService.method.listJobs, ({ states, limit, view }) => {
      const inInbox = [JobState.WAITING, JobState.PR_READY, JobState.FAILED];
      const live = jobs.filter(item => !decided.has(item.id) && (view !== JobListView.INBOX || inInbox.includes(item.state)));
      const matching = states.length ? live.filter(item => states.includes(item.state)) : live;
      return listJobs({ jobs: matching.slice(0, limit || matching.length) });
    });
}

export type Api = ReturnType<typeof serve>;
