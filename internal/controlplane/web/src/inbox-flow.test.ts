// The inbox and the command palette, in the whole app. Everything but the jobs
// comes from the browser tests' fixture scenarios (e2e/fixtures/), so both kinds
// of test read the same install; the jobs are the factory's, served the way
// JobService answers them.
import { expect, test, type TestContext } from "vitest";
import { act } from "react";
import type { Root } from "react-dom/client";
import { JSDOM } from "jsdom";
import { loadScenario, now, respond } from "../e2e/fixtures.js";
import { connectFailure, connectReply, connectRequest, type FetchInput, type Job } from "./test-fixtures";

import * as c from "./test-fixtures";
import { query, queryAll } from "./test-dom";
const { JobState, job } = c;

const globals = ["window", "document", "navigator", "localStorage", "Node", "Event", "CustomEvent", "KeyboardEvent", "MouseEvent", "FocusEvent", "HashChangeEvent", "HTMLElement", "MutationObserver", "getComputedStyle", "requestAnimationFrame", "cancelAnimationFrame", "fetch", "IS_REACT_ACT_ENVIRONMENT"];

// The fields of a JobService request these tests read, as protobuf JSON.
type JobCall = { jobId?: string; reason?: string; states?: string[]; sort?: string; limit?: number };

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

// jobService answers JobService from a list of jobs. A decision removes the
// job from the ones that wait, as the control plane does once a gate is decided.
function jobService(jobs: Job[]) {
  let decided = new Set<string>();
  return {
    answer(url: FetchInput, request: JobCall = {}) {
      const procedure = new URL(String(url), "http://localhost").pathname.split("/").pop();
      if (procedure === "ApproveGate" || procedure === "DenyGate") {
        decided = new Set([...decided, request.jobId ?? ""]);
        return connectReply({});
      }
      const live = jobs.filter(item => !decided.has(item.id));
      const states = (request.states ?? []).map(name => c.JobState[name.replace(/^JOB_STATE_/, "") as keyof typeof c.JobState]);
      const matching = states.length ? live.filter(item => states.includes(item.state)) : live;
      return c.reply(c.ListJobsResponseSchema, c.listJobs({ jobs: matching.slice(0, request.limit ?? matching.length) }));
    },
  };
}

// mount opens the app at hash against a fixture scenario. answer can replace
// the response to a call: it gets the method, the URL and the Connect request,
// and returns a Response or nothing. Every request is recorded in requests.
async function mount(context: TestContext, hash: string, { scenario = "factory", answer }: { scenario?: string; answer?: (method: string, url: string, request: JobCall | undefined) => Response | undefined } = {}) {
  const fixtures = loadScenario(scenario);
  const service = jobService(scenario === "empty" ? [] : factoryJobs);
  const dom = new JSDOM('<div id="root"></div>', { url: `http://localhost/${hash}`, pretendToBeVisual: true });
  const previous = new Map<string, PropertyDescriptor | undefined>();
  for (const name of globals) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }
  const realNow = Date.now;
  Date.now = () => Date.parse(now);
  const requests: { method: string; url: string; body?: JobCall }[] = [];
  globalThis.fetch = async (url, options = {}) => {
    const method = options.method || "GET";
    const connect = String(url).startsWith("/api/jidoka.v1.");
    const request = connect ? connectRequest<JobCall>(url, options) : undefined;
    requests.push({ method, url: connect ? String(url).replace(/\?.*/, "") : String(url), body: connect ? request : typeof options.body === "string" ? JSON.parse(options.body) : undefined });
    const replaced = answer?.(method, String(url), request);
    if (replaced) return replaced;
    if (String(url).startsWith("/api/jidoka.v1.JobService/")) {
      return scenario === "error" ? connectFailure("internal", "Couldn’t load jobs: the database did not answer within 5s.") : service.answer(url, request);
    }
    const { status, body } = respond(fixtures, method, String(url));
    if (connect) return status < 400 ? connectReply(body) : connectFailure("internal", (body as { error: string }).error);
    return Response.json(body, { status });
  };
  let root: Root | undefined;
  context.onTestFinished(async () => {
    Reflect.set(globalThis, "IS_REACT_ACT_ENVIRONMENT", true);
    await act(async () => root?.unmount());
    dom.window.close();
    Date.now = realNow;
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else Reflect.deleteProperty(globalThis, name);
    }
  });
  Reflect.set(globalThis, "IS_REACT_ACT_ENVIRONMENT", false);
  root = (await (await import("@/main"))).appRoot;
  Reflect.set(globalThis, "IS_REACT_ACT_ENVIRONMENT", true);
  return { requests, window: dom.window };
}

async function eventually(check: () => void, attempts = 100) {
  for (let i = 0; i < attempts; i++) {
    try { check(); return; } catch (error) { if (i === attempts - 1) throw error; }
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }
}

async function type(element: HTMLInputElement, value: string) {
  const setter = Object.getOwnPropertyDescriptor(Object.getPrototypeOf(element), "value")?.set;
  if (!setter) throw new Error("the element has no value setter");
  await act(async () => {
    setter.call(element, value);
    element.dispatchEvent(new window.Event("input", { bubbles: true }));
  });
}

async function press(target: Element, key: string, init: KeyboardEventInit = {}) {
  await act(async () => { target.dispatchEvent(new window.KeyboardEvent("keydown", { key, bubbles: true, cancelable: true, ...init })); });
}

const buttonNamed = (name: string, scope: ParentNode = document) => {
  const found = queryAll<HTMLButtonElement>("button", scope).find(button => button.textContent?.trim() === name);
  if (!found) throw new Error(`no button named ${name}`);
  return found;
};
const inboxLink = () => query('nav[aria-label="Primary"] a[href="#/inbox"]');
const gateTicket = { id: "t_gate", title: "Backfill the customer region column before the EU split" };
const decisions = (requests: { method: string }[]) => requests.filter(request => request.method === "POST");
const inboxCalls = (requests: { url: string; body?: JobCall }[]) => requests.filter(request => request.url.endsWith("/ListJobs") && request.body?.states?.length);

test("the inbox lists the gate I can decide and the job I started that failed, and the nav counts them", { timeout: 30000 }, async context => {
  const { requests } = await mount(context, "#/inbox");
  await eventually(() => expect(document.querySelector("h1")?.textContent).toBe("Inbox"));
  await eventually(() => expect(document.querySelector(`[data-inbox-gate="${gateTicket.id}"]`)).toBeTruthy());
  expect(queryAll("[data-inbox-failed]").map(row => row.dataset.inboxFailed), "a failed job someone else started is not mine").toStrictEqual(["t_failed"]);
  expect(inboxLink().getAttribute("aria-label")).toBe("Inbox, 2 waiting on you");
  expect(inboxLink().getAttribute("aria-current")).toBe("page");
  expect(query("[data-inbox-count]", inboxLink()).textContent).toBe("2");
  expect(query(`[data-inbox-gate="${gateTicket.id}"]`).textContent).toMatch(/Apply this backfill to production\?/);
  expect(inboxCalls(requests)[0].body).toStrictEqual({ states: ["JOB_STATE_WAITING", "JOB_STATE_FAILED"], sort: "JOB_SORT_UPDATED", limit: 100 });
});

test("a gate approved from the inbox sends the decision with its reason and leaves the inbox", { timeout: 30000 }, async context => {
  const { requests } = await mount(context, "#/inbox");
  await eventually(() => expect(document.querySelector(`[data-inbox-gate="${gateTicket.id}"]`)).toBeTruthy());
  const gate = query(`[data-inbox-gate="${gateTicket.id}"]`);
  const reason = query<HTMLInputElement>("input", gate);
  expect(query(`label[for="${reason.id}"]`).textContent).toBe(`Reason for ${gateTicket.title}`);
  await type(reason, "Checked the plan with the DBA");
  await act(async () => buttonNamed("Approve", gate).click());

  await eventually(() => expect(document.querySelector(`[data-inbox-gate="${gateTicket.id}"]`)).toBe(null));
  expect(decisions(requests)).toStrictEqual([{ method: "POST", url: "/api/jidoka.v1.JobService/ApproveGate", body: { jobId: "t_gate", reason: "Checked the plan with the DBA" } }]);
  await eventually(() => expect(inboxLink().getAttribute("aria-label")).toBe("Inbox, 1 waiting on you"));
});

test("a gate denied from the inbox sends a denial", { timeout: 30000 }, async context => {
  const { requests } = await mount(context, "#/inbox");
  await eventually(() => expect(document.querySelector(`[data-inbox-gate="${gateTicket.id}"]`)).toBeTruthy());
  await act(async () => buttonNamed("Deny", query(`[data-inbox-gate="${gateTicket.id}"]`)).click());
  await eventually(() => expect(document.querySelector(`[data-inbox-gate="${gateTicket.id}"]`)).toBe(null));
  expect(decisions(requests)).toStrictEqual([{ method: "POST", url: "/api/jidoka.v1.JobService/DenyGate", body: { jobId: "t_gate" } }]);
});

test("a decision the API refuses stays in the inbox with the reason it failed", { timeout: 30000 }, async context => {
  await mount(context, "#/inbox", {
    answer: (method, url) => (url.startsWith("/api/jidoka.v1.JobService/ApproveGate") ? connectFailure("failed_precondition", "The gate was already decided.") : undefined),
  });
  await eventually(() => expect(document.querySelector(`[data-inbox-gate="${gateTicket.id}"]`)).toBeTruthy());
  await act(async () => buttonNamed("Approve", query(`[data-inbox-gate="${gateTicket.id}"]`)).click());
  await eventually(() => expect(document.querySelector('[data-inbox-gate] [role="alert"]')?.textContent).toBe("The gate was already decided."));
});

test("a viewer has nothing to decide: no count, no buttons, and words that say why", { timeout: 30000 }, async context => {
  await mount(context, "#/inbox", { scenario: "viewer" });
  await eventually(() => expect(document.querySelector('[data-slot="empty-state"]')?.textContent || "").toMatch(/Gates wait for an operator or an admin/));
  expect(document.querySelector("[data-inbox-gate]")).toBe(null);
  expect(inboxLink().querySelector("[data-inbox-count]")).toBe(null);
  expect(inboxLink().getAttribute("aria-label"), "the link is just Inbox").toBe(null);
});

test("with nothing waiting the inbox says what belongs there", { timeout: 30000 }, async context => {
  await mount(context, "#/inbox", { scenario: "empty" });
  await eventually(() => expect(document.querySelector('[data-slot="empty-state"]')?.textContent || "").toMatch(/Nothing waits on you/));
  expect(inboxLink().querySelector("[data-inbox-count]")).toBe(null);
});

test("an inbox that fails to load says so and retries", { timeout: 30000 }, async context => {
  const { requests } = await mount(context, "#/inbox", { scenario: "error" });
  await eventually(() => expect(document.querySelector('[data-slot="error-banner"]')?.textContent || "").toMatch(/Couldn’t load jobs/));
  const before = inboxCalls(requests).length;
  await act(async () => buttonNamed("Retry").click());
  await eventually(() => expect(inboxCalls(requests).length > before).toBeTruthy());
});

// palette opens the palette with Ctrl+K and returns its search field.
async function palette() {
  await press(document.body, "k", { ctrlKey: true });
  const search = '[role="dialog"] input[role="combobox"]';
  await eventually(() => expect(document.querySelector(search)).toBeTruthy());
  return query<HTMLInputElement>(search);
}

const activeOption = (field: HTMLInputElement) => query(`[id="${field.getAttribute("aria-activedescendant")}"]`);
const liveRegion = () => query('[role="dialog"] [role="status"][aria-live="polite"]');

test("Ctrl+K opens the palette on the search field, and the arrow keys and Enter go to a page", { timeout: 30000 }, async context => {
  await mount(context, "#/jobs");
  await eventually(() => expect(document.querySelector("h1")?.textContent).toBe("Jobs"));
  const field = await palette();
  expect(document.activeElement, "the search field has focus").toBe(field);
  expect(field.getAttribute("aria-controls")).toBe("palette-results");
  expect(activeOption(field).getAttribute("aria-selected")).toBe("true");
  expect(activeOption(field).textContent, "the gate waiting on me comes first").toMatch(/Approve “Backfill the customer region column/);

  await type(field, "runners");
  await eventually(() => expect(liveRegion().textContent).toBe("1 result"));
  expect(activeOption(field).textContent).toBe("Runners");
  await press(field, "Enter");
  await eventually(() => expect(window.location.hash).toBe("#/runners"));
  expect(document.querySelector('[role="dialog"]'), "running a command closes the palette").toBe(null);
});

test("the palette lists shortcuts beside their commands and moves with the arrow keys", { timeout: 30000 }, async context => {
  await mount(context, "#/dashboard");
  await eventually(() => expect(inboxLink()).toBeTruthy());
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

  await type(field, "no such thing");
  await eventually(() => expect(liveRegion().textContent).toBe("No results for no such thing"));
  expect(field.getAttribute("aria-expanded")).toBe("false");
});

test("the palette finds a job by title, ID or repository and opens it", { timeout: 30000 }, async context => {
  const { requests } = await mount(context, "#/dashboard");
  await eventually(() => expect(inboxLink()).toBeTruthy());
  const field = await palette();
  await eventually(() => expect(requests.some(request => request.url.endsWith("/ListJobs") && !request.body?.states && request.body?.sort === "JOB_SORT_UPDATED" && request.body?.limit === 100)).toBeTruthy());
  for (const query of ["invoice rounding", "t_failed", "release"]) {
    await type(field, query);
    await eventually(() => expect(queryAll('[role="option"]').some(option => option.textContent?.startsWith("Backport the invoice rounding fix")), query).toBeTruthy());
  }
  await type(field, "t_failed");
  await eventually(() => expect(activeOption(field).textContent).toMatch(/Backport the invoice rounding fix/));
  await press(field, "Enter");
  await eventually(() => expect(window.location.hash).toBe("#/jobs/t_failed"));
});

test("a gate approved from the palette sends the same decision and says so", { timeout: 30000 }, async context => {
  const { requests } = await mount(context, "#/dashboard");
  await eventually(() => expect(inboxLink().getAttribute("aria-label")).toBe("Inbox, 2 waiting on you"));
  const field = await palette();
  await type(field, "backfill");
  await eventually(() => expect(activeOption(field).textContent).toMatch(/^Approve “Backfill the customer region column/));
  await press(field, "Enter");

  await eventually(() => expect(liveRegion().textContent).toMatch(/^Approved\. “Backfill the customer region column before the EU split” runs on\.$/));
  expect(decisions(requests)).toStrictEqual([{ method: "POST", url: "/api/jidoka.v1.JobService/ApproveGate", body: { jobId: "t_gate" } }]);
  await eventually(() => expect(inboxLink().getAttribute("aria-label")).toBe("Inbox, 1 waiting on you"));
  expect(document.querySelector('[role="dialog"]'), "the palette stays open, so the result is read out").toBeTruthy();
});

test("a viewer's palette has no gates and no new job", { timeout: 30000 }, async context => {
  await mount(context, "#/jobs", { scenario: "viewer" });
  await eventually(() => expect(inboxLink()).toBeTruthy());
  await palette();
  const labels = queryAll('[role="option"]').map(option => option.textContent ?? "");
  expect(labels.some(label => label.startsWith("Approve"))).toBe(false);
  expect(labels.some(label => label.startsWith("Start a new job"))).toBe(false);
  expect(labels.includes("My Account")).toBeTruthy();
});
