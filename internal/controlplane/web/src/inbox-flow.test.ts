// The inbox and the command palette, in the whole app. Everything but the jobs
// comes from the browser tests' fixture scenarios (e2e/fixtures/), so both kinds
// of test read the same install; the jobs are the factory's, served the way
// JobService answers them.
import { beforeEach, expect, test, vi } from "vitest";
import type { DescMethodUnary } from "@bufbuild/protobuf";
import { loadScenario, now, respond } from "../e2e/fixtures.js";
import { connectFailure } from "./test-api";
import { AgentService, AutomationService, IdentityService, InsightsService, job, JobService, JobSort, JobState, listJobs, PipelineService, RunnerService, RunService, SetupService, TeamService, TokenService } from "./test-fixtures";
import { mockApi } from "./test-api";
import { buttonNamed, click, eventually, openApp, press, query, queryAll, setValue } from "./test-dom";

// The clock the fixtures are written against.
beforeEach(() => { vi.spyOn(Date, "now").mockReturnValue(Date.parse(now)); });

const gateJob = job({
  id: "t_gate",
  title: "Backfill the customer region column before the EU split",
  state: JobState.WAITING,
  repository: "acme/api",
  source: "api",
  createdBy: "deploy-bot",
  updatedAt: "2026-06-01T11:21:26.8Z",
  gate: {
    step: "approve-migration",
    message: "Apply this backfill to production? It rewrites every customer row in batches of 5,000.",
    waitingSince: "2026-06-01T11:21:26.8Z",
    timeoutAt: "2026-06-02T11:21:26.8Z",
  },
});
const factoryJobs = [
  job({ id: "t_queued", title: "Migrate the settings form to the shared validation schema", state: JobState.QUEUED, repository: "acme/web", source: "web", createdBy: "mlindqvist", updatedAt: "2026-06-01T11:48:10Z" }),
  gateJob,
  job({ id: "t_failed", title: "Backport the invoice rounding fix to the June release", state: JobState.FAILED, repository: "acme/api", source: "web", createdBy: "mlindqvist", updatedAt: "2026-06-01T10:12:50Z" }),
  job({ id: "t_long_output", title: "nightly-e2e", state: JobState.FAILED, repository: "acme/web", source: "schedule", createdBy: "schedule", updatedAt: "2026-06-01T02:41:24Z" }),
];

const unary = [AgentService, AutomationService, IdentityService, InsightsService, JobService, PipelineService, RunnerService, RunService, SetupService, TeamService, TokenService]
  .flatMap(service => service.methods.filter((method): method is DescMethodUnary => method.methodKind === "unary"));

// serve stands in for the control plane. The jobs are the factory's, and a
// decision removes a job from the ones that wait, as the control plane does once
// a gate is decided. Every other call is answered from the fixture scenario.
function serve(scenario = "factory") {
  const fixtures = loadScenario(scenario);
  const api = mockApi();
  for (const method of unary) {
    api.on(method, (_, call) => {
      const { status, body } = respond(fixtures, call.http, call.url);
      return Response.json(body, { status });
    });
  }
  // The error scenario fails the list on its own.
  if (scenario === "error") return api;
  const jobs = scenario === "empty" ? [] : factoryJobs;
  const decided = new Set<string>();
  const decide = ({ jobId }: { jobId: string }) => { decided.add(jobId); return {}; };
  return api
    .on(JobService.method.approveGate, decide)
    .on(JobService.method.denyGate, decide)
    .on(JobService.method.listJobs, ({ states, limit }) => {
      const live = jobs.filter(item => !decided.has(item.id));
      const matching = states.length ? live.filter(item => states.includes(item.state)) : live;
      return listJobs({ jobs: matching.slice(0, limit || matching.length) });
    });
}

type Api = ReturnType<typeof serve>;

const inboxLink = () => query('nav[aria-label="Primary"] a[href="#/inbox"]');
const gateTicket = { id: "t_gate", title: "Backfill the customer region column before the EU split" };
const gateRow = () => `[data-inbox-gate="${gateTicket.id}"]`;
const decisions = (api: Api) => unary.flatMap(method => api.calls(method)).filter(call => call.http === "POST").map(call => ({ method: call.http, url: call.url, body: call.wire }));
const inboxCalls = (api: Api) => api.calls(JobService.method.listJobs).filter(call => call.request.states.length);

test("the inbox lists the gate I can decide and the job I started that failed, and the nav counts them", async () => {
  const api = serve();
  await openApp("#/inbox");
  await eventually(() => expect(document.querySelector("h1")?.textContent).toBe("Inbox"));
  await eventually(() => query(gateRow()));
  expect(queryAll("[data-inbox-failed]").map(row => row.dataset.inboxFailed), "a failed job someone else started is not mine").toStrictEqual(["t_failed"]);
  expect(inboxLink().getAttribute("aria-label")).toBe("Inbox, 2 waiting on you");
  expect(inboxLink().getAttribute("aria-current")).toBe("page");
  expect(query("[data-inbox-count]", inboxLink()).textContent).toBe("2");
  expect(query(gateRow()).textContent).toMatch(/Apply this backfill to production\?/);
  expect(inboxCalls(api)[0].wire).toStrictEqual({ states: ["JOB_STATE_WAITING", "JOB_STATE_FAILED"], sort: "JOB_SORT_UPDATED", limit: 100 });
});

test("a gate approved from the inbox sends the decision with its reason and leaves the inbox", async () => {
  const api = serve();
  await openApp("#/inbox");
  await eventually(() => query(gateRow()));
  const gate = query(gateRow());
  const reason = query<HTMLInputElement>("input", gate);
  expect(query(`label[for="${reason.id}"]`).textContent).toBe(`Reason for ${gateTicket.title}`);
  await setValue(reason, "Checked the plan with the DBA");
  await click(buttonNamed("Approve", gate));

  await eventually(() => expect(document.querySelector(gateRow())).toBe(null));
  expect(decisions(api)).toStrictEqual([{ method: "POST", url: "/api/jidoka.v1.JobService/ApproveGate", body: { jobId: "t_gate", reason: "Checked the plan with the DBA" } }]);
  await eventually(() => expect(inboxLink().getAttribute("aria-label")).toBe("Inbox, 1 waiting on you"));
});

test("a gate denied from the inbox sends a denial", async () => {
  const api = serve();
  await openApp("#/inbox");
  await eventually(() => query(gateRow()));
  await click(buttonNamed("Deny", query(gateRow())));
  await eventually(() => expect(document.querySelector(gateRow())).toBe(null));
  expect(decisions(api)).toStrictEqual([{ method: "POST", url: "/api/jidoka.v1.JobService/DenyGate", body: { jobId: "t_gate" } }]);
});

test("a decision the API refuses stays in the inbox with the reason it failed", async () => {
  serve().on(JobService.method.approveGate, () => connectFailure("failed_precondition", "The gate was already decided."));
  await openApp("#/inbox");
  await eventually(() => query(gateRow()));
  await click(buttonNamed("Approve", query(gateRow())));
  await eventually(() => expect(document.querySelector('[data-inbox-gate] [role="alert"]')?.textContent).toBe("The gate was already decided."));
});

test("a viewer has nothing to decide: no count, no buttons, and words that say why", async () => {
  serve("viewer");
  await openApp("#/inbox");
  await eventually(() => expect(document.querySelector('[data-slot="empty-state"]')?.textContent || "").toMatch(/Gates wait for an operator or an admin/));
  expect(document.querySelector("[data-inbox-gate]")).toBe(null);
  expect(inboxLink().querySelector("[data-inbox-count]")).toBe(null);
  expect(inboxLink().getAttribute("aria-label"), "the link is just Inbox").toBe(null);
});

test("with nothing waiting the inbox says what belongs there", async () => {
  serve("empty");
  await openApp("#/inbox");
  await eventually(() => expect(document.querySelector('[data-slot="empty-state"]')?.textContent || "").toMatch(/Nothing waits on you/));
  expect(inboxLink().querySelector("[data-inbox-count]")).toBe(null);
});

test("an inbox that fails to load says so and retries", async () => {
  const api = serve("error");
  await openApp("#/inbox");
  await eventually(() => expect(document.querySelector('[data-slot="error-banner"]')?.textContent || "").toMatch(/Couldn’t load jobs/));
  const before = inboxCalls(api).length;
  await click(buttonNamed("Retry"));
  await eventually(() => expect(inboxCalls(api).length > before).toBeTruthy());
});

// palette opens the palette with Ctrl+K and returns its search field.
async function palette() {
  await press(document.body, "k", { ctrlKey: true });
  const search = '[role="dialog"] input[role="combobox"]';
  await eventually(() => query(search));
  return query<HTMLInputElement>(search);
}

const activeOption = (field: HTMLInputElement) => query(`[id="${field.getAttribute("aria-activedescendant")}"]`);
const liveRegion = () => query('[role="dialog"] [role="status"][aria-live="polite"]');

test("Ctrl+K opens the palette on the search field, and the arrow keys and Enter go to a page", async () => {
  serve();
  await openApp("#/jobs");
  await eventually(() => expect(document.querySelector("h1")?.textContent).toBe("Jobs"));
  const field = await palette();
  expect(document.activeElement, "the search field has focus").toBe(field);
  expect(field.getAttribute("aria-controls")).toBe("palette-results");
  expect(activeOption(field).getAttribute("aria-selected")).toBe("true");
  expect(activeOption(field).textContent, "the gate waiting on me comes first").toMatch(/Approve “Backfill the customer region column/);

  await setValue(field, "runners");
  await eventually(() => expect(liveRegion().textContent).toBe("1 result"));
  expect(activeOption(field).textContent).toBe("Runners");
  await press(field, "Enter");
  await eventually(() => expect(window.location.hash).toBe("#/runners"));
  expect(document.querySelector('[role="dialog"]'), "running a command closes the palette").toBe(null);
});

test("the palette lists shortcuts beside their commands and moves with the arrow keys", async () => {
  serve();
  await openApp("#/dashboard");
  await eventually(() => inboxLink());
  const field = await palette();
  const options = queryAll('[role="option"]');
  const newJob = options.find(option => option.textContent?.startsWith("Start a new job"));
  if (!newJob) throw new Error("no option starts a new job");
  expect(query(".sr-only", newJob).textContent, "a screen reader hears the shortcut").toBe(", shortcut N");

  const first = field.getAttribute("aria-activedescendant");
  await press(field, "ArrowDown");
  expect(field.getAttribute("aria-activedescendant")).toBe(options[1].id);
  await press(field, "ArrowUp");
  await press(field, "ArrowUp");
  expect(field.getAttribute("aria-activedescendant"), "up from the first wraps to the last").toBe(options.at(-1)?.id);
  await press(field, "ArrowDown");
  expect(field.getAttribute("aria-activedescendant")).toBe(first);

  await setValue(field, "no such thing");
  await eventually(() => expect(liveRegion().textContent).toBe("No results for no such thing"));
  expect(field.getAttribute("aria-expanded")).toBe("false");
});

test("the palette finds a job by title, ID or repository and opens it", async () => {
  const api = serve();
  await openApp("#/dashboard");
  await eventually(() => inboxLink());
  const field = await palette();
  await eventually(() => expect(api.calls(JobService.method.listJobs).some(call => !call.request.states.length && call.request.sort === JobSort.UPDATED && call.request.limit === 100)).toBeTruthy());
  for (const search of ["invoice rounding", "t_failed", "release"]) {
    await setValue(field, search);
    await eventually(() => expect(queryAll('[role="option"]').some(option => option.textContent?.startsWith("Backport the invoice rounding fix")), search).toBeTruthy());
  }
  await setValue(field, "t_failed");
  await eventually(() => expect(activeOption(field).textContent).toMatch(/Backport the invoice rounding fix/));
  await press(field, "Enter");
  await eventually(() => expect(window.location.hash).toBe("#/jobs/t_failed"));
});

test("a gate approved from the palette sends the same decision and says so", async () => {
  const api = serve();
  await openApp("#/dashboard");
  await eventually(() => expect(inboxLink().getAttribute("aria-label")).toBe("Inbox, 2 waiting on you"));
  const field = await palette();
  await setValue(field, "backfill");
  await eventually(() => expect(activeOption(field).textContent).toMatch(/^Approve “Backfill the customer region column/));
  await press(field, "Enter");

  await eventually(() => expect(liveRegion().textContent).toMatch(/^Approved\. “Backfill the customer region column before the EU split” runs on\.$/));
  expect(decisions(api)).toStrictEqual([{ method: "POST", url: "/api/jidoka.v1.JobService/ApproveGate", body: { jobId: "t_gate" } }]);
  await eventually(() => expect(inboxLink().getAttribute("aria-label")).toBe("Inbox, 1 waiting on you"));
  expect(document.querySelector('[role="dialog"]'), "the palette stays open, so the result is read out").toBeTruthy();
});

test("a viewer's palette has no gates and no new job", async () => {
  serve("viewer");
  await openApp("#/jobs");
  await eventually(() => inboxLink());
  await palette();
  const labels = queryAll('[role="option"]').map(option => option.textContent ?? "");
  expect(labels.some(label => label.startsWith("Approve"))).toBe(false);
  expect(labels.some(label => label.startsWith("Start a new job"))).toBe(false);
  expect(labels.includes("My Account")).toBeTruthy();
});
