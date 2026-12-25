import { expect, onTestFinished, test } from "vitest";
import { hasOpenDialog, isApplePlatform, isEditableTarget, isNewJobShortcut, isPaletteShortcut, isSidebarShortcut, shortcutKeys } from "./shortcuts";
import { query } from "@/testing/dom";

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

  expect(dispatchOn(document.body, { ctrlKey: true })).toBe(false);
  expect(dispatchOn(document.body, { metaKey: true })).toBe(false);
  expect(dispatchOn(document.body, { altKey: true })).toBe(false);
  expect(dispatchOn(document.body, { shiftKey: true })).toBe(false);
  expect(dispatchOn(document.body, { key: "N" })).toBe(false);
  expect(dispatchOn(document.body, { key: "j" })).toBe(false);
  expect(dispatchOn(document.body, { repeat: true })).toBe(false);
  expect(dispatchOn(document.body, { isComposing: true })).toBe(false);

  const prevented = keyEvent();
  prevented.preventDefault();
  expect(isNewJobShortcut(prevented, document)).toBe(false);

  for (const id of ["inp", "ta", "sel", "ce", "ce-child", "ce-empty"]) {
    const el = query(`#${id}`);
    expect(isEditableTarget(el), `${id} should be editable`).toBe(true);
    expect(dispatchOn(el), `n inside ${id} must be ignored`).toBe(false);
  }
  expect(isEditableTarget(query("#ce-false"))).toBe(false);
  expect(dispatchOn(query("#ce-false"))).toBe(true);

  query("#inp").focus();
  expect(dispatchOn(document.body), "focused input blocks window-level n").toBe(false);
  query("#inp").blur();
  expect(dispatchOn(document.body)).toBe(true);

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

test("isSidebarShortcut matches a bare [ outside form fields and dialogs", () => {
  document.body.innerHTML = `<main><button id="btn">Click</button><input id="inp" type="text" /><div id="ce" contenteditable="true"></div></main>`;
  onTestFinished(() => document.body.replaceChildren());
  const pressed = (el: HTMLElement, init: KeyboardEventInit = {}) => {
    let seen: boolean | null = null;
    el.addEventListener("keydown", event => { seen = isSidebarShortcut(event, document); }, { once: true });
    el.dispatchEvent(new KeyboardEvent("keydown", { key: "[", bubbles: true, cancelable: true, ...init }));
    return seen;
  };

  expect(pressed(document.body)).toBe(true);
  expect(pressed(query("#btn"))).toBe(true);
  for (const init of [{ ctrlKey: true }, { metaKey: true }, { altKey: true }, { shiftKey: true }, { repeat: true }, { isComposing: true }, { key: "]" }, { key: "n" }]) {
    expect(pressed(document.body, init), JSON.stringify(init)).toBe(false);
  }
  for (const id of ["inp", "ce"]) expect(pressed(query(`#${id}`)), `[ inside ${id} is typing`).toBe(false);

  const dialog = document.createElement("dialog");
  dialog.setAttribute("open", "");
  document.body.appendChild(dialog);
  expect(pressed(document.body), "an open dialog keeps the key").toBe(false);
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
  expect(shortcutKeys("sidebar", false)).toStrictEqual(["["]);
  expect(shortcutKeys("approve", false)).toStrictEqual([]);
  expect(isApplePlatform({ platform: "MacIntel" })).toBe(true);
  expect(isApplePlatform({ userAgentData: { platform: "Windows" }, platform: "" })).toBe(false);
  expect(isApplePlatform(null)).toBe(false);
});
