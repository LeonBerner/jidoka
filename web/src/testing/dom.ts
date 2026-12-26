import { create, type DescMessage, type DescMethodUnary, type MessageInitShape } from "@bufbuild/protobuf";
import { createConnectQueryKey } from "@connectrpc/connect-query";
import type { QueryClient } from "@tanstack/react-query";
import { act, createElement, type ReactElement } from "react";
import { createRoot, type Root } from "react-dom/client";
import { renderToStaticMarkup } from "react-dom/server";
import { onTestFinished, vi } from "vitest";
import { transport } from "@/api/client";
import { HarnessesProvider } from "@/shared/harnesses";
import { createQueryClient, DataProvider } from "@/api/query";
import { knownHarnesses } from "./fixtures";

export function found<T>(item: T | null | undefined, what = "match"): T {
  if (item === null || item === undefined) throw new Error(`no ${what}`);
  return item;
}

export function query<T extends Element = HTMLElement>(selector: string, scope: ParentNode = document): T {
  return found(scope.querySelector<T>(selector), `element matching ${selector}`);
}

export function queryAll<T extends Element = HTMLElement>(selector: string, scope: ParentNode = document): T[] {
  return [...scope.querySelectorAll<T>(selector)];
}

export const byId = (id: string | null) => found(id === null ? null : document.getElementById(id), `element with id ${id}`);

export const active = () => found(document.activeElement, "focused element");

export const buttonNamed = (name: string, scope: ParentNode = document) =>
  found(queryAll<HTMLButtonElement>("button", scope).find(button => button.textContent?.trim() === name), `button named ${name}`);

export const click = (element: Element) => act(async () => { element.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true })); });

export const focus = (element: HTMLElement) => act(async () => { element.focus(); });

export const press = (element: Element, key: string, init: KeyboardEventInit = {}) =>
  act(async () => { element.dispatchEvent(new KeyboardEvent("keydown", { key, bubbles: true, cancelable: true, ...init })); });

// A React-controlled field ignores `value =`, so setValue goes through the setter
// the element's prototype has, and fires the event that React listens for.
export function setValue(element: HTMLInputElement | HTMLTextAreaElement | HTMLSelectElement, value: string) {
  const setter = found(Object.getOwnPropertyDescriptor(Object.getPrototypeOf(element), "value")?.set, "value setter");
  return act(async () => {
    setter.call(element, value);
    element.dispatchEvent(new Event(element instanceof HTMLSelectElement ? "change" : "input", { bubbles: true }));
  });
}

export const hover = (element: Element) => act(async () => { element.dispatchEvent(new MouseEvent("mouseover", { bubbles: true })); });

// The app listens for hashchange, which jsdom fires a task later. navigate fires it
// inside act, so the page already moved on when this returns.
export const navigate = (hash: string) => act(async () => {
  window.location.hash = hash;
  window.dispatchEvent(new HashChangeEvent("hashchange"));
});

// Radix tabs switch on mousedown, not click.
export const selectTab = (name: string) =>
  act(async () => { found(queryAll('[role="tab"]').find(tab => tab.textContent === name), `tab named ${name}`).dispatchEvent(new MouseEvent("mousedown", { bubbles: true, button: 0 })); });

export async function eventually(check: () => void, attempts = 100) {
  for (let i = 0; i < attempts; i++) {
    try { check(); return; } catch (error) { if (i === attempts - 1) throw error; }
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }
}

export function fakeTime(now?: number) {
  vi.useFakeTimers(now === undefined ? {} : { now });
  onTestFinished(() => { vi.useRealTimers(); });
}

export const pass = (millis: number) => act(async () => { await vi.advanceTimersByTimeAsync(millis); });

// eventually waits for real time, and soon moves the fake one.
export async function soon(check: () => void, attempts = 100) {
  for (let i = 0; i < attempts; i++) {
    try { check(); return; } catch (error) { if (i === attempts - 1) throw error; }
    await pass(20);
  }
}

export const isOff = (button: HTMLButtonElement) => button.disabled || button.getAttribute("aria-disabled") === "true";

// jsdom has no IntersectionObserver or matchMedia, so Hairline figures do not draw without these stubs.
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

export function deferred<T = Response>() {
  return Promise.withResolvers<T>();
}

export const signedOut = vi.fn();

function withData(element: ReactElement, client: QueryClient): ReactElement {
  return createElement(DataProvider, { client, children: createElement(HarnessesProvider, { value: knownHarnesses }, element) });
}

export type Answered = <I extends DescMessage, O extends DescMessage>(method: DescMethodUnary<I, O>, reply: MessageInitShape<O>, input?: MessageInitShape<I>) => void;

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

export function markup(element: ReactElement): HTMLElement {
  const container = document.createElement("div");
  container.innerHTML = staticHtml(element);
  return container;
}

let page: { root: Root; of: "component" | "app" } | undefined;

let cache: QueryClient | undefined;

function ensureRoot() {
  if (!document.getElementById("root")) document.body.innerHTML = '<div id="root"></div>';
}

export async function render(element: ReactElement) {
  if (page?.of === "app") throw new Error("render: the app is already on screen, from openApp");
  ensureRoot();
  page ??= { root: createRoot(query("#root")), of: "component" };
  cache ??= createQueryClient(signedOut);
  const { root } = page;
  const client = cache;
  await act(async () => root.render(withData(element, client)));
}

export async function unmount() {
  const shown = found(page, "page on screen").root;
  page = undefined;
  await act(async () => shown.unmount());
}

export function visit(hash: string) {
  ensureRoot();
  window.history.replaceState(null, "", hash);
}

// The app mounts itself when its module loads, so openApp loads it anew.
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
