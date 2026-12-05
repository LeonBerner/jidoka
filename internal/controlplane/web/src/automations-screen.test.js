// The Automations screen as redesigned on the design system (#26): a schedule
// said in words beside its cron, a file's automation told apart from one saved
// in Jidoka, and dialogs that trap focus, close on Escape, give focus back and
// cannot be closed mid-request.
import assert from "node:assert/strict";
import test from "node:test";
import React, { act } from "react";
import { JSDOM } from "jsdom";
import { renderToStaticMarkup } from "react-dom/server";
import { createServer } from "vite";
import { connectFailure, connectReply, connectRequest, contract, isAutomationsCall, isPipelinesCall } from "./test-fixtures.js";

const now = Date.UTC(2026, 5, 1, 12, 0, 0);
const ago = seconds => new Date(now - seconds * 1000).toISOString();
const inHours = hours => new Date(now + hours * 3600 * 1000).toISOString();

const { JobState, automation, job, listAutomations, listPipelines, pipelineSpec, reply, ListAutomationsResponseSchema, ListPipelinesResponseSchema } = await contract();

const weekdays = automation({ name: "nightly-review", spec: { repository: "acme/web", pipeline: "default", schedule: "0 9 * * 1-5", timezone: "Europe/Oslo", prompt: "Review open pull requests." }, nextDue: inHours(2), editable: false, lastJob: { job: job({ id: "t_last", state: JobState.DONE, createdAt: ago(600), updatedAt: ago(300) }), outcome: "Reviewed 2 pull requests" } });
const unsayable = automation({ name: "odd-hours", spec: { repository: "acme/api", pipeline: "default", schedule: "*/7 * * * *", timezone: "UTC", prompt: "Sweep." }, nextDue: inHours(1), editable: true });
const manual = automation({ name: "triage", spec: { repository: "acme/api", pipeline: "default", harness: "codex", model: "gpt-5-codex", prompt: "Triage errors." }, editable: true });

// server loads the app's modules with a document in place. Radix reads
// whether there is a document once, when it first loads, and a dialog opened
// later never mounts if it loaded without one.
async function server(context) {
  const { cleanup } = setupDOM();
  const vite = await createServer({ server: { middlewareMode: true, hmr: false }, appType: "custom", logLevel: "silent" });
  context.after(async () => {
    await vite.close();
    cleanup();
  });
  return vite;
}

function listOf(AutomationList, automations, props = {}) {
  const html = renderToStaticMarkup(React.createElement(AutomationList, { automations, now, canRun: true, onRun() {}, onEdit() {}, onDelete() {}, ...props }));
  return new JSDOM(html).window.document;
}

test("a schedule reads in words first, with its cron and timezone, and the cron alone when the words would guess", async context => {
  const { AutomationList } = await (await server(context)).ssrLoadModule("/src/automations/automation-list.tsx");
  const document = listOf(AutomationList, [weekdays, unsayable, manual]);
  const row = name => document.querySelector(`tr[data-automation="${name}"]`);

  const said = row("nightly-review").querySelector("[data-schedule]");
  assert.equal(said.querySelector("[data-schedule-words]").textContent, "Weekdays at 09:00");
  assert.equal(said.querySelector("[data-schedule-cron]").textContent, "0 9 * * 1-5");
  assert.match(said.textContent, /Europe\/Oslo/);
  assert.equal(row("nightly-review").querySelector("[data-next-due]").textContent, "in 2h");
  assert.match(row("nightly-review").querySelector("[data-next-due]").title, /\d/, "the full time is in the title");

  const bare = row("odd-hours").querySelector("[data-schedule]");
  assert.equal(bare.querySelector("[data-schedule-words]"), null, "an expression it cannot say exactly gets no sentence");
  assert.equal(bare.querySelector("[data-schedule-cron]").textContent, "*/7 * * * *");

  assert.equal(row("triage").querySelector("[data-schedule]"), null);
  assert.match(row("triage").querySelector('[data-column="schedule"]').textContent, /^Manual$/);
  assert.match(row("triage").querySelector("[data-override]").textContent, /Codex\s*gpt-5-codex/);
});

test("an automation from a file is badged and read only, and one saved in Jidoka can be edited and deleted", async context => {
  const { AutomationList } = await (await server(context)).ssrLoadModule("/src/automations/automation-list.tsx");
  const document = listOf(AutomationList, [weekdays, manual]);
  const file = document.querySelector('tr[data-automation="nightly-review"]');
  const saved = document.querySelector('tr[data-automation="triage"]');

  assert.equal(file.dataset.source, "file");
  const badge = file.querySelector('[data-slot="badge"][data-source="file"]');
  assert.match(badge.textContent, /^File/);
  assert.equal(badge.getAttribute("tabindex"), "0", "the keyboard reaches the badge and its tooltip");
  assert.equal(badge.className.includes("status"), false, "a source is neutral, never a state's hue");
  assert.ok(file.querySelector('button[aria-label="Run nightly-review"]'), "a file's automation can still run");
  assert.equal(file.querySelector('[aria-label="Edit nightly-review"]'), null);
  assert.equal(file.querySelector('[aria-label="Delete nightly-review"]'), null);

  assert.equal(saved.dataset.source, "saved");
  assert.equal(saved.querySelector("[data-source]"), null);
  assert.ok(saved.querySelector('[aria-label="Edit triage"]'));
  assert.ok(saved.querySelector('[aria-label="Delete triage"]'));

  const viewer = listOf(AutomationList, [weekdays, manual], { canRun: false });
  assert.equal(viewer.querySelectorAll("tr[data-automation] button").length, 0, "a viewer starts and changes nothing");
});

test("the last run is a link to its job with its state as a badge", async context => {
  const { AutomationList } = await (await server(context)).ssrLoadModule("/src/automations/automation-list.tsx");
  const document = listOf(AutomationList, [weekdays, manual]);
  const link = document.querySelector('tr[data-automation="nightly-review"] a[data-last-run]');
  assert.equal(link.getAttribute("href"), "#/jobs/t_last");
  assert.equal(link.querySelector("[data-slot=status-badge]").dataset.andon, "done");
  assert.equal(link.querySelector("time").textContent, "5m ago");
  assert.match(document.querySelector('tr[data-automation="triage"]').textContent, /Never/);
});

function setupDOM() {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/automations", pretendToBeVisual: true });
  const previous = new Map();
  for (const name of ["window", "document", "navigator", "HTMLElement", "Element", "Node", "ShadowRoot", "MouseEvent", "KeyboardEvent", "Event", "CustomEvent", "MutationObserver", "getComputedStyle", "requestAnimationFrame", "cancelAnimationFrame", "localStorage", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;
  return {
    dom,
    cleanup() {
      dom.window.close();
      for (const [name, descriptor] of previous) {
        if (descriptor) Object.defineProperty(globalThis, name, descriptor);
        else delete globalThis[name];
      }
    },
  };
}

async function eventually(check, attempts = 80) {
  for (let i = 0; i < attempts; i++) {
    try { check(); return; } catch (error) { if (i === attempts - 1) throw error; }
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }
}

async function mount(context, automations, { onRequest } = {}) {
  const { dom, cleanup } = setupDOM();
  const vite = await createServer({ server: { middlewareMode: true, hmr: false }, appType: "custom", logLevel: "silent" });
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(document.getElementById("root"));
  context.after(async () => {
    await act(async () => root.unmount());
    await vite.close();
    cleanup();
  });
  let list = automations;
  const requests = [];
  globalThis.fetch = async (url, options = {}) => {
    const procedure = String(url).split("?")[0].split("/").pop();
    const method = options.method || "GET";
    if (method === "POST") requests.push({ procedure, message: connectRequest(url, options) });
    const held = onRequest?.(procedure);
    if (held) return held;
    if (url === "/api/v1/repositories") return { ok: true, status: 200, json: async () => ({ repositories: ["acme/web", "acme/api"] }) };
    if (isPipelinesCall(url, "ListPipelines")) return reply(ListPipelinesResponseSchema, listPipelines({ pipelines: [pipelineSpec({ name: "default" })], defaultPipeline: "default" }));
    if (isAutomationsCall(url, "ListAutomations")) return reply(ListAutomationsResponseSchema, listAutomations(list));
    if (isAutomationsCall(url, "DeleteAutomation")) {
      const { name } = connectRequest(url, options);
      list = list.filter(item => item.name !== name);
      return connectReply({});
    }
    if (isAutomationsCall(url, "RunAutomation")) return connectReply({ job: { id: "t_started" }, created: true });
    if (isAutomationsCall(url, "UpdateAutomation")) return connectReply({});
    throw new Error(`unexpected ${method} ${url}`);
  };
  const { AutomationsPage } = await vite.ssrLoadModule("/src/automations/automations-page.tsx");
  await act(async () => root.render(React.createElement(AutomationsPage, { runners: [], onSignedOut() {} })));
  await eventually(() => assert.ok(document.querySelector("tr[data-automation]")));
  return { dom, requests, root };
}

const press = (dom, element, key, init = {}) => act(async () => { element.dispatchEvent(new dom.window.KeyboardEvent("keydown", { key, bubbles: true, cancelable: true, ...init })); });
const click = (dom, element) => act(async () => { element.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true, cancelable: true })); });
const focus = element => act(async () => { element.focus(); });
const dialog = () => document.querySelector('[role="dialog"]');

test("Run opens a dialog that holds focus, closes on Escape and gives focus back to Run", { timeout: 30000 }, async context => {
  const { dom } = await mount(context, [weekdays, manual]);
  const run = document.querySelector('tr[data-automation="nightly-review"] button[aria-label="Run nightly-review"]');
  await focus(run);
  await click(dom, run);

  await eventually(() => assert.ok(dialog()));
  await eventually(() => assert.ok(dialog().contains(document.activeElement), "focus moves into the dialog"));
  assert.equal(document.activeElement.id, "automation-run-prompt", "to the prompt, which is what a run changes");
  assert.equal(dialog().getAttribute("aria-modal"), null, "Radix hides the rest of the page instead");
  assert.match(dialog().getAttribute("aria-labelledby") ? document.getElementById(dialog().getAttribute("aria-labelledby")).textContent : "", /Run nightly-review/);

  await press(dom, document.activeElement, "Escape");
  await eventually(() => assert.equal(dialog(), null, "Escape closes it"));
  await eventually(() => assert.ok(document.activeElement === run, "focus returns to the button that opened it"));
});

test("New automation opens on its name, and Escape returns focus to the button", { timeout: 30000 }, async context => {
  const { dom } = await mount(context, [manual]);
  const create = [...document.querySelectorAll("header button")].find(button => button.textContent.includes("New automation"));
  await focus(create);
  await click(dom, create);
  await eventually(() => assert.equal(document.activeElement?.id, "automation-edit-name"));
  await press(dom, document.activeElement, "Escape");
  await eventually(() => assert.equal(dialog(), null));
  await eventually(() => assert.ok(document.activeElement === create));
});

test("while a request is out the dialog cannot be closed, and it closes once the request is done", { timeout: 30000 }, async context => {
  let release;
  const held = new Promise(resolve => { release = resolve; });
  const { dom, requests } = await mount(context, [manual], {
    onRequest: procedure => (procedure === "UpdateAutomation" ? held.then(() => connectReply({})) : undefined),
  });
  const edit = document.querySelector('button[aria-label="Edit triage"]');
  await focus(edit);
  await click(dom, edit);
  await eventually(() => assert.equal(document.activeElement?.id, "automation-edit-prompt"));
  await eventually(() => assert.equal(document.querySelectorAll("#automation-edit-repo option").length, 2));

  await click(dom, dialog().querySelector('button[type="submit"]'));
  await eventually(() => assert.equal(requests.length, 1));
  assert.equal(requests[0].procedure, "UpdateAutomation");
  const submit = dialog().querySelector('button[type="submit"]');
  assert.equal(submit.disabled, true);
  assert.equal(submit.getAttribute("aria-busy"), "true");
  assert.match(submit.textContent, /Saving/);

  await press(dom, document.activeElement, "Escape");
  await click(dom, dialog().querySelector('button[aria-label="Close"]'));
  assert.ok(dialog(), "Escape and Close do nothing while it saves");
  assert.equal([...dialog().querySelectorAll("button")].find(button => button.textContent === "Cancel").disabled, true);

  await act(async () => release());
  await eventually(() => assert.equal(dialog(), null, "the saved dialog closes itself"));
  await eventually(() => assert.ok(document.activeElement === edit));
});

test("a run that starts after the page has gone does not pull the person to its job", { timeout: 30000 }, async context => {
  let release;
  const held = new Promise(resolve => { release = resolve; });
  const { dom, requests, root } = await mount(context, [manual], {
    onRequest: procedure => (procedure === "RunAutomation" ? held.then(() => connectReply({ job: { id: "t_late" }, created: true })) : undefined),
  });
  await click(dom, document.querySelector('button[aria-label="Run triage"]'));
  await eventually(() => assert.equal(document.querySelectorAll("#automation-run-repo option").length, 2));
  await click(dom, dialog().querySelector('button[type="submit"]'));
  await eventually(() => assert.equal(requests.length, 1));

  dom.window.location.hash = "#/runners";
  await act(async () => root.render(null));
  await act(async () => release());
  await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  assert.equal(dom.window.location.hash, "#/runners");
});

test("a failed request leaves the dialog open with the reason, and it closes again", { timeout: 30000 }, async context => {
  const { dom } = await mount(context, [manual], {
    onRequest: procedure => (procedure === "UpdateAutomation" ? connectFailure("invalid_argument", "schedule is not a cron expression") : undefined),
  });
  await click(dom, document.querySelector('button[aria-label="Edit triage"]'));
  await eventually(() => assert.equal(document.querySelectorAll("#automation-edit-repo option").length, 2));
  await click(dom, dialog().querySelector('button[type="submit"]'));
  await eventually(() => assert.match(dialog().querySelector('[data-slot="error-banner"][role="alert"]')?.textContent || "", /schedule is not a cron expression/));
  assert.equal(dialog().querySelector('button[type="submit"]').disabled, false, "it can be tried again");
  await press(dom, document.activeElement, "Escape");
  await eventually(() => assert.equal(dialog(), null));
});

test("Delete asks in place with ConfirmInline, Escape keeps the automation and returns focus to Delete, confirming deletes it", { timeout: 30000 }, async context => {
  const { dom, requests } = await mount(context, [weekdays, manual]);
  const row = () => document.querySelector('tr[data-automation="triage"]');
  const remove = row().querySelector('button[aria-label="Delete triage"]');
  await focus(remove);
  await click(dom, remove);

  const confirm = () => row().querySelector('[data-slot="confirm-inline"]');
  await eventually(() => assert.ok(confirm()));
  assert.equal(confirm().getAttribute("aria-label"), "Delete triage?");
  assert.equal(row().querySelector('button[aria-label="Run triage"]'), null, "it takes the place of the row's buttons");
  const keep = [...confirm().querySelectorAll("button")].find(button => button.textContent === "Keep");
  assert.ok(document.activeElement === keep, "focus goes to the way back");
  assert.deepEqual(requests, [], "nothing is deleted yet");

  await press(dom, keep, "Escape");
  await eventually(() => assert.equal(confirm(), null));
  await eventually(() => assert.ok(document.activeElement === row().querySelector(`button[aria-label="Delete triage"]`)));
  assert.deepEqual(requests, []);

  await click(dom, row().querySelector('button[aria-label="Delete triage"]'));
  await eventually(() => assert.ok(confirm()));
  await click(dom, [...confirm().querySelectorAll("button")].find(button => button.textContent === "Delete"));
  await eventually(() => assert.deepEqual(requests, [{ procedure: "DeleteAutomation", message: { name: "triage" } }]));
  await eventually(() => assert.equal(row(), null, "the row goes once the list reloads"));
  assert.ok(document.querySelector('tr[data-automation="nightly-review"]'));
});
