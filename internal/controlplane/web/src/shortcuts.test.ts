import { expect, onTestFinished, test } from "vitest";
import { hasOpenDialog, isApplePlatform, isEditableTarget, isNewJobShortcut, isPaletteShortcut, shortcutKeys } from "./shortcuts";

import * as c from "./test-fixtures";
import { mockApi } from "./test-api";
import { buttonNamed, click, eventually, focus, openApp, press, query } from "./test-dom";

test("isNewJobShortcut matches bare n outside form fields, contentEditable, and dialogs", () => {
  document.body.innerHTML = `
    <main>
      <button id="btn">Click</button>
      <input id="inp" type="text" />
      <textarea id="ta"></textarea>
      <select id="sel"><option>a</option></select>
      <div id="ce" contenteditable="true"><span id="ce-child">hi</span><span id="ce-false" contenteditable="false">no</span></div>
      <div id="ce-empty" contenteditable="">empty</div>
    </main>
  `;
  onTestFinished(() => document.body.replaceChildren());

  const keyEvent = (init: KeyboardEventInit = {}) => new KeyboardEvent("keydown", { key: "n", bubbles: true, cancelable: true, ...init });
  const dispatchOn = (el: HTMLElement, init: KeyboardEventInit = {}) => {
    let seen: boolean | null = null;
    el.addEventListener("keydown", event => { seen = isNewJobShortcut(event, document); }, { once: true });
    el.dispatchEvent(keyEvent(init));
    return seen;
  };

  expect(dispatchOn(document.body)).toBe(true);
  expect(dispatchOn(query("#btn"))).toBe(true);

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
    const el = query(`#${id}`);
    expect(isEditableTarget(el), `${id} should be editable`).toBe(true);
    expect(dispatchOn(el), `n inside ${id} must be ignored`).toBe(false);
  }
  expect(isEditableTarget(query("#ce-false"))).toBe(false);
  expect(dispatchOn(query("#ce-false"))).toBe(true);

  // Active element focus guard even if event is dispatched on body/window.
  query("#inp").focus();
  expect(dispatchOn(document.body), "focused input blocks window-level n").toBe(false);
  query("#inp").blur();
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
});

test("global n shortcut navigates to #/new outside inputs/modals and ignores inputs, modifiers, modals, and viewers", async () => {
  mockApi()
    .on(c.IdentityService.method.getAuthStatus, () => c.authStatus())
    .on(c.IdentityService.method.getMe, () => c.me())
    .on(c.SetupService.method.getSetup, () => c.getSetup())
    .on(c.RunnerService.method.listRunners, () => ({ runners: [], queue: { waiting: 0 } }))
    .on(c.JobService.method.listJobs, () => ({ doneTotal: 0 }))
    .on(c.SetupService.method.listRepositories, () => c.listRepositories(["owner/repo"]))
    .on(c.PipelineService.method.listPipelines, () => ({ defaultPipeline: "coding", pipelines: [{ name: "coding", description: "Implement.", steps: [{ name: "checkout", agents: [] }] }] }))
    .on(c.AgentService.method.listAgents, () => ({ agents: [] }))
    .on(c.AutomationService.method.listAutomations, () => ({ automations: [] }))
    .on(c.JobService.method.getJob, () => ({ job: c.job({ id: "t_1", title: "Sample", state: c.JobState.DONE, repository: "owner/repo", pipeline: "coding", createdBy: "alice", createdAt: Date.now(), updatedAt: Date.now() }) }));
  await openApp("#/jobs");

  await eventually(() => expect(query("h1").textContent).toBe("Jobs"));

  // Pressing n with modifiers does NOT navigate.
  for (const mod of [{ ctrlKey: true }, { metaKey: true }, { altKey: true }]) {
    await press(document.body, "n", mod);
    expect(window.location.hash).toBe("#/jobs");
  }

  // Pressing n inside an <input> (search filter on Jobs page) does NOT navigate.
  const searchInput = document.querySelector("input");
  if (searchInput) {
    await focus(searchInput);
    await press(searchInput, "n");
    expect(window.location.hash).toBe("#/jobs");
    searchInput.blur();
  }

  // Pressing n inside a <textarea> does NOT navigate.
  const ta = document.createElement("textarea");
  document.body.appendChild(ta);
  await focus(ta);
  await press(ta, "n");
  expect(window.location.hash).toBe("#/jobs");
  ta.remove();

  // Pressing n while a modal/dialog is open (e.g. Automations New automation modal) does NOT navigate.
  window.location.hash = "#/automations";
  await eventually(() => expect(query("h1").textContent).toBe("Automations"));
  await click(buttonNamed("New automation"));
  await eventually(() => query('[role="dialog"]'));
  await press(document.body, "n");
  expect(window.location.hash, "n must not hijack while modal dialog is open").toBe("#/automations");
  await click(query('[role="dialog"] button[aria-label="Close"]'));
  await eventually(() => expect(document.querySelector('[role="dialog"]')).toBe(null));

  // Pressing bare n outside inputs/modals navigates to #/new and renders New job.
  await press(document.body, "n");
  await eventually(() => expect(window.location.hash).toBe("#/new"));
  await eventually(() => expect(query("h1").textContent).toBe("New job"));
});

test("global n shortcut does nothing for viewer role", async () => {
  mockApi()
    .on(c.IdentityService.method.getAuthStatus, () => c.authStatus())
    .on(c.IdentityService.method.getMe, () => c.me({ role: c.UserRole.VIEWER, tokenName: "obs" }))
    .on(c.RunnerService.method.listRunners, () => ({ runners: [], queue: { waiting: 0 } }));
  await openApp("#/runners");

  await eventually(() => expect(query("h1").textContent).toBe("Runners"));
  await press(document.body, "n");
  expect(window.location.hash, "viewer pressing n must not navigate to #/new").toBe("#/runners");
});

test("global n shortcut does nothing when signed out", async () => {
  mockApi().on(c.IdentityService.method.getAuthStatus, () => c.authStatus({ authenticated: false }));
  await openApp("#/jobs");

  await eventually(() => query("#token"));
  await press(document.body, "n");
  expect(window.location.hash, "signed-out user pressing n must not navigate to #/new").toBe("#/jobs");
});

test("⌘K or Ctrl+K opens the palette, even from a text field", () => {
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

test("the palette shows each shortcut in the platform's own keys", () => {
  expect(shortcutKeys("palette", true)).toStrictEqual(["⌘", "K"]);
  expect(shortcutKeys("palette", false)).toStrictEqual(["Ctrl", "K"]);
  expect(shortcutKeys("new-job", false)).toStrictEqual(["N"]);
  expect(shortcutKeys("approve", false)).toStrictEqual([]);
  expect(isApplePlatform({ platform: "MacIntel" })).toBe(true);
  expect(isApplePlatform({ userAgentData: { platform: "Windows" }, platform: "" })).toBe(false);
  expect(isApplePlatform(null)).toBe(false);
});
