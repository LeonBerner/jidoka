import { expect, onTestFinished, test, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, createElement, Suspense, type ComponentType } from "react";
import { buttonNamed, click, deferred, eventually, navigate, openApp, query, render, unmount } from "@/testing/dom";
import { fromFixtures } from "@/testing/factory-scenario";
import { lazyPage, PageBoundary } from "./lazy-page";

const shown = (Page: ComponentType<object>, route: object) => createElement(Suspense, { fallback: "Loading" }, createElement(PageBoundary, { route, children: createElement(Page) }));

test("a page that a deploy removed says so, Retry reloads the app, and another page still opens", async () => {
  vi.spyOn(console, "error").mockImplementation(() => {});
  const reload = vi.fn();
  vi.stubGlobal("location", { reload });
  const Gone = lazyPage(() => Promise.reject(new TypeError("Failed to fetch dynamically imported module")));
  const Jobs = lazyPage(async () => () => createElement("h1", null, "Jobs"));

  await render(shown(Gone, { view: "home" }));
  await eventually(() => expect(query('[data-slot="error-banner"]').textContent).toMatch(/^Couldn’t load this page\./));
  await click(buttonNamed("Retry"));
  expect(reload).toHaveBeenCalledOnce();

  await render(shown(Jobs, { view: "jobs" }));
  await eventually(() => expect(query("h1").textContent).toBe("Jobs"));
  expect(document.querySelector('[data-slot="error-banner"]')).toBe(null);
});

test("an error that a page throws is not called a page that did not load", async () => {
  vi.spyOn(console, "error").mockImplementation(() => {});
  const Broken = lazyPage(async () => () => { throw new Error("a bug"); });
  await expect(render(shown(Broken, { view: "home" })).then(() => eventually(() => query("[data-slot]"), 3))).rejects.toThrow("a bug");
});

async function noPages() {
  vi.resetModules();
  const { lazyPage: page, loadPagesEarly, EarlyPages } = await import("./lazy-page");
  const client = new QueryClient();
  const loads: string[] = [];
  const add = (name: string, load: () => Promise<unknown> = async () => {}) => page(async () => {
    loads.push(name);
    await load();
    return () => null;
  });
  return { add, loads, client, EarlyPages, loadEarly: () => loadPagesEarly(client) };
}

test("the early load waits for the reads that run and an idle browser, and takes one page after the other", async () => {
  const idles: (() => void)[] = [];
  vi.stubGlobal("requestIdleCallback", (run: () => void) => idles.push(run));
  const { add, loads, client, loadEarly } = await noPages();
  const read = deferred<string>();
  const first = deferred<void>();
  add("home", () => first.promise);
  add("jobs", () => Promise.reject(new TypeError("Failed to fetch dynamically imported module")));
  add("runners");
  void client.fetchQuery({ queryKey: ["read"], queryFn: () => read.promise });
  const done = loadEarly();
  await vi.waitFor(() => expect(client.isFetching()).toBe(1));
  expect(idles, "the page still reads").toHaveLength(0);

  read.resolve("answer");
  await vi.waitFor(() => expect(idles).toHaveLength(1));
  expect(loads, "the browser is busy").toStrictEqual([]);
  idles[0]();
  await vi.waitFor(() => expect(loads).toStrictEqual(["home"]));
  expect(idles, "the first page still loads").toHaveLength(1);
  first.resolve();
  for (const next of [1, 2]) {
    await vi.waitFor(() => expect(idles).toHaveLength(next + 1));
    idles[next]();
  }
  await done;
  expect(loads, "a page that did not load does not stop the next").toStrictEqual(["home", "jobs", "runners"]);
});

test("a browser with no idle callback, as Safari, still loads the pages early", async () => {
  const { add, loads, loadEarly } = await noPages();
  add("home");
  await loadEarly();
  expect(loads).toStrictEqual(["home"]);
});

test("a browser that saves data loads no page early", async () => {
  vi.stubGlobal("navigator", { connection: { saveData: true } });
  const { add, loads, loadEarly } = await noPages();
  add("home");
  await loadEarly();
  expect(loads).toStrictEqual([]);
});

test("the early load stops when the app closes", async () => {
  const idles: (() => void)[] = [];
  vi.stubGlobal("requestIdleCallback", (run: () => void) => idles.push(run));
  const { add, loads, client, EarlyPages } = await noPages();
  add("home");
  add("jobs");
  const page = createElement(QueryClientProvider, { client, children: createElement(EarlyPages) });
  await render(page);
  await vi.waitFor(() => expect(idles).toHaveLength(1));
  idles[0]();
  await vi.waitFor(() => expect(idles).toHaveLength(2));
  await unmount();
  idles[1]();
  await new Promise(resolve => setTimeout(resolve));
  expect(loads).toStrictEqual(["home"]);
  expect(idles).toHaveLength(2);
});

test("the early load asks for no idle time when the app closed while a page loaded", async () => {
  const idles: (() => void)[] = [];
  vi.stubGlobal("requestIdleCallback", (run: () => void) => idles.push(run));
  const { add, loads, client, EarlyPages } = await noPages();
  const file = deferred<void>();
  add("home", () => file.promise);
  add("jobs");
  await render(createElement(QueryClientProvider, { client, children: createElement(EarlyPages) }));
  await vi.waitFor(() => expect(idles).toHaveLength(1));
  idles[0]();
  await vi.waitFor(() => expect(loads).toStrictEqual(["home"]));
  await unmount();
  file.resolve();
  await new Promise(resolve => setTimeout(resolve));
  expect(idles).toHaveLength(1);
});

test("the app loads every page early, and then each opens with no wait", async () => {
  const idle = vi.fn((run: () => void) => setTimeout(run));
  vi.stubGlobal("requestIdleCallback", idle);
  fromFixtures();
  await openApp("#/jobs");
  await eventually(() => expect(idle).toHaveBeenCalled());
  const { loadPagesEarly } = await import("./lazy-page");
  await act(() => loadPagesEarly(new QueryClient()));
  for (const hash of ["#/home", "#/automations", "#/insights", "#/evals", "#/agents", "#/pipelines/default", "#/pipelines", "#/jobs/j_review", "#/jobs", "#/new", "#/runners", "#/settings/projects"]) {
    await navigate(hash);
    expect(query("main").hasAttribute("aria-busy"), hash).toBe(false);
    expect(query("main").textContent, hash).not.toMatch(/Loading Jidoka|Couldn’t load this page/);
  }
});

test("while a page loads, the last one stays and the app says what it opens, and the new page starts at its top", async () => {
  const file = deferred<void>();
  vi.doMock("@/features/insights/insights-page", async original => {
    await file.promise;
    return original();
  });
  onTestFinished(() => { vi.doUnmock("@/features/insights/insights-page"); });
  fromFixtures();
  await openApp("#/jobs");
  await eventually(() => expect(query("h1").textContent).toBe("Jobs"));
  const main = query("main");
  const current = () => query('nav[aria-label="Primary"] [aria-current="page"]').textContent;
  const announced = () => query('[role="status"].sr-only').textContent;
  main.scrollTop = 400;

  await navigate("#/insights");
  expect(query("h1").textContent, "the last page stays").toBe("Jobs");
  expect(current(), "the navigation follows the address").toBe("Insights");
  expect(main.getAttribute("aria-busy")).toBe("true");
  expect(main.scrollTop).toBe(400);
  await eventually(() => expect(announced()).toBe("Loading Insights"));

  file.resolve();
  await eventually(() => expect(query("h1").textContent).toBe("Insights"));
  expect(main.hasAttribute("aria-busy")).toBe(false);
  expect(main.scrollTop).toBe(0);
  expect(announced()).toBe("");
});
