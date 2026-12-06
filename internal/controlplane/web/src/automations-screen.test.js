// The Automations screen as redesigned on the design system (#26): a schedule
// said in words beside its cron, a file's automation told apart from one saved
// in Jidoka, and dialogs that trap focus, close on Escape, give focus back and
// cannot be closed mid-request.
import { expect, test } from "vitest";
import React, { act } from "react";
import { JSDOM } from "jsdom";
import { renderToStaticMarkup } from "react-dom/server";
import { automation, connectFailure, connectReply, connectRequest, isAutomationsCall, isPipelinesCall, isSetupCall, job, JobState, listAutomations, ListAutomationsResponseSchema, listPipelines, ListPipelinesResponseSchema, pipelineSpec, reply } from "./test-fixtures.js";

const now = Date.UTC(2026, 5, 1, 12, 0, 0);
const ago = seconds => new Date(now - seconds * 1000).toISOString();
const inHours = hours => new Date(now + hours * 3600 * 1000).toISOString();


const weekdays = automation({ name: "nightly-review", spec: { repository: "acme/web", pipeline: "default", schedule: "0 9 * * 1-5", timezone: "Europe/Oslo", prompt: "Review open pull requests." }, nextDue: inHours(2), editable: false, lastJob: { job: job({ id: "t_last", state: JobState.DONE, createdAt: ago(600), updatedAt: ago(300) }), outcome: "Reviewed 2 pull requests" } });
const unsayable = automation({ name: "odd-hours", spec: { repository: "acme/api", pipeline: "default", schedule: "*/7 * * * *", timezone: "UTC", prompt: "Sweep." }, nextDue: inHours(1), editable: true });
const manual = automation({ name: "triage", spec: { repository: "acme/api", pipeline: "default", harness: "codex", model: "gpt-5-codex", prompt: "Triage errors." }, editable: true });

function listOf(AutomationList, automations, props = {}) {
  const html = renderToStaticMarkup(React.createElement(AutomationList, { automations, now, canRun: true, onRun() {}, onEdit() {}, onDelete() {}, ...props }));
  return new JSDOM(html).window.document;
}

test("a schedule reads in words first, with its cron and timezone, and the cron alone when the words would guess", async context => {
  const { AutomationList } = await (await import("@/automations/automation-list"));
  const document = listOf(AutomationList, [weekdays, unsayable, manual]);
  const row = name => document.querySelector(`tr[data-automation="${name}"]`);

  const said = row("nightly-review").querySelector("[data-schedule]");
  expect(said.querySelector("[data-schedule-words]").textContent).toBe("Weekdays at 09:00");
  expect(said.querySelector("[data-schedule-cron]").textContent).toBe("0 9 * * 1-5");
  expect(said.textContent).toMatch(/Europe\/Oslo/);
  expect(row("nightly-review").querySelector("[data-next-due]").textContent).toBe("in 2h");
  expect(row("nightly-review").querySelector("[data-next-due]").title, "the full time is in the title").toMatch(/\d/);

  const bare = row("odd-hours").querySelector("[data-schedule]");
  expect(bare.querySelector("[data-schedule-words]"), "an expression it cannot say exactly gets no sentence").toBe(null);
  expect(bare.querySelector("[data-schedule-cron]").textContent).toBe("*/7 * * * *");

  expect(row("triage").querySelector("[data-schedule]")).toBe(null);
  expect(row("triage").querySelector('[data-column="schedule"]').textContent).toMatch(/^Manual$/);
  expect(row("triage").querySelector("[data-override]").textContent).toMatch(/Codex\s*gpt-5-codex/);
});

test("an automation from a file is badged and read only, and one saved in Jidoka can be edited and deleted", async context => {
  const { AutomationList } = await (await import("@/automations/automation-list"));
  const document = listOf(AutomationList, [weekdays, manual]);
  const file = document.querySelector('tr[data-automation="nightly-review"]');
  const saved = document.querySelector('tr[data-automation="triage"]');

  expect(file.dataset.source).toBe("file");
  const badge = file.querySelector('[data-slot="badge"][data-source="file"]');
  expect(badge.textContent).toMatch(/^File/);
  expect(badge.getAttribute("tabindex"), "the keyboard reaches the badge and its tooltip").toBe("0");
  expect(badge.className.includes("status"), "a source is neutral, never a state's hue").toBe(false);
  expect(file.querySelector('button[aria-label="Run nightly-review"]'), "a file's automation can still run").toBeTruthy();
  expect(file.querySelector('[aria-label="Edit nightly-review"]')).toBe(null);
  expect(file.querySelector('[aria-label="Delete nightly-review"]')).toBe(null);

  expect(saved.dataset.source).toBe("saved");
  expect(saved.querySelector("[data-source]")).toBe(null);
  expect(saved.querySelector('[aria-label="Edit triage"]')).toBeTruthy();
  expect(saved.querySelector('[aria-label="Delete triage"]')).toBeTruthy();

  const viewer = listOf(AutomationList, [weekdays, manual], { canRun: false });
  expect(viewer.querySelectorAll("tr[data-automation] button").length, "a viewer starts and changes nothing").toBe(0);
});

test("the last run is a link to its job with its state as a badge", async context => {
  const { AutomationList } = await (await import("@/automations/automation-list"));
  const document = listOf(AutomationList, [weekdays, manual]);
  const link = document.querySelector('tr[data-automation="nightly-review"] a[data-last-run]');
  expect(link.getAttribute("href")).toBe("#/jobs/t_last");
  expect(link.querySelector("[data-slot=status-badge]").dataset.andon).toBe("done");
  expect(link.querySelector("time").textContent).toBe("5m ago");
  expect(document.querySelector('tr[data-automation="triage"]').textContent).toMatch(/Never/);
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
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(document.getElementById("root"));
  context.onTestFinished(async () => {
    await act(async () => root.unmount());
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
    if (isSetupCall(url, "ListRepositories")) return connectReply({ repositories: ["acme/web", "acme/api"] });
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
  const { AutomationsPage } = await (await import("@/automations/automations-page"));
  await act(async () => root.render(React.createElement(AutomationsPage, { runners: [], onSignedOut() {} })));
  await eventually(() => expect(document.querySelector("tr[data-automation]")).toBeTruthy());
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

  await eventually(() => expect(dialog()).toBeTruthy());
  await eventually(() => expect(dialog().contains(document.activeElement), "focus moves into the dialog").toBeTruthy());
  expect(document.activeElement.id, "to the prompt, which is what a run changes").toBe("automation-run-prompt");
  expect(dialog().getAttribute("aria-modal"), "Radix hides the rest of the page instead").toBe(null);
  expect(dialog().getAttribute("aria-labelledby") ? document.getElementById(dialog().getAttribute("aria-labelledby")).textContent : "").toMatch(/Run nightly-review/);

  await press(dom, document.activeElement, "Escape");
  await eventually(() => expect(dialog(), "Escape closes it").toBe(null));
  await eventually(() => expect(document.activeElement === run, "focus returns to the button that opened it").toBeTruthy());
});

test("New automation opens on its name, and Escape returns focus to the button", { timeout: 30000 }, async context => {
  const { dom } = await mount(context, [manual]);
  const create = [...document.querySelectorAll("header button")].find(button => button.textContent.includes("New automation"));
  await focus(create);
  await click(dom, create);
  await eventually(() => expect(document.activeElement?.id).toBe("automation-edit-name"));
  await press(dom, document.activeElement, "Escape");
  await eventually(() => expect(dialog()).toBe(null));
  await eventually(() => expect(document.activeElement === create).toBeTruthy());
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
  await eventually(() => expect(document.activeElement?.id).toBe("automation-edit-prompt"));
  await eventually(() => expect(document.querySelectorAll("#automation-edit-repo option").length).toBe(2));

  await click(dom, dialog().querySelector('button[type="submit"]'));
  await eventually(() => expect(requests.length).toBe(1));
  expect(requests[0].procedure).toBe("UpdateAutomation");
  const submit = dialog().querySelector('button[type="submit"]');
  expect(submit.disabled).toBe(true);
  expect(submit.getAttribute("aria-busy")).toBe("true");
  expect(submit.textContent).toMatch(/Saving/);

  await press(dom, document.activeElement, "Escape");
  await click(dom, dialog().querySelector('button[aria-label="Close"]'));
  expect(dialog(), "Escape and Close do nothing while it saves").toBeTruthy();
  expect([...dialog().querySelectorAll("button")].find(button => button.textContent === "Cancel").disabled).toBe(true);

  await act(async () => release());
  await eventually(() => expect(dialog(), "the saved dialog closes itself").toBe(null));
  await eventually(() => expect(document.activeElement === edit).toBeTruthy());
});

test("a run that starts after the page has gone does not pull the person to its job", { timeout: 30000 }, async context => {
  let release;
  const held = new Promise(resolve => { release = resolve; });
  const { dom, requests, root } = await mount(context, [manual], {
    onRequest: procedure => (procedure === "RunAutomation" ? held.then(() => connectReply({ job: { id: "t_late" }, created: true })) : undefined),
  });
  await click(dom, document.querySelector('button[aria-label="Run triage"]'));
  await eventually(() => expect(document.querySelectorAll("#automation-run-repo option").length).toBe(2));
  await click(dom, dialog().querySelector('button[type="submit"]'));
  await eventually(() => expect(requests.length).toBe(1));

  dom.window.location.hash = "#/runners";
  await act(async () => root.render(null));
  await act(async () => release());
  await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  expect(dom.window.location.hash).toBe("#/runners");
});

test("a failed request leaves the dialog open with the reason, and it closes again", { timeout: 30000 }, async context => {
  const { dom } = await mount(context, [manual], {
    onRequest: procedure => (procedure === "UpdateAutomation" ? connectFailure("invalid_argument", "schedule is not a cron expression") : undefined),
  });
  await click(dom, document.querySelector('button[aria-label="Edit triage"]'));
  await eventually(() => expect(document.querySelectorAll("#automation-edit-repo option").length).toBe(2));
  await click(dom, dialog().querySelector('button[type="submit"]'));
  await eventually(() => expect(dialog().querySelector('[data-slot="error-banner"][role="alert"]')?.textContent || "").toMatch(/schedule is not a cron expression/));
  expect(dialog().querySelector('button[type="submit"]').disabled, "it can be tried again").toBe(false);
  await press(dom, document.activeElement, "Escape");
  await eventually(() => expect(dialog()).toBe(null));
});

test("Delete asks in place with ConfirmInline, Escape keeps the automation and returns focus to Delete, confirming deletes it", { timeout: 30000 }, async context => {
  const { dom, requests } = await mount(context, [weekdays, manual]);
  const row = () => document.querySelector('tr[data-automation="triage"]');
  const remove = row().querySelector('button[aria-label="Delete triage"]');
  await focus(remove);
  await click(dom, remove);

  const confirm = () => row().querySelector('[data-slot="confirm-inline"]');
  await eventually(() => expect(confirm()).toBeTruthy());
  expect(confirm().getAttribute("aria-label")).toBe("Delete triage?");
  expect(row().querySelector('button[aria-label="Run triage"]'), "it takes the place of the row's buttons").toBe(null);
  const keep = [...confirm().querySelectorAll("button")].find(button => button.textContent === "Keep");
  expect(document.activeElement === keep, "focus goes to the way back").toBeTruthy();
  expect(requests, "nothing is deleted yet").toStrictEqual([]);

  await press(dom, keep, "Escape");
  await eventually(() => expect(confirm()).toBe(null));
  await eventually(() => expect(document.activeElement === row().querySelector(`button[aria-label="Delete triage"]`)).toBeTruthy());
  expect(requests).toStrictEqual([]);

  await click(dom, row().querySelector('button[aria-label="Delete triage"]'));
  await eventually(() => expect(confirm()).toBeTruthy());
  await click(dom, [...confirm().querySelectorAll("button")].find(button => button.textContent === "Delete"));
  await eventually(() => expect(requests).toStrictEqual([{ procedure: "DeleteAutomation", message: { name: "triage" } }]));
  await eventually(() => expect(row(), "the row goes once the list reloads").toBe(null));
  expect(document.querySelector('tr[data-automation="nightly-review"]')).toBeTruthy();
});
