// The Runners screen as redesigned on the design system (#27): what a runner
// is doing as an andon badge, the warning when no runner can start queued
// runs, and removal by keyboard alone.
import { readdir, readFile } from "node:fs/promises";
import { expect, test } from "vitest";
import React, { act, type ComponentProps } from "react";
import { JSDOM } from "jsdom";
import { renderToStaticMarkup } from "react-dom/server";
import { runner, runQueue, UserRole } from "./test-fixtures";
import { srcDir } from "./test-files";
import { query, queryAll } from "./test-dom";


const now = Date.UTC(2026, 10, 24, 12, 0, 0);
const ago = (seconds: number) => new Date(now - seconds * 1000).toISOString();

const fleet = [
  runner({ name: "busy-box", kind: "docker", slots: 2, lastContact: ago(5), jobs: [{ runId: "r1", jobId: "t_1", title: "Add dark mode", step: "implement", startedAt: ago(120) }] }),
  runner({ name: "idle-box", kind: "local", slots: 1, lastContact: ago(5), jobs: [] }),
  runner({ name: "lost-box", kind: "local", slots: 1, lastContact: ago(3600), jobs: [] }),
];

type RunnersPage = typeof import("@/runners/runners-page").RunnersPage;

function page(RunnersPage: RunnersPage, props: Partial<ComponentProps<RunnersPage>>) {
  const html = renderToStaticMarkup(React.createElement(RunnersPage, { loaded: true, now, ...props }));
  return new JSDOM(html).window.document;
}

test("each runner leads with its state as an andon badge: busy is running, online is done, not responding is stopped", async context => {
  const { RunnersPage } = await import("@/runners/runners-page");
  const document = page(RunnersPage, { runners: fleet });
  const badge = (name: string) => query(`[data-runner="${name}"] [data-slot="status-badge"]`, document);
  expect([badge("busy-box"), badge("idle-box"), badge("lost-box")].map(element => [element.dataset.andon, element.textContent])).toStrictEqual([
    ["running", "Busy"],
    ["done", "Online"],
    ["stopped", "Not responding"],
  ]);
  for (const row of queryAll("[data-runner]", document)) expect(row.querySelector("[data-slot=meter]")?.textContent?.includes("busy"), "every runner shows its slots as a meter").toBe(true);
  expect(query('[data-runner="busy-box"] [data-slot=meter]', document).textContent).toBe("1 of 2 slots busy");
  const job = query('[data-runner="busy-box"] [data-runner-job="t_1"]', document);
  expect(query("a", job).getAttribute("href")).toBe("#/jobs/t_1");
  expect(query("[data-slot=code]", job).textContent).toBe("implement");
  expect(query("time", job).textContent).toBe("2m 0s");
});

test("queued runs with no runner online put a warning above everything else on the screen", async context => {
  const { RunnersPage } = await import("@/runners/runners-page");
  const queue = runQueue({ waiting: 2, oldestQueuedAt: ago(300) });
  const offline = fleet.filter(runner => runner.name === "lost-box");

  const stalled = page(RunnersPage, { runners: offline, queue });
  const banner = query("[data-runners-stalled]", stalled);
  expect(banner.dataset.slot).toBe("banner");
  expect(banner.dataset.andon).toBe("attention");
  expect(banner.getAttribute("role")).toBe("status");
  expect(query("p", banner).textContent).toBe("No runner is online, so waiting runs cannot start");
  expect(banner.textContent).toMatch(/2 runs are waiting for a runner, the oldest for 5m 0s\./);
  expect(banner.textContent).toMatch(/start one with jidoka runner start/);
  expect(banner.compareDocumentPosition(query('ul[aria-label="Runners"]', stalled)) & 4, "the warning comes before the runners").toBeTruthy();
  expect(query("[data-runners-sub]", stalled).textContent, "the summary leaves the wait to the warning").not.toMatch(/waiting/);

  const none = page(RunnersPage, { runners: [], queue });
  expect(query("[data-runners-stalled]", none).textContent).toMatch(/Connect a runner below/);
  expect(query("[data-runners-stalled]", none).compareDocumentPosition(query('[data-slot="empty-state"]', none)) & 4, "the warning comes before the empty state").toBeTruthy();

  expect(page(RunnersPage, { runners: fleet, queue }).querySelector("[data-runners-stalled]"), "an online runner will take them").toBe(null);
  expect(query("[data-runners-sub]", page(RunnersPage, { runners: fleet, queue })).textContent).toMatch(/2 runs are waiting for a runner/);
  expect(page(RunnersPage, { runners: offline, queue: runQueue({ waiting: 0 }) }).querySelector("[data-runners-stalled]"), "nothing waits, so nothing is stopped").toBe(null);
});

test("runs no online runner can take are an attention banner with the way to fix them", async context => {
  const { RunnersPage } = await import("@/runners/runners-page");
  const document = page(RunnersPage, { runners: fleet, queue: runQueue({ waiting: 1, blocked: [{ harnesses: ["codex"], waiting: 1 }] }) });
  const banner = query("[data-runners-blocked]", document);
  expect(banner.dataset.andon).toBe("attention");
  expect(query("p", banner).textContent).toBe("1 run is waiting for a runner with Codex. No online runner has it.");
  expect(banner.textContent).toMatch(/Install the harness on a runner and restart the runner, or change the pipelines’ agents\./);
});

test("the loading screen is the fleet's panel in its final shape", async context => {
  const { RunnersPage } = await import("@/runners/runners-page");
  const document = page(RunnersPage, { runners: [], loaded: false });
  const skeleton = query("[data-runners-skeleton]", document);
  expect(skeleton.getAttribute("aria-busy")).toBe("true");
  expect(skeleton.querySelector('[data-slot="panel"]'), "the skeleton sits in the panel the runners will").toBeTruthy();
  for (const row of skeleton.querySelectorAll("[data-skeleton-row]")) expect(row.children.length, "a skeleton row has a runner row's columns").toBe(6);
  expect(document.querySelector('[data-slot="empty-state"]')).toBe(null);
});

test("Remove asks in place; Escape keeps the runner and puts focus back on Remove", { timeout: 30000 }, async context => {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/runners" });
  const previous = new Map<string, PropertyDescriptor | undefined>();
  for (const name of ["window", "document", "navigator", "HTMLElement", "KeyboardEvent", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: Reflect.get(dom.window, name) });
  }
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(query("#root"));
  context.onTestFinished(async () => {
    await act(async () => root.unmount());
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else Reflect.deleteProperty(globalThis, name);
    }
  });
  const { RunnersPage } = await (await import("@/runners/runners-page"));
  await act(async () => root.render(React.createElement(RunnersPage, { runners: fleet, queue: runQueue({ waiting: 0 }), loaded: true, role: UserRole.ADMIN, now })));

  expect(queryAll('[aria-label^="Remove "]', document).map(button => button.getAttribute("aria-label")), "only a runner that stopped answering with nothing to hand back").toStrictEqual(["Remove lost-box"]);
  await act(async () => query('[aria-label="Remove lost-box"]', document).click());
  const group = query('[role="group"][aria-label="Remove lost-box?"]', document);
  expect(document.activeElement?.textContent, "focus moves to the way back").toBe("Keep");
  await act(async () => group.dispatchEvent(new window.KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
  expect(document.querySelector('[aria-label="Remove lost-box?"]')).toBe(null);
  expect(document.activeElement?.getAttribute("aria-label")).toBe("Remove lost-box");
});

// The screen is drawn from components/ui and the tokens alone, so none of the
// class names its old styles.css block defined may come back, and no colour
// or length may be written into it by hand.
test("the runners screen uses none of its old classes and no raw colour or size", async () => {
  const folder = new URL("./runners/", srcDir);
  const retired = ["runner-row", "runner-actions", "runner-slots", "slot-meter", "slot-meter-bar", "live-dot", "runner-name", "runner-harnesses", "runner-labels", "runner-label", "runner-jobs", "runner-job-step", "runners-head", "runners-skeleton", "skeleton-runner-row", "page", "page-head", "page-head-main", "page-sub", "page-warning", "page-skeleton", "skeleton", "skeleton-sub", "settings-sub-spacer", "list", "pill", "pill-success", "pill-warning", "ticket-meta", "token-confirm", "form-error", "state-working", "text-danger"];
  const banned = [
    [/#[0-9a-f]{3,8}\b/i, "a hex colour"],
    [/\b(?:rgba?|hsla?|oklch|oklab|color-mix)\(/, "a colour function"],
    [/\d(?:px|rem)\b/, "a px or rem length"],
    [/\bstyle=\{/, "an inline style"],
    [/components\/legacy\//, "a legacy component"],
  ];
  for (const name of await readdir(folder)) {
    const source = await readFile(new URL(name, folder), "utf8");
    const code = source.replace(/\/\/.*$/gm, "");
    // Every string may hold classes (runner-layout.js keeps them in an object), save an ARIA role.
    const classes = [...code.replace(/role="\w+"/g, "").matchAll(/"([^"]*)"/g)].flatMap(match => match[1].split(/\s+/));
    for (const retiredClass of retired) expect(!classes.includes(retiredClass), `${name} uses the retired class ${retiredClass}`).toBeTruthy();
    for (const [pattern, what] of banned) expect(code, `${name} has ${what}`).not.toMatch(pattern);
  }
});
