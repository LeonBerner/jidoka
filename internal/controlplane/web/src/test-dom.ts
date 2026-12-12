// What tests need to drive the app in the document the Vitest environment gives
// them: put a page on screen, find elements, act on them the way a person does,
// and wait for the page to catch up.
import { create, type DescMessage, type DescMethodUnary, type MessageInitShape } from "@bufbuild/protobuf";
import { createConnectQueryKey } from "@connectrpc/connect-query";
import type { QueryClient } from "@tanstack/react-query";
import { act, createElement, type ReactElement } from "react";
import { createRoot, type Root } from "react-dom/client";
import { renderToStaticMarkup } from "react-dom/server";
import { vi } from "vitest";
import { transport } from "./client";
import { createQueryClient, DataProvider } from "./query";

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

// drawFigures lets Hairline figures draw, which jsdom stops for want of
// IntersectionObserver and matchMedia. It returns the boxes figures watch
// for whether they are on screen: a figure taken down stops watching its box.
export function drawFigures() {
  const watched = new Set<Element>();
  vi.stubGlobal("IntersectionObserver", class {
    observe(box: Element) { watched.add(box); }
    unobserve(box: Element) { watched.delete(box); }
    disconnect() { watched.clear(); }
  });
  vi.stubGlobal("matchMedia", () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
  return watched;
}

// deferred is a promise a test settles when it chooses, such as the answer to a
// request that has to stay open.
export function deferred<T = Response>() {
  return Promise.withResolvers<T>();
}

// signedOut is every time the app, put on screen with render, routed a call the
// control plane refused for lack of a sign-in to the sign-in screen. The whole
// app, put on screen with openApp, shows that screen itself.
export const signedOut = vi.fn();

// withData is element with the Connect transport and a cache of its own
// around it, as the app has, so what it loads is cached and a write refreshes it.
function withData(element: ReactElement, client: QueryClient): ReactElement {
  return createElement(DataProvider, { client, children: element });
}

// answered is what the cache holds for a read before the element renders, as
// if the screen had been open before: the reply to method asked with input.
export type Answered = <I extends DescMessage, O extends DescMessage>(method: DescMethodUnary<I, O>, reply: MessageInitShape<O>, input?: MessageInitShape<I>) => void;

// staticHtml is what element renders to on the server, as a string. Nothing is
// mounted, so no script runs, nothing is loaded and nothing needs to be taken
// down: a component that asks the control plane for something renders as it
// does before the answer, or from what answered says the cache already holds.
export function staticHtml(element: ReactElement, cached?: (answered: Answered) => void): string {
  const client = createQueryClient(signedOut);
  try {
    cached?.((method, reply, input = {} as MessageInitShape<typeof method.input>) => {
      client.setQueryData(createConnectQueryKey({ schema: method, input, transport, cardinality: "finite" }), create(method.output, reply));
    });
    return renderToStaticMarkup(withData(element, client));
  } finally {
    client.clear();
  }
}

// markup is what element renders to on the server, as an element to query.
export function markup(element: ReactElement): HTMLElement {
  const container = document.createElement("div");
  container.innerHTML = staticHtml(element);
  return container;
}

// The page a test put on screen, and whether a component or the whole app is on
// it. The environment gives a test file one document, so what a test showed is
// taken down when it ends: see resetDocument, which the setup file runs after
// every test.
let page: { root: Root; of: "component" | "app" } | undefined;

// The cache the components a test shows load into. It lasts until the test ends,
// whatever is on screen, so leaving a page and coming back finds what it loaded.
let cache: QueryClient | undefined;

function ensureRoot() {
  if (!document.getElementById("root")) document.body.innerHTML = '<div id="root"></div>';
}

// render puts element on screen, with a cache of its own that lasts until the
// test ends. Rendering again in the same test replaces the page, as new props
// would, and keeps what the cache holds, as moving between screens does, even
// after an unmount.
export async function render(element: ReactElement) {
  if (page?.of === "app") throw new Error("render: the app is already on screen, from openApp");
  ensureRoot();
  page ??= { root: createRoot(query("#root")), of: "component" };
  cache ??= createQueryClient(signedOut);
  const { root } = page;
  const client = cache;
  await act(async () => root.render(withData(element, client)));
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
  cache?.clear();
  cache = undefined;
  signedOut.mockClear();
  document.body.replaceChildren();
  window.history.replaceState(null, "", "/");
  localStorage.clear();
  sessionStorage.clear();
}
