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
  id: "j_gate",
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
  job({ id: "j_queued", title: "Migrate the settings form to the shared validation schema", state: JobState.QUEUED, repository: "acme/web", source: "web", createdBy: "mlindqvist", updatedAt: "2026-06-01T11:48:10Z" }),
  gateJob,
  job({ id: "j_failed", title: "Backport the invoice rounding fix to the June release", state: JobState.FAILED, repository: "acme/api", source: "web", createdBy: "mlindqvist", updatedAt: "2026-06-01T10:12:50Z" }),
  job({ id: "j_long_output", title: "nightly-e2e", state: JobState.FAILED, repository: "acme/web", source: "schedule", createdBy: "schedule", updatedAt: "2026-06-01T02:41:24Z" }),
];

const unary = [AgentService, AutomationService, IdentityService, InsightsService, JobService, PipelineService, RunnerService, RunService, SetupService, TeamService, TokenService]
  .flatMap(service => service.methods.filter((method): method is DescMethodUnary => method.methodKind === "unary"));

// fromFixtures answers every call from the fixture scenario, as the browser
// tests' server does.
function fromFixtures(scenario = "factory") {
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

// serve stands in for the control plane. The jobs are the factory's, and a
// decision removes a job from the ones that wait, as the control plane does once
// a gate is decided. Every other call is answered from the fixture scenario.
function serve(scenario = "factory") {
  const api = fromFixtures(scenario);
  // The error scenario fails the list on its own.
  if (scenario === "error") return api;
  const jobs = ["empty", "no-jobs"].includes(scenario) ? [] : factoryJobs;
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

const homeLink = () => query('nav[aria-label="Primary"] a[href="#/home"]');
const gateRow = () => `[data-inbox-gate="${gateJob.id}"]`;
const decisions = (api: Api) => unary.flatMap(method => api.calls(method)).filter(call => call.http === "POST").map(call => ({ method: call.http, url: call.url, body: call.wire }));
const inboxCalls = (api: Api) => api.calls(JobService.method.listJobs).filter(call => call.request.states.includes(JobState.WAITING));

test("Home lists the gate I can decide and the job I started that failed, and the nav counts them on Home", async () => {
  const api = serve();
  await openApp("#/home");
  await eventually(() => expect(document.querySelector("h1")?.textContent).toBe("2 jobs need you, 1 is on the line"));
  await eventually(() => query(gateRow()));
  expect(queryAll("[data-inbox-failed]").map(row => row.dataset.inboxFailed), "a failed job someone else started is not mine").toStrictEqual(["j_failed"]);
  expect(homeLink().getAttribute("aria-label")).toBe("Home, 2 waiting on you");
  expect(homeLink().getAttribute("aria-current")).toBe("page");
  expect(query("[data-inbox-count]", homeLink()).textContent).toBe("2");
  expect(query(gateRow()).textContent).toMatch(/Apply this backfill to production\?/);
  expect(inboxCalls(api)[0].wire).toStrictEqual({ states: ["JOB_STATE_WAITING", "JOB_STATE_PR_READY", "JOB_STATE_FAILED"], sort: "JOB_SORT_UPDATED", limit: 100 });
});

test("a gate approved from the inbox sends the decision with its reason and leaves the inbox", async () => {
  const api = serve();
  await openApp("#/home");
  await eventually(() => query(gateRow()));
  const gate = query(gateRow());
  const reason = query<HTMLInputElement>("input", gate);
  expect(query(`label[for="${reason.id}"]`).textContent).toBe(`Reason for ${gateJob.title}`);
  await setValue(reason, "Checked the plan with the DBA");
  await click(buttonNamed("Approve", gate));

  await eventually(() => expect(document.querySelector(gateRow())).toBe(null));
  expect(decisions(api)).toStrictEqual([{ method: "POST", url: "/api/jidoka.v1.JobService/ApproveGate", body: { jobId: "j_gate", reason: "Checked the plan with the DBA" } }]);
  await eventually(() => expect(homeLink().getAttribute("aria-label")).toBe("Home, 1 waiting on you"));
});

test("a gate denied from the inbox sends a denial", async () => {
  const api = serve();
  await openApp("#/home");
  await eventually(() => query(gateRow()));
  await click(buttonNamed("Deny", query(gateRow())));
  await eventually(() => expect(document.querySelector(gateRow())).toBe(null));
  expect(decisions(api)).toStrictEqual([{ method: "POST", url: "/api/jidoka.v1.JobService/DenyGate", body: { jobId: "j_gate" } }]);
});

test("a decision the API refuses stays in the inbox with the reason it failed", async () => {
  serve().on(JobService.method.approveGate, () => connectFailure("failed_precondition", "The gate was already decided."));
  await openApp("#/home");
  await eventually(() => query(gateRow()));
  await click(buttonNamed("Approve", query(gateRow())));
  await eventually(() => expect(document.querySelector('[data-inbox-gate] [role="alert"]')?.textContent).toBe("The gate was already decided."));
});

test("a viewer has nothing to decide: no count, no buttons, and words that say why", async () => {
  serve("viewer");
  await openApp("#/home");
  await eventually(() => expect(document.querySelector('[data-slot="empty-state"]')?.textContent || "").toMatch(/Gates wait for an operator or an admin/));
  expect(document.querySelector("[data-inbox-gate]")).toBe(null);
  expect(homeLink().querySelector("[data-inbox-count]")).toBe(null);
  expect(homeLink().getAttribute("aria-label"), "the link is just Home").toBe(null);
});

test("with nothing waiting the inbox says what belongs there", async () => {
  serve("no-jobs");
  await openApp("#/home");
  await eventually(() => expect(document.querySelector('[data-slot="empty-state"]')?.textContent || "").toMatch(/Nothing waits on you/));
  expect(homeLink().querySelector("[data-inbox-count]")).toBe(null);
});

test("a new install's Home lists each setup problem with the page that fixes it, and the nav counts them", async () => {
  serve("empty");
  await openApp("#/");
  await eventually(() => expect(query("h1").textContent).toBe("3 setup problems need you, no jobs are on the line"));
  expect(window.location.hash, "Home stays the start page").toBe("#/");
  const rows = queryAll("[data-inbox-setup]");
  expect(rows.map(row => row.dataset.inboxSetup)).toStrictEqual(["GitHub", "Runner", "Projects"]);
  expect(rows[1].textContent).toMatch(/Needs setting up.*No runner has connected yet\. Start one with jidoka runner start/);
  expect(rows.map(row => [...row.querySelectorAll("a")].map(link => [link.textContent?.replace(" (opens in a new tab)", ""), link.getAttribute("href")]))).toStrictEqual([
    [["Open GitHub settings", "#/settings/integrations/github"], ["Read how", "https://github.com/LeonBerner/jidoka/blob/main/docs/github-app.md"]],
    [["Open Runners", "#/runners"]],
    [["Open Projects settings", "#/settings/projects"]],
  ]);
  expect(homeLink().getAttribute("aria-label")).toBe("Home, 3 waiting on you");
});

test("an inbox that fails to load says so and retries", async () => {
  const api = serve("error");
  await openApp("#/home");
  await eventually(() => expect(document.querySelector('[data-slot="error-banner"]')?.textContent || "").toMatch(/Couldn’t load jobs/));
  const before = inboxCalls(api).length;
  await click(buttonNamed("Retry"));
  await eventually(() => expect(inboxCalls(api).length > before).toBeTruthy());
});

// lamps reads a row's step lamps: each step's name and the state it is lit in.
const lamps = (row: HTMLElement) => queryAll('[data-slot="step-lamp"]', row).map(lamp => [lamp.firstChild?.nextSibling?.textContent, lamp.dataset.andon]);

test("Home heads its page with what needs me and what is on the line, and shows each job on the line with its steps as lamps", async () => {
  fromFixtures();
  await openApp("#/home");
  await eventually(() => expect(query("h1").textContent).toBe("3 jobs need you, 3 are on the line"));
  expect(homeLink().getAttribute("aria-label"), "the nav counts what Needs you lists").toBe("Home, 3 waiting on you");
  const line = (id: string) => query(`[data-home-line="${id}"]`);
  await eventually(() => expect(line("j_running").getAttribute("aria-busy")).toBe(null));
  expect(queryAll("[data-home-line]").map(row => row.dataset.homeLine), "a runner's jobs, then CI, then the queue").toStrictEqual(["j_running", "j_rate_limit", "j_queued"]);
  expect(lamps(line("j_running")), "the step its runner is on is running").toStrictEqual([["checkout", "done"], ["implement", "running"], ["publish", "queued"], ["merge-gate", "queued"], ["merge", "queued"]]);
  expect(line("j_running").textContent).toMatch(/Running·acme\/api·implement/);
  expect(line("j_rate_limit").textContent).toMatch(/^Rate limit the password reset endpoint.*Waiting for CI/);
  expect(query<HTMLAnchorElement>("a.pr-chip", line("j_rate_limit")).href, "with its pull request").toBe("https://github.com/acme/api/pull/2056");
  expect(line("j_queued").textContent).toMatch(/Waiting for a runner with Codex/);
});

test("Home lists what shipped today with its pull request and spend, and leaves yesterday's out", async () => {
  fromFixtures();
  await openApp("#/home");
  await eventually(() => expect(queryAll("[data-home-shipped]").map(row => row.dataset.homeShipped)).toStrictEqual(["j_done", "j_dep_bump"]));
  const shipped = query('[data-home-shipped="j_done"]');
  await eventually(() => expect(shipped.textContent).toMatch(/\$1\.70/));
  expect(query<HTMLAnchorElement>('a[data-slot="status-badge"]', shipped).href).toBe("https://github.com/acme/api/pull/2041");
});

test("Needs you shows a held pull request with its risk and a link to it, and a failure with the step it stopped at", async () => {
  fromFixtures();
  await openApp("#/home");
  await eventually(() => query('[data-inbox-hold="j_review"]'));
  const hold = query('[data-inbox-hold="j_review"]');
  expect(query("[data-risk]", hold).textContent).toBe("Medium risk");
  expect(hold.textContent).toMatch(/someone who owns billing should confirm/);
  const review = query<HTMLAnchorElement>("a[target=_blank]", hold);
  expect([review.textContent, review.href]).toStrictEqual(["Review pull request #1287 (opens in a new tab)", "https://github.com/acme/web/pull/1287"]);
  expect(queryAll("[data-inbox-gate], [data-inbox-hold], [data-inbox-failed]").map(row => row.dataset.inboxGate ?? row.dataset.inboxHold ?? row.dataset.inboxFailed), "gates, then held pull requests, then my failures").toStrictEqual(["j_gate", "j_review", "j_failed"]);
  await eventually(() => expect(query('[data-inbox-failed="j_failed"]').textContent).toMatch(/checkout.*target base branch 'release\/2026\.06/));
});

test("a held pull request merges from Home once the dialog has read why it waits", async () => {
  const fixtures = loadScenario("factory");
  let answer = () => {};
  const read = new Promise<void>(resolve => { answer = resolve; });
  const api = fromFixtures()
    .on(JobService.method.mergePullRequest, () => ({}))
    .on(JobService.method.getJob, async (_, call) => {
      await read;
      const { status, body } = respond(fixtures, call.http, call.url);
      return Response.json(body, { status });
    });
  await openApp("#/home");
  await eventually(() => query('[data-inbox-hold="j_review"]'));
  await click(buttonNamed("Merge", query('[data-inbox-hold="j_review"]')));
  const dialog = () => query("[data-merge-dialog]");
  expect(buttonNamed("Merge pull request", dialog()).disabled, "Merge waits for the reason").toBe(true);
  answer();
  await eventually(() => expect(query("[data-merge-hold]", dialog()).textContent).toMatch(/^Left open: merge gate requires human review \(medium risk\): Touches the delivery retry query/));
  expect(buttonNamed("Merge pull request", dialog()).disabled).toBe(false);
  expect(query("h2", dialog()).textContent).toBe("Merge pull request #1287");

  await click(buttonNamed("Merge pull request", dialog()));
  await eventually(() => expect(document.querySelector("[data-merge-dialog]")).toBe(null));
  expect(api.calls(JobService.method.mergePullRequest).map(call => call.wire)).toStrictEqual([{ jobId: "j_review" }]);
});

test("the side column counts the runners that hold a job, sums up the week and names the next automations", async () => {
  fromFixtures();
  await openApp("#/home");
  const glance = (id: string) => query(`[aria-labelledby="${id}"]`);
  await eventually(() => expect(glance("home-up-next").getAttribute("aria-busy")).toBe(null));
  expect(queryAll("dt, dd", glance("home-runners")).map(cell => cell.textContent)).toStrictEqual(["Busy", "1 of 3", "Not responding", "ci-runner-old"]);
  expect(queryAll("dt", glance("home-week")).map(cell => cell.textContent)).toStrictEqual(["Merged without a person", "Success rate", "Median time to merge", "Spend"]);
  expect(queryAll("dt", glance("home-up-next")).length, "the three a schedule starts soonest").toBe(3);
});

test("the composer starts a job with CreateJob and opens it, with ⌘ Enter as with its button", async () => {
  const api = fromFixtures().on(JobService.method.createJob, ({ repository }) => ({ job: job({ id: "j_new", repository }), created: true }));
  await openApp("#/home");
  await eventually(() => query("[data-composer]"));
  const start = query<HTMLButtonElement>('[data-composer] button[type="submit"]');
  expect(start.textContent, "the shortcut is shown beside the words").toMatch(/^Start job(Ctrl ↵|⌘↵)$/);
  await click(start);
  expect(document.activeElement?.id, "an empty prompt is the field to fix").toBe("home-prompt");
  expect(api.calls(JobService.method.createJob)).toStrictEqual([]);

  await setValue(query<HTMLTextAreaElement>("#home-prompt"), "Add an index on invoices.customer_id");
  await setValue(query<HTMLSelectElement>('select[aria-label="Harness"]'), "codex");
  await setValue(query<HTMLInputElement>('input[aria-label="Model"]'), "gpt-5-codex");
  await press(query("#home-prompt"), "Enter", { metaKey: true });
  await eventually(() => expect(window.location.hash).toBe("#/jobs/j_new"));
  const [started] = api.calls(JobService.method.createJob);
  expect({ ...started.wire, key: typeof started.wire.key }).toMatchObject({ key: "string", repository: "acme/api", pipeline: "default", harness: "codex", model: "gpt-5-codex", prompt: "Add an index on invoices.customer_id" });
});

test("Save as automation sends the composer's fields with CreateAutomation, under a name it suggests", async () => {
  const api = fromFixtures().on(AutomationService.method.createAutomation, ({ name, spec }) => ({ automation: { name, spec } }));
  await openApp("#/home");
  await eventually(() => query("[data-composer]"));
  await setValue(query<HTMLTextAreaElement>("#home-prompt"), "Review open pull requests and report the ready ones");
  await click(buttonNamed("Save as automation"));
  const name = query<HTMLInputElement>("#home-automation-name");
  expect(name.value).toBe("review-open-pull-requests-and-report-the");
  await setValue(name, "pr-report");
  await click(buttonNamed("Save automation"));
  await eventually(() => expect(query('[role="status"]', query("main")).textContent).toMatch(/Saved as automation pr-report/));
  expect(api.calls(AutomationService.method.createAutomation).map(call => call.wire)).toStrictEqual([
    { name: "pr-report", spec: { repository: "acme/api", pipeline: "default", prompt: "Review open pull requests and report the ready ones" } },
  ]);
  expect(api.calls(JobService.method.createJob), "saving starts nothing").toStrictEqual([]);
});

test("a viewer's Home has no composer", async () => {
  fromFixtures("viewer");
  await openApp("#/home");
  await eventually(() => query("[data-home-line]"));
  expect(document.querySelector("[data-composer]")).toBe(null);
  expect(queryAll("button").some(button => button.textContent?.includes("Start job"))).toBe(false);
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
  expect(activeOption(field).textContent, "the gate waiting on me comes first").toMatch(/^Backfill the customer region column/);

  await setValue(field, "runners");
  await eventually(() => expect(liveRegion().textContent).toBe("1 result"));
  expect(activeOption(field).textContent).toBe("Runners");
  await press(field, "Enter");
  await eventually(() => expect(window.location.hash).toBe("#/runners"));
  expect(document.querySelector('[role="dialog"]'), "running a command closes the palette").toBe(null);
});

test("the palette lists shortcuts beside their commands and moves with the arrow keys", async () => {
  serve();
  await openApp("#/insights");
  await eventually(() => homeLink());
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
  await openApp("#/insights");
  await eventually(() => homeLink());
  const field = await palette();
  await eventually(() => expect(api.calls(JobService.method.listJobs).some(call => !call.request.states.length && call.request.sort === JobSort.UPDATED && call.request.limit === 100)).toBeTruthy());
  for (const search of ["invoice rounding", "j_failed", "release"]) {
    await setValue(field, search);
    await eventually(() => expect(queryAll('[role="option"]').some(option => option.textContent?.startsWith("Backport the invoice rounding fix")), search).toBeTruthy());
  }
  await setValue(field, "j_failed");
  await eventually(() => expect(activeOption(field).textContent).toMatch(/Backport the invoice rounding fix/));
  await press(field, "Enter");
  await eventually(() => expect(window.location.hash).toBe("#/jobs/j_failed"));
});

test("Enter on a gate in the palette opens its job at the gate panel and decides nothing", async () => {
  const api = serve();
  await openApp("#/insights");
  await eventually(() => expect(homeLink().getAttribute("aria-label")).toBe("Home, 2 waiting on you"));
  const field = await palette();
  await setValue(field, "approve");
  await eventually(() => expect(activeOption(field).textContent).toMatch(/^Backfill the customer region column.*Gate approve-migration in acme\/api$/));
  await press(field, "Enter");

  await eventually(() => expect(window.location.hash).toBe("#/jobs/j_gate"));
  expect(document.querySelector('[role="dialog"]'), "going to the gate closes the palette").toBe(null);
  await eventually(() => query("[data-gate]"));
  expect(decisions(api), "only the gate panel decides").toStrictEqual([]);
  expect(homeLink().getAttribute("aria-label")).toBe("Home, 2 waiting on you");
});

test("a viewer's palette has no gates and no new job", async () => {
  serve("viewer");
  await openApp("#/jobs");
  await eventually(() => homeLink());
  await palette();
  const labels = queryAll('[role="option"]').map(option => option.textContent ?? "");
  expect(document.getElementById("palette-group-waiting-on-you")).toBe(null);
  expect(labels.some(label => label.startsWith("Start a new job"))).toBe(false);
  expect(labels.includes("My account")).toBeTruthy();
});
