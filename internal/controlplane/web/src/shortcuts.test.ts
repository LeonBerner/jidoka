import { expect, test, type TestContext } from "vitest";
import { act } from "react";
import { JSDOM } from "jsdom";
import type { Root } from "react-dom/client";
import { hasOpenDialog, isEditableTarget, isNewJobShortcut } from "./shortcuts";
import { connectFailure, connectReply, isAgentsCall, isAutomationsCall, isIdentityCall, isJobsCall, isListRunners, isPipelinesCall, isSetupCall } from "./test-fixtures";

import * as c from "./test-fixtures";
import { query, queryAll } from "./test-dom";

test("isNewJobShortcut matches bare n outside form fields, contentEditable, and dialogs", () => {
  const dom = new JSDOM(`
    <main>
      <button id="btn">Click</button>
      <input id="inp" type="text" />
      <textarea id="ta"></textarea>
      <select id="sel"><option>a</option></select>
      <div id="ce" contenteditable="true"><span id="ce-child">hi</span><span id="ce-false" contenteditable="false">no</span></div>
      <div id="ce-empty" contenteditable="">empty</div>
    </main>
  `);
  const { document, KeyboardEvent } = dom.window;

  const keyEvent = (init: KeyboardEventInit = {}) => new KeyboardEvent("keydown", { key: "n", bubbles: true, cancelable: true, ...init });
  const dispatchOn = (el: HTMLElement, init: KeyboardEventInit = {}) => {
    let seen: boolean | null = null;
    el.addEventListener("keydown", event => { seen = isNewJobShortcut(event, document); }, { once: true });
    el.dispatchEvent(keyEvent(init));
    return seen;
  };

  expect(dispatchOn(document.body)).toBe(true);
  expect(dispatchOn(query("#btn", document))).toBe(true);

  // Modifiers and non-n keys must not trigger.
  expect(dispatchOn(document.body, { ctrlKey: true })).toBe(false);
  expect(dispatchOn(document.body, { metaKey: true })).toBe(false);
  expect(dispatchOn(document.body, { altKey: true })).toBe(false);
  expect(dispatchOn(document.body, { shiftKey: true })).toBe(false);
  expect(dispatchOn(document.body, { key: "N" })).toBe(false);
  expect(dispatchOn(document.body, { key: "j" })).toBe(false);
  expect(dispatchOn(document.body, { repeat: true })).toBe(false);
  expect(dispatchOn(document.body, { isComposing: true })).toBe(false);

  // Already-prevented events must not trigger.
  const prevented = keyEvent();
  prevented.preventDefault();
  expect(isNewJobShortcut(prevented, document)).toBe(false);

  // Form fields and contentEditable must be ignored (both as target and as activeElement).
  for (const id of ["inp", "ta", "sel", "ce", "ce-child", "ce-empty"]) {
    const el = query(`#${id}`, document);
    expect(isEditableTarget(el), `${id} should be editable`).toBe(true);
    expect(dispatchOn(el), `n inside ${id} must be ignored`).toBe(false);
  }
  expect(isEditableTarget(query("#ce-false", document))).toBe(false);
  expect(dispatchOn(query("#ce-false", document))).toBe(true);

  // Active element focus guard even if event is dispatched on body/window.
  query("#inp", document).focus();
  expect(dispatchOn(document.body), "focused input blocks window-level n").toBe(false);
  query("#inp", document).blur();
  expect(dispatchOn(document.body)).toBe(true);

  // Open dialogs/modals block the shortcut; closed or hidden dialogs do not.
  expect(hasOpenDialog(document)).toBe(false);
  const closedDialog = document.createElement("dialog");
  document.body.appendChild(closedDialog);
  expect(hasOpenDialog(document)).toBe(false);
  expect(dispatchOn(document.body)).toBe(true);

  closedDialog.setAttribute("open", "");
  expect(hasOpenDialog(document)).toBe(true);
  expect(dispatchOn(document.body)).toBe(false);
  closedDialog.remove();

  const modal = document.createElement("div");
  modal.setAttribute("role", "dialog");
  modal.setAttribute("aria-modal", "true");
  document.body.appendChild(modal);
  expect(hasOpenDialog(document)).toBe(true);
  expect(dispatchOn(document.body)).toBe(false);

  modal.setAttribute("hidden", "");
  expect(hasOpenDialog(document)).toBe(false);
  expect(dispatchOn(document.body)).toBe(true);

  dom.window.close();
});

async function eventually(check: () => void, attempts = 60) {
  for (let i = 0; i < attempts; i++) {
    try { check(); return; } catch (error) { if (i === attempts - 1) throw error; }
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }
}

async function mountApp(context: TestContext, { url, fetchImpl }: { url: string; fetchImpl: typeof fetch }) {
  const dom = new JSDOM('<div id="root"></div>', { url });
  const previous = new Map<string, PropertyDescriptor | undefined>();
  for (const name of ["window", "document", "navigator", "localStorage", "Event", "CustomEvent", "MutationObserver", "MouseEvent", "KeyboardEvent", "HTMLElement", "getComputedStyle", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: Reflect.get(dom.window, name) });
  }
  globalThis.fetch = fetchImpl;
  let root: Root | undefined;
  context.onTestFinished(async () => {
    Reflect.set(globalThis, "IS_REACT_ACT_ENVIRONMENT", true);
    await act(async () => root?.unmount());
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else Reflect.deleteProperty(globalThis, name);
    }
  });
  Reflect.set(globalThis, "IS_REACT_ACT_ENVIRONMENT", false);
  root = (await (await import("@/main"))).appRoot;
  Reflect.set(globalThis, "IS_REACT_ACT_ENVIRONMENT", true);
  return dom;
}


test("global n shortcut navigates to #/new outside inputs/modals and ignores inputs, modifiers, modals, and viewers", { timeout: 30000 }, async context => {
  const now = new Date().toISOString();
  const dom = await mountApp(context, {
    url: "http://localhost/#/jobs",
    fetchImpl: async url => {
      if (isIdentityCall(url, "GetAuthStatus")) return c.reply(c.GetAuthStatusResponseSchema, c.authStatus());
      if (isIdentityCall(url, "GetMe")) return c.reply(c.GetMeResponseSchema, c.me());
      if (isSetupCall(url, "GetSetup")) return c.reply(c.GetSetupResponseSchema, c.getSetup());
      if (isListRunners(url)) return connectReply({ runners: [], queue: { waiting: 0 } });
      if (isJobsCall(url, "ListJobs")) return connectReply({ doneTotal: 0 });
      if (isSetupCall(url, "ListRepositories")) return c.reply(c.ListRepositoriesResponseSchema, c.listRepositories(["owner/repo"]));
      if (isPipelinesCall(url, "ListPipelines")) return connectReply({ defaultPipeline: "coding", pipelines: [{ name: "coding", description: "Implement.", steps: [{ name: "checkout", agents: [] }] }] });
      if (isAgentsCall(url, "ListAgents")) return connectReply({ agents: [] });
      if (isAutomationsCall(url, "ListAutomations")) return connectReply({ automations: [] });
      if (isJobsCall(url, "GetJob")) return connectReply({ job: { id: "t_1", title: "Sample", state: "JOB_STATE_DONE", repository: "owner/repo", pipeline: "coding", createdBy: "alice", createdAt: now, updatedAt: now } });
      return connectFailure("not_found", `unexpected ${url}`);
    },
  });

  await eventually(() => expect(document.querySelector("h1")?.textContent).toBe("Jobs"));

  // Pressing n with modifiers does NOT navigate.
  for (const mod of [{ ctrlKey: true }, { metaKey: true }, { altKey: true }]) {
    await act(async () => {
      window.dispatchEvent(new dom.window.KeyboardEvent("keydown", { key: "n", bubbles: true, cancelable: true, ...mod }));
    });
    expect(window.location.hash).toBe("#/jobs");
  }

  // Pressing n inside an <input> (search filter on Jobs page) does NOT navigate.
  const searchInput = document.querySelector("input");
  if (searchInput) {
    searchInput.focus();
    await act(async () => {
      searchInput.dispatchEvent(new dom.window.KeyboardEvent("keydown", { key: "n", bubbles: true, cancelable: true }));
    });
    expect(window.location.hash).toBe("#/jobs");
    searchInput.blur();
  }

  // Pressing n inside a <textarea> does NOT navigate.
  const ta = document.createElement("textarea");
  document.body.appendChild(ta);
  ta.focus();
  await act(async () => {
    ta.dispatchEvent(new dom.window.KeyboardEvent("keydown", { key: "n", bubbles: true, cancelable: true }));
  });
  expect(window.location.hash).toBe("#/jobs");
  ta.remove();

  // Pressing n while a modal/dialog is open (e.g. Automations New automation modal) does NOT navigate.
  await act(async () => { window.location.hash = "#/automations"; });
  await eventually(() => expect(document.querySelector("h1")?.textContent).toBe("Automations"));
  const newAutoBtn = queryAll("button").find(b => /New automation/.test(b.textContent ?? ""));
  expect(newAutoBtn).toBeTruthy();
  await act(async () => newAutoBtn?.click());
  await eventually(() => expect(document.querySelector('[role="dialog"]')).toBeTruthy());
  await act(async () => {
    document.body.dispatchEvent(new dom.window.KeyboardEvent("keydown", { key: "n", bubbles: true, cancelable: true }));
  });
  expect(window.location.hash, "n must not hijack while modal dialog is open").toBe("#/automations");
  await act(async () => query('[role="dialog"] button[aria-label="Close"]').click());
  await eventually(() => expect(document.querySelector('[role="dialog"]')).toBe(null));

  // Pressing bare n outside inputs/modals navigates to #/new and renders New job.
  await act(async () => {
    document.body.dispatchEvent(new dom.window.KeyboardEvent("keydown", { key: "n", bubbles: true, cancelable: true }));
  });
  await eventually(() => expect(window.location.hash).toBe("#/new"));
  await eventually(() => expect(document.querySelector("h1")?.textContent).toBe("New job"));
});

test("global n shortcut does nothing for viewer role", { timeout: 30000 }, async context => {
  const dom = await mountApp(context, {
    url: "http://localhost/#/runners",
    fetchImpl: async url => {
      if (isIdentityCall(url, "GetAuthStatus")) return c.reply(c.GetAuthStatusResponseSchema, c.authStatus());
      if (isIdentityCall(url, "GetMe")) return c.reply(c.GetMeResponseSchema, c.me({ role: c.UserRole.VIEWER, tokenName: "obs" }));
      if (isListRunners(url)) return connectReply({ runners: [], queue: { waiting: 0 } });
      return connectFailure("not_found", `unexpected ${url}`);
    },
  });

  await eventually(() => expect(document.querySelector("h1")?.textContent).toBe("Runners"));
  await act(async () => {
    document.body.dispatchEvent(new dom.window.KeyboardEvent("keydown", { key: "n", bubbles: true, cancelable: true }));
  });
  expect(window.location.hash, "viewer pressing n must not navigate to #/new").toBe("#/runners");
});

test("global n shortcut does nothing when signed out", { timeout: 30000 }, async context => {
  const dom = await mountApp(context, {
    url: "http://localhost/#/jobs",
    fetchImpl: async url => {
      if (isIdentityCall(url, "GetAuthStatus")) return c.reply(c.GetAuthStatusResponseSchema, c.authStatus({ authenticated: false }));
      return connectFailure("unauthenticated", "a token is required");
    },
  });

  await eventually(() => expect(document.querySelector("#token")).toBeTruthy());
  await act(async () => {
    document.body.dispatchEvent(new dom.window.KeyboardEvent("keydown", { key: "n", bubbles: true, cancelable: true }));
  });
  expect(window.location.hash, "signed-out user pressing n must not navigate to #/new").toBe("#/jobs");
});

test("⌘K or Ctrl+K opens the palette, even from a text field", async () => {
  const { isPaletteShortcut } = await import("./shortcuts");
  const key = (init: Partial<Pick<KeyboardEvent, "key" | "metaKey" | "ctrlKey" | "altKey" | "shiftKey" | "repeat" | "defaultPrevented" | "isComposing">>) => ({ key: "k", metaKey: false, ctrlKey: false, altKey: false, shiftKey: false, repeat: false, defaultPrevented: false, isComposing: false, ...init });
  expect(isPaletteShortcut(key({ metaKey: true }))).toBe(true);
  expect(isPaletteShortcut(key({ ctrlKey: true }))).toBe(true);
  expect(isPaletteShortcut(key({ ctrlKey: true, key: "K" })), "with caps lock on").toBe(true);
  expect(isPaletteShortcut(key({})), "a bare k is typing").toBe(false);
  expect(isPaletteShortcut(key({ metaKey: true, ctrlKey: true }))).toBe(false);
  expect(isPaletteShortcut(key({ metaKey: true, shiftKey: true }))).toBe(false);
  expect(isPaletteShortcut(key({ metaKey: true, repeat: true }))).toBe(false);
  expect(isPaletteShortcut(key({ metaKey: true, defaultPrevented: true }))).toBe(false);
  expect(isPaletteShortcut(key({ metaKey: true, isComposing: true }))).toBe(false);
});

test("the palette shows each shortcut in the platform's own keys", async () => {
  const { isApplePlatform, shortcutKeys } = await import("./shortcuts");
  expect(shortcutKeys("palette", true)).toStrictEqual(["⌘", "K"]);
  expect(shortcutKeys("palette", false)).toStrictEqual(["Ctrl", "K"]);
  expect(shortcutKeys("new-job", false)).toStrictEqual(["N"]);
  expect(shortcutKeys("approve", false)).toStrictEqual([]);
  expect(isApplePlatform({ platform: "MacIntel" })).toBe(true);
  expect(isApplePlatform({ userAgentData: { platform: "Windows" }, platform: "" })).toBe(false);
  expect(isApplePlatform(null)).toBe(false);
});
