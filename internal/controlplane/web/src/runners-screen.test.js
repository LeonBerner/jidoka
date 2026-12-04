// The Runners screen as redesigned on the design system (#27): what a runner
// is doing as an andon badge, the warning when no runner can start queued
// runs, and removal by keyboard alone.
import assert from "node:assert/strict";
import { readdir, readFile } from "node:fs/promises";
import test from "node:test";
import React, { act } from "react";
import { JSDOM } from "jsdom";
import { renderToStaticMarkup } from "react-dom/server";
import { createServer } from "vite";

const now = Date.UTC(2026, 10, 24, 12, 0, 0);
const ago = seconds => new Date(now - seconds * 1000).toISOString();

const fleet = [
  { name: "busy-box", kind: "docker", slots: 2, last_contact: ago(5), jobs: [{ run_id: "r1", ticket_id: "t_1", title: "Add dark mode", step: "implement", started_at: ago(120) }] },
  { name: "idle-box", kind: "local", slots: 1, last_contact: ago(5), jobs: [] },
  { name: "lost-box", kind: "local", slots: 1, last_contact: ago(3600), jobs: [] },
];

async function load(context) {
  const server = await createServer({ server: { middlewareMode: true, hmr: false }, appType: "custom", logLevel: "silent" });
  context.after(() => server.close());
  return server.ssrLoadModule("/src/runners/runners-page.jsx");
}

function page(RunnersPage, props) {
  const html = renderToStaticMarkup(React.createElement(RunnersPage, { loaded: true, now, ...props }));
  return new JSDOM(html).window.document;
}

test("each runner leads with its state as an andon badge: busy is running, online is done, not responding is stopped", async context => {
  const { RunnersPage } = await load(context);
  const document = page(RunnersPage, { runners: fleet });
  const badge = name => document.querySelector(`[data-runner="${name}"] [data-slot="status-badge"]`);
  assert.deepEqual([badge("busy-box"), badge("idle-box"), badge("lost-box")].map(element => [element.dataset.andon, element.textContent]), [
    ["running", "Busy"],
    ["done", "Online"],
    ["stopped", "Not responding"],
  ]);
  for (const row of document.querySelectorAll("[data-runner]")) assert.equal(row.querySelector("[data-slot=meter]")?.textContent.includes("busy"), true, "every runner shows its slots as a meter");
  assert.equal(document.querySelector('[data-runner="busy-box"] [data-slot=meter]').textContent, "1 of 2 slots busy");
  const job = document.querySelector('[data-runner="busy-box"] [data-runner-job="t_1"]');
  assert.equal(job.querySelector("a").getAttribute("href"), "#/jobs/t_1");
  assert.equal(job.querySelector("[data-slot=code]").textContent, "implement");
  assert.equal(job.querySelector("time").textContent, "2m 0s");
});

test("queued runs with no runner online put a warning above everything else on the screen", async context => {
  const { RunnersPage } = await load(context);
  const queue = { waiting: 2, oldest_queued_at: ago(300) };
  const offline = fleet.filter(runner => runner.name === "lost-box");

  const stalled = page(RunnersPage, { runners: offline, queue });
  const banner = stalled.querySelector("[data-runners-stalled]");
  assert.equal(banner.dataset.slot, "banner");
  assert.equal(banner.dataset.andon, "attention");
  assert.equal(banner.getAttribute("role"), "status");
  assert.equal(banner.querySelector("p").textContent, "No runner is online, so waiting runs cannot start");
  assert.match(banner.textContent, /2 runs are waiting for a runner, the oldest for 5m 0s\./);
  assert.match(banner.textContent, /start one with jidoka runner start/);
  assert.ok(banner.compareDocumentPosition(stalled.querySelector('ul[aria-label="Runners"]')) & 4, "the warning comes before the runners");
  assert.doesNotMatch(stalled.querySelector("[data-runners-sub]").textContent, /waiting/, "the summary leaves the wait to the warning");

  const none = page(RunnersPage, { runners: [], queue });
  assert.match(none.querySelector("[data-runners-stalled]").textContent, /Connect a runner below/);
  assert.ok(none.querySelector("[data-runners-stalled]").compareDocumentPosition(none.querySelector('[data-slot="empty-state"]')) & 4, "the warning comes before the empty state");

  assert.equal(page(RunnersPage, { runners: fleet, queue }).querySelector("[data-runners-stalled]"), null, "an online runner will take them");
  assert.match(page(RunnersPage, { runners: fleet, queue }).querySelector("[data-runners-sub]").textContent, /2 runs are waiting for a runner/);
  assert.equal(page(RunnersPage, { runners: offline, queue: { waiting: 0 } }).querySelector("[data-runners-stalled]"), null, "nothing waits, so nothing is stopped");
});

test("runs no online runner can take are an attention banner with the way to fix them", async context => {
  const { RunnersPage } = await load(context);
  const document = page(RunnersPage, { runners: fleet, queue: { waiting: 1, blocked: [{ harnesses: ["codex"], waiting: 1 }] } });
  const banner = document.querySelector("[data-runners-blocked]");
  assert.equal(banner.dataset.andon, "attention");
  assert.equal(banner.querySelector("p").textContent, "1 run is waiting for a runner with Codex. No online runner has it.");
  assert.match(banner.textContent, /Install the harness on a runner and restart the runner, or change the pipelines’ agents\./);
});

test("the loading screen is the fleet's panel in its final shape", async context => {
  const { RunnersPage } = await load(context);
  const document = page(RunnersPage, { runners: [], loaded: false });
  const skeleton = document.querySelector("[data-runners-skeleton]");
  assert.equal(skeleton.getAttribute("aria-busy"), "true");
  assert.ok(skeleton.querySelector('[data-slot="panel"]'), "the skeleton sits in the panel the runners will");
  for (const row of skeleton.querySelectorAll("[data-skeleton-row]")) assert.equal(row.children.length, 6, "a skeleton row has a runner row's columns");
  assert.equal(document.querySelector('[data-slot="empty-state"]'), null);
});

test("Remove asks in place; Escape keeps the runner and puts focus back on Remove", { timeout: 30000 }, async context => {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/runners" });
  const previous = new Map();
  for (const name of ["window", "document", "navigator", "HTMLElement", "KeyboardEvent", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;
  const server = await createServer({ server: { middlewareMode: true, hmr: false }, appType: "custom", logLevel: "silent" });
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(document.getElementById("root"));
  context.after(async () => {
    await act(async () => root.unmount());
    await server.close();
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else delete globalThis[name];
    }
  });
  const { RunnersPage } = await server.ssrLoadModule("/src/runners/runners-page.jsx");
  await act(async () => root.render(React.createElement(RunnersPage, { runners: fleet, queue: { waiting: 0 }, loaded: true, role: "admin", now })));

  assert.deepEqual([...document.querySelectorAll('[aria-label^="Remove "]')].map(button => button.getAttribute("aria-label")), ["Remove lost-box"], "only a runner that stopped answering with nothing to hand back");
  await act(async () => document.querySelector('[aria-label="Remove lost-box"]').click());
  const group = document.querySelector('[role="group"][aria-label="Remove lost-box?"]');
  assert.equal(document.activeElement.textContent, "Keep", "focus moves to the way back");
  await act(async () => group.dispatchEvent(new window.KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
  assert.equal(document.querySelector('[aria-label="Remove lost-box?"]'), null);
  assert.equal(document.activeElement.getAttribute("aria-label"), "Remove lost-box");
});

// The screen is drawn from components/ui and the tokens alone, so none of the
// class names its old styles.css block defined may come back, and no colour
// or length may be written into it by hand.
test("the runners screen uses none of its old classes and no raw colour or size", async () => {
  const folder = new URL("./runners/", import.meta.url);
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
    for (const retiredClass of retired) assert.ok(!classes.includes(retiredClass), `${name} uses the retired class ${retiredClass}`);
    for (const [pattern, what] of banned) assert.doesNotMatch(code, pattern, `${name} has ${what}`);
  }
});
