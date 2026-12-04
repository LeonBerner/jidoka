// The inbox and the command palette, in the whole app, against the browser
// tests' fixture scenarios (e2e/fixtures/), so both kinds of test read the
// same install.
import assert from "node:assert/strict";
import test from "node:test";
import { act } from "react";
import { JSDOM } from "jsdom";
import { createServer } from "vite";
import { loadScenario, now, respond } from "../e2e/fixtures.js";

const globals = ["window", "document", "navigator", "localStorage", "Node", "Event", "CustomEvent", "KeyboardEvent", "MouseEvent", "FocusEvent", "HashChangeEvent", "HTMLElement", "MutationObserver", "getComputedStyle", "requestAnimationFrame", "cancelAnimationFrame", "fetch", "IS_REACT_ACT_ENVIRONMENT"];

// mount opens the app at hash against a fixture scenario. answer can replace
// a response; every request is recorded in requests.
async function mount(context, hash, { scenario = "factory", answer } = {}) {
  const fixtures = loadScenario(scenario);
  const dom = new JSDOM('<div id="root"></div>', { url: `http://localhost/${hash}`, pretendToBeVisual: true });
  const previous = new Map();
  for (const name of globals) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }
  const realNow = Date.now;
  Date.now = () => Date.parse(now);
  const requests = [];
  globalThis.fetch = async (url, options = {}) => {
    const method = options.method || "GET";
    requests.push({ method, url, body: options.body ? JSON.parse(options.body) : undefined });
    const { status, body } = answer?.(method, url) || respond(fixtures, method, url);
    return { ok: status < 400, status, json: async () => body };
  };
  const server = await createServer({ server: { middlewareMode: true, hmr: false }, appType: "custom", logLevel: "silent" });
  let root;
  context.after(async () => {
    globalThis.IS_REACT_ACT_ENVIRONMENT = true;
    await act(async () => root?.unmount());
    await server.close();
    dom.window.close();
    Date.now = realNow;
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else delete globalThis[name];
    }
  });
  globalThis.IS_REACT_ACT_ENVIRONMENT = false;
  root = (await server.ssrLoadModule("/src/main.jsx")).appRoot;
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;
  return { requests, window: dom.window };
}

async function eventually(check, attempts = 100) {
  for (let i = 0; i < attempts; i++) {
    try { check(); return; } catch (error) { if (i === attempts - 1) throw error; }
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }
}

async function type(element, value) {
  const setter = Object.getOwnPropertyDescriptor(Object.getPrototypeOf(element), "value").set;
  await act(async () => {
    setter.call(element, value);
    element.dispatchEvent(new window.Event("input", { bubbles: true }));
  });
}

async function press(target, key, init = {}) {
  await act(async () => { target.dispatchEvent(new window.KeyboardEvent("keydown", { key, bubbles: true, cancelable: true, ...init })); });
}

const buttonNamed = (name, scope = document) => [...scope.querySelectorAll("button")].find(button => button.textContent.trim() === name);
const inboxLink = () => document.querySelector('nav[aria-label="Primary"] a[href="#/inbox"]');
const gateTicket = { id: "t_gate", title: "Backfill the customer region column before the EU split" };

// Once the gate is decided, the job no longer waits, and the inbox reload
// does not list it.
function decidedGate() {
  let decided = false;
  const factory = loadScenario("factory");
  return {
    answer(method, url) {
      if (method === "POST" && url.startsWith(`/api/v1/tickets/${gateTicket.id}/`)) decided = true;
      if (decided && method === "GET" && url.startsWith("/api/v1/tickets?state=waiting,failed")) {
        const { status, body } = respond(factory, method, url);
        return { status, body: { ...body, tickets: body.tickets.filter(ticket => ticket.id !== gateTicket.id) } };
      }
      return undefined;
    },
  };
}

test("the inbox lists the gate I can decide and the job I started that failed, and the nav counts them", { timeout: 30000 }, async context => {
  await mount(context, "#/inbox");
  await eventually(() => assert.equal(document.querySelector("h1")?.textContent, "Inbox"));
  await eventually(() => assert.ok(document.querySelector(`[data-inbox-gate="${gateTicket.id}"]`)));
  assert.deepEqual([...document.querySelectorAll("[data-inbox-failed]")].map(row => row.dataset.inboxFailed), ["t_failed"], "a failed job someone else started is not mine");
  assert.equal(inboxLink().getAttribute("aria-label"), "Inbox, 2 waiting on you");
  assert.equal(inboxLink().getAttribute("aria-current"), "page");
  assert.equal(inboxLink().querySelector("[data-inbox-count]").textContent, "2");
  assert.match(document.querySelector(`[data-inbox-gate="${gateTicket.id}"]`).textContent, /Apply this backfill to production\?/);
});

test("a gate approved from the inbox posts the decision with its reason and leaves the inbox", { timeout: 30000 }, async context => {
  const { answer } = decidedGate();
  const { requests } = await mount(context, "#/inbox", { answer });
  await eventually(() => assert.ok(document.querySelector(`[data-inbox-gate="${gateTicket.id}"]`)));
  const gate = document.querySelector(`[data-inbox-gate="${gateTicket.id}"]`);
  const reason = gate.querySelector("input");
  assert.equal(document.querySelector(`label[for="${reason.id}"]`).textContent, `Reason for ${gateTicket.title}`);
  await type(reason, "Checked the plan with the DBA");
  await act(async () => buttonNamed("Approve", gate).click());

  await eventually(() => assert.equal(document.querySelector(`[data-inbox-gate="${gateTicket.id}"]`), null));
  const decisions = requests.filter(request => request.method === "POST");
  assert.deepEqual(decisions, [{ method: "POST", url: "/api/v1/tickets/t_gate/approve", body: { reason: "Checked the plan with the DBA" } }]);
  await eventually(() => assert.equal(inboxLink().getAttribute("aria-label"), "Inbox, 1 waiting on you"));
});

test("a gate denied from the inbox posts a denial", { timeout: 30000 }, async context => {
  const { answer } = decidedGate();
  const { requests } = await mount(context, "#/inbox", { answer });
  await eventually(() => assert.ok(document.querySelector(`[data-inbox-gate="${gateTicket.id}"]`)));
  await act(async () => buttonNamed("Deny", document.querySelector(`[data-inbox-gate="${gateTicket.id}"]`)).click());
  await eventually(() => assert.equal(document.querySelector(`[data-inbox-gate="${gateTicket.id}"]`), null));
  assert.deepEqual(requests.filter(request => request.method === "POST").map(request => request.url), ["/api/v1/tickets/t_gate/deny"]);
});

test("a decision the API refuses stays in the inbox with the reason it failed", { timeout: 30000 }, async context => {
  await mount(context, "#/inbox", {
    answer: (method, url) => (method === "POST" && url === "/api/v1/tickets/t_gate/approve" ? { status: 409, body: { error: "The gate was already decided." } } : undefined),
  });
  await eventually(() => assert.ok(document.querySelector(`[data-inbox-gate="${gateTicket.id}"]`)));
  await act(async () => buttonNamed("Approve", document.querySelector(`[data-inbox-gate="${gateTicket.id}"]`)).click());
  await eventually(() => assert.equal(document.querySelector('[data-inbox-gate] [role="alert"]')?.textContent, "The gate was already decided."));
});

test("a viewer has nothing to decide: no count, no buttons, and words that say why", { timeout: 30000 }, async context => {
  await mount(context, "#/inbox", { scenario: "viewer" });
  await eventually(() => assert.match(document.querySelector('[data-slot="empty-state"]')?.textContent || "", /Gates wait for an operator or an admin/));
  assert.equal(document.querySelector("[data-inbox-gate]"), null);
  assert.equal(inboxLink().querySelector("[data-inbox-count]"), null);
  assert.equal(inboxLink().getAttribute("aria-label"), null, "the link is just Inbox");
});

test("with nothing waiting the inbox says what belongs there", { timeout: 30000 }, async context => {
  await mount(context, "#/inbox", { scenario: "empty" });
  await eventually(() => assert.match(document.querySelector('[data-slot="empty-state"]')?.textContent || "", /Nothing waits on you/));
  assert.equal(inboxLink().querySelector("[data-inbox-count]"), null);
});

test("an inbox that fails to load says so and retries", { timeout: 30000 }, async context => {
  const { requests } = await mount(context, "#/inbox", { scenario: "error" });
  await eventually(() => assert.match(document.querySelector('[data-slot="error-banner"]')?.textContent || "", /Couldn’t load jobs/));
  const before = requests.filter(request => request.url.includes("state=waiting,failed")).length;
  await act(async () => buttonNamed("Retry").click());
  await eventually(() => assert.ok(requests.filter(request => request.url.includes("state=waiting,failed")).length > before));
});

// palette opens the palette with Ctrl+K and returns its search field.
async function palette() {
  await press(document.body, "k", { ctrlKey: true });
  let field;
  await eventually(() => { field = document.querySelector('[role="dialog"] input[role="combobox"]'); assert.ok(field); });
  return field;
}

const activeOption = field => document.getElementById(field.getAttribute("aria-activedescendant"));
const liveRegion = () => document.querySelector('[role="dialog"] [role="status"][aria-live="polite"]');

test("Ctrl+K opens the palette on the search field, and the arrow keys and Enter go to a page", { timeout: 30000 }, async context => {
  await mount(context, "#/jobs");
  await eventually(() => assert.equal(document.querySelector("h1")?.textContent, "Jobs"));
  const field = await palette();
  assert.equal(document.activeElement, field, "the search field has focus");
  assert.equal(field.getAttribute("aria-controls"), "palette-results");
  assert.equal(activeOption(field).getAttribute("aria-selected"), "true");
  assert.match(activeOption(field).textContent, /Approve “Backfill the customer region column/, "the gate waiting on me comes first");

  await type(field, "runners");
  await eventually(() => assert.equal(liveRegion().textContent, "1 result"));
  assert.equal(activeOption(field).textContent, "Runners");
  await press(field, "Enter");
  await eventually(() => assert.equal(window.location.hash, "#/runners"));
  assert.equal(document.querySelector('[role="dialog"]'), null, "running a command closes the palette");
});

test("the palette lists shortcuts beside their commands and moves with the arrow keys", { timeout: 30000 }, async context => {
  await mount(context, "#/dashboard");
  await eventually(() => assert.ok(inboxLink()));
  const field = await palette();
  const options = [...document.querySelectorAll('[role="option"]')];
  const newJob = options.find(option => option.textContent.startsWith("Start a new job"));
  assert.equal(newJob.querySelector(".sr-only").textContent, ", shortcut N", "a screen reader hears the shortcut");

  const first = field.getAttribute("aria-activedescendant");
  await press(field, "ArrowDown");
  assert.equal(field.getAttribute("aria-activedescendant"), options[1].id);
  await press(field, "ArrowUp");
  await press(field, "ArrowUp");
  assert.equal(field.getAttribute("aria-activedescendant"), options.at(-1).id, "up from the first wraps to the last");
  await press(field, "ArrowDown");
  assert.equal(field.getAttribute("aria-activedescendant"), first);

  await type(field, "no such thing");
  await eventually(() => assert.equal(liveRegion().textContent, "No results for no such thing"));
  assert.equal(field.getAttribute("aria-expanded"), "false");
});

test("the palette finds a job by title, ID or repository and opens it", { timeout: 30000 }, async context => {
  const { requests } = await mount(context, "#/dashboard");
  await eventually(() => assert.ok(inboxLink()));
  const field = await palette();
  await eventually(() => assert.ok(requests.some(request => request.url === "/api/v1/tickets?sort=updated&limit=100")));
  for (const query of ["invoice rounding", "t_failed", "release"]) {
    await type(field, query);
    await eventually(() => assert.ok([...document.querySelectorAll('[role="option"]')].some(option => option.textContent.startsWith("Backport the invoice rounding fix")), query));
  }
  await type(field, "t_failed");
  await eventually(() => assert.match(activeOption(field).textContent, /Backport the invoice rounding fix/));
  await press(field, "Enter");
  await eventually(() => assert.equal(window.location.hash, "#/jobs/t_failed"));
});

test("a gate approved from the palette posts the same decision and says so", { timeout: 30000 }, async context => {
  const { answer } = decidedGate();
  const { requests } = await mount(context, "#/dashboard", { answer });
  await eventually(() => assert.equal(inboxLink().getAttribute("aria-label"), "Inbox, 2 waiting on you"));
  const field = await palette();
  await type(field, "backfill");
  await eventually(() => assert.match(activeOption(field).textContent, /^Approve “Backfill the customer region column/));
  await press(field, "Enter");

  await eventually(() => assert.match(liveRegion().textContent, /^Approved\. “Backfill the customer region column before the EU split” runs on\.$/));
  assert.deepEqual(requests.filter(request => request.method === "POST"), [{ method: "POST", url: "/api/v1/tickets/t_gate/approve", body: undefined }]);
  await eventually(() => assert.equal(inboxLink().getAttribute("aria-label"), "Inbox, 1 waiting on you"));
  assert.ok(document.querySelector('[role="dialog"]'), "the palette stays open, so the result is read out");
});

test("a viewer's palette has no gates and no new job", { timeout: 30000 }, async context => {
  await mount(context, "#/jobs", { scenario: "viewer" });
  await eventually(() => assert.ok(inboxLink()));
  await palette();
  const labels = [...document.querySelectorAll('[role="option"]')].map(option => option.textContent);
  assert.equal(labels.some(label => label.startsWith("Approve")), false);
  assert.equal(labels.some(label => label.startsWith("Start a new job")), false);
  assert.ok(labels.includes("My Account"));
});
