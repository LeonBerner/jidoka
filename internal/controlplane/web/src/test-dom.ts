// What tests need to drive the app in the document the Vitest environment gives
// them: put a page on screen, find elements, act on them the way a person does,
// and wait for the page to catch up.
import { act, type ReactElement } from "react";
import { createRoot, type Root } from "react-dom/client";
import { renderToStaticMarkup } from "react-dom/server";
import { vi } from "vitest";

// found is what a search turned up, or a failure that names the miss.
export function found<T>(item: T | null | undefined, what = "match"): T {
  if (item === null || item === undefined) throw new Error(`no ${what}`);
  return item;
}

// query is the first element under scope that matches selector. Name the
// element type when the test reads what only it has, such as value or click:
// query<HTMLInputElement>("#name").value. A selector that matches nothing throws,
// naming the selector, where querySelector would return null for the next line
// to trip over.
export function query<T extends Element = HTMLElement>(selector: string, scope: ParentNode = document): T {
  return found(scope.querySelector<T>(selector), `element matching ${selector}`);
}

// queryAll is every element under scope that matches selector, as an array.
export function queryAll<T extends Element = HTMLElement>(selector: string, scope: ParentNode = document): T[] {
  return [...scope.querySelectorAll<T>(selector)];
}

export const byId = (id: string | null) => found(id === null ? null : document.getElementById(id), `element with id ${id}`);

export const active = () => found(document.activeElement, "focused element");

export const buttonNamed = (name: string, scope: ParentNode = document) =>
  found(queryAll<HTMLButtonElement>("button", scope).find(button => button.textContent?.trim() === name), `button named ${name}`);

// What a person does. Each one runs inside act, so the page has rendered what
// the event caused when it returns.
export const click = (element: Element) => act(async () => { element.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true })); });

export const focus = (element: HTMLElement) => act(async () => { element.focus(); });

export const press = (element: Element, key: string, init: KeyboardEventInit = {}) =>
  act(async () => { element.dispatchEvent(new KeyboardEvent("keydown", { key, bubbles: true, cancelable: true, ...init })); });

// setValue types into a field or picks an option. A React-controlled field
// ignores `value =`, so it goes through the setter the element's prototype
// has, and fires the event that React listens for.
export function setValue(element: HTMLInputElement | HTMLTextAreaElement | HTMLSelectElement, value: string) {
  const setter = found(Object.getOwnPropertyDescriptor(Object.getPrototypeOf(element), "value")?.set, "value setter");
  return act(async () => {
    setter.call(element, value);
    element.dispatchEvent(new Event(element instanceof HTMLSelectElement ? "change" : "input", { bubbles: true }));
  });
}

export const hover = (element: Element) => act(async () => { element.dispatchEvent(new MouseEvent("mouseover", { bubbles: true })); });

// navigate follows a link to another page of the app, as the address bar would.
// The app listens for hashchange, which jsdom fires a task later; it is fired
// inside act so the page has moved on when this returns.
export const navigate = (hash: string) => act(async () => {
  window.location.hash = hash;
  window.dispatchEvent(new HashChangeEvent("hashchange"));
});

// selectTab picks a tab the way a pointer does: Radix tabs switch on
// mousedown, not click.
export const selectTab = (name: string) =>
  act(async () => { found(queryAll('[role="tab"]').find(tab => tab.textContent === name), `tab named ${name}`).dispatchEvent(new MouseEvent("mousedown", { bubbles: true, button: 0 })); });

// eventually lets the page's own timers and requests run until check stops throwing.
export async function eventually(check: () => void, attempts = 100) {
  for (let i = 0; i < attempts; i++) {
    try { check(); return; } catch (error) { if (i === attempts - 1) throw error; }
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }
}

// deferred is a promise a test settles when it chooses, such as the answer to a
// request that has to stay open.
export function deferred<T = Response>() {
  return Promise.withResolvers<T>();
}

// markup is what element renders to on the server, as an element to query.
// Nothing is mounted, so no script runs and nothing needs to be taken down.
export function markup(element: ReactElement): HTMLElement {
  const container = document.createElement("div");
  container.innerHTML = renderToStaticMarkup(element);
  return container;
}

// The page a test put on screen, and whether a component or the whole app is on
// it. The environment gives a test file one document, so what a test showed is
// taken down when it ends: see resetDocument, which the setup file runs after
// every test.
let page: { root: Root; of: "component" | "app" } | undefined;

function ensureRoot() {
  if (!document.getElementById("root")) document.body.innerHTML = '<div id="root"></div>';
}

// render puts element on screen. Rendering again in the same test replaces the
// page, as new props would.
export async function render(element: ReactElement) {
  if (page?.of === "app") throw new Error("render: the app is already on screen, from openApp");
  ensureRoot();
  page ??= { root: createRoot(query("#root")), of: "component" };
  const shown = page.root;
  await act(async () => shown.render(element));
}

// unmount takes the page off the screen before the test ends.
export async function unmount() {
  const shown = found(page, "page on screen").root;
  page = undefined;
  await act(async () => shown.unmount());
}

// visit is the address the next page is shown at, such as "#/jobs".
export function visit(hash: string) {
  ensureRoot();
  window.history.replaceState(null, "", hash);
}

// openApp loads the whole app at hash, as a person opening it would. The app
// mounts itself when its module loads, so it loads anew.
export async function openApp(hash: string) {
  if (page) throw new Error("openApp: a page is already on screen in this test");
  visit(hash);
  vi.resetModules();
  // The app's first render is not in act, and need not be.
  globalThis.IS_REACT_ACT_ENVIRONMENT = false;
  try {
    const { appRoot } = await import("@/main");
    page = { root: appRoot, of: "app" };
  } finally {
    globalThis.IS_REACT_ACT_ENVIRONMENT = true;
  }
}

// resetDocument takes down what a test put on screen and leaves the document,
// address and storage as the next test finds them.
export async function resetDocument() {
  const shown = page;
  page = undefined;
  await act(async () => shown?.root.unmount());
  document.body.replaceChildren();
  window.history.replaceState(null, "", "/");
  localStorage.clear();
  sessionStorage.clear();
}
