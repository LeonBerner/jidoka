// The Jobs screen as redesigned on the design system (#23): what it shows a
// person who scans it, on a desk and on a phone, and what it keeps between
// visits.
import assert from "node:assert/strict";
import { readdir, readFile } from "node:fs/promises";
import test from "node:test";
import React, { act } from "react";
import { JSDOM } from "jsdom";
import { contract } from "./test-fixtures.js";
import { testVite } from "./test-vite.js";

const { JobState, PullRequestState, job: buildJob } = await contract();

const now = Date.UTC(2026, 10, 24, 12, 0, 0);
const at = minutesAgo => new Date(now - minutesAgo * 60_000).toISOString();
const job = (id, title, fields) => buildJob({ id, title, repository: "acme/api", pipeline: "default", source: "web", createdAt: at(5), updatedAt: at(5), ...fields });

const jobs = [
  job("t_gate", "Approve the deploy", { state: JobState.WAITING, gate: { step: "deploy", message: "Promote build 41?" } }),
  job("t_review", "Review the schema change", { state: JobState.PR_READY, pullRequest: { number: 7, state: PullRequestState.OPEN, url: "https://github.com/acme/api/pull/7" } }),
  job("t_fail", "Fix the flaky retry test", { state: JobState.FAILED, source: "linear" }),
  job("t_done", "Rename the settings route", { state: JobState.DONE }),
  job("t_queued", "Upgrade the Go toolchain", { state: JobState.QUEUED }),
];

async function mount(context, { view = "list" } = {}) {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/jobs" });
  const previous = new Map();
  for (const name of ["window", "document", "navigator", "HTMLElement", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }
  previous.set("localStorage", Object.getOwnPropertyDescriptor(globalThis, "localStorage"));
  Object.defineProperty(globalThis, "localStorage", { configurable: true, writable: true, value: dom.window.localStorage });
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;
  dom.window.localStorage.setItem("jidoka-jobs-view", view);
  const server = await testVite();
  const { createRoot } = await import("react-dom/client");
  const { JobsPage } = await server.ssrLoadModule("/src/jobs/jobs-page.tsx");
  let root = null;
  const render = async () => {
    root = createRoot(document.getElementById("root"));
    await act(async () => root.render(React.createElement(JobsPage, { jobs, runners: [], loaded: true })));
  };
  const unmount = async () => { await act(async () => root.unmount()); };
  context.after(async () => {
    await unmount();
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else delete globalThis[name];
    }
  });
  await render();
  return { dom, render, unmount };
}

const click = async element => act(async () => element.dispatchEvent(new window.MouseEvent("click", { bubbles: true })));
const rowTitles = () => [...document.querySelectorAll("[data-job-row] [data-job-title]")].map(link => link.textContent);
const chip = value => document.querySelector(`[aria-label="Show jobs that are"] [data-value="${value}"]`);
const sourceSelect = () => document.querySelector('select[aria-label="Source"]');

async function chooseSource(value) {
  await act(async () => {
    sourceSelect().value = value;
    sourceSelect().dispatchEvent(new window.Event("change", { bubbles: true }));
  });
}

test("the filters are one toolbar, and they last when a person leaves Jobs and comes back", { timeout: 30000 }, async context => {
  const { dom, render, unmount } = await mount(context);
  const toolbar = document.querySelector('[data-slot="toolbar"][aria-label="Filter jobs"]');
  assert.ok(toolbar.contains(chip("failed")), "the state filters are in the toolbar");
  assert.ok(toolbar.contains(sourceSelect()), "and so is the source");

  await chooseSource("linear");
  await click(chip("failed"));
  assert.deepEqual(rowTitles(), ["Fix the flaky retry test"]);

  // Open a job, then come back: the page unmounts and mounts again.
  await unmount();
  await render();
  assert.equal(chip("failed").getAttribute("aria-pressed"), "true");
  assert.equal(sourceSelect().value, "linear");
  assert.deepEqual(rowTitles(), ["Fix the flaky retry test"]);

  // A new tab starts with every job.
  await unmount();
  dom.window.sessionStorage.clear();
  await render();
  assert.equal(chip("").getAttribute("aria-pressed"), "true");
  assert.equal(rowTitles().length, jobs.length);
});

test("a filter that matches nothing says so and clears in one click", { timeout: 30000 }, async context => {
  const { dom } = await mount(context);
  await click(chip("cancelled"));
  const empty = document.querySelector('[data-slot="empty-state"]');
  assert.match(empty.textContent, /No jobs match these filters/);
  assert.equal(empty.querySelector("[data-hairline]"), null, "a filtered list is not an empty one, so it has no figure");

  const clear = [...empty.querySelectorAll("button")].find(button => button.textContent === "Clear filters");
  await click(clear);
  assert.equal(document.querySelector('[data-slot="empty-state"]'), null);
  assert.equal(rowTitles().length, jobs.length);
  assert.equal(chip("").getAttribute("aria-pressed"), "true");
  assert.deepEqual(JSON.parse(dom.window.sessionStorage.getItem("jidoka-jobs-filters")), { source: "", quick: "" });
});

test("every row and card shows its state as an andon badge, and jobs waiting on a person stand on the attention ground", { timeout: 30000 }, async context => {
  await mount(context, { view: "board" });
  const attention = /bg-\(--status-attention-tint\)/;
  for (const card of document.querySelectorAll("[data-job-card]")) {
    const badge = card.querySelector('[data-slot="status-badge"]');
    assert.ok(badge, `${card.dataset.jobCard} has a status badge`);
    assert.equal(attention.test(card.className), badge.dataset.andon === "attention", `${card.dataset.jobCard} is on the attention ground only if it waits on a person`);
  }
  const gate = document.querySelector('[data-job-card="t_gate"] [data-slot="status-badge"]');
  assert.equal(gate.textContent, "Needs approval");
  assert.equal(gate.title, "Gate (deploy): Promote build 41?");

  await click([...document.querySelectorAll('[aria-label="Show jobs as"] button')].find(button => button.textContent === "List"));
  const waiting = [...document.querySelectorAll("[data-job-row]")].filter(row => attention.test(row.className)).map(row => row.dataset.jobRow);
  assert.deepEqual(waiting.sort(), ["t_gate", "t_review"]);
  const expected = { t_gate: "attention", t_review: "attention", t_fail: "stopped", t_done: "done", t_queued: "queued" };
  for (const row of document.querySelectorAll("[data-job-row]")) {
    assert.equal(row.firstElementChild.dataset.column, "status", "the state leads each row");
    assert.equal(row.firstElementChild.querySelector('[data-slot="status-badge"]').dataset.andon, expected[row.dataset.jobRow]);
  }
});

test("on a phone each job is one row of its title, state, repository and age", { timeout: 30000 }, async context => {
  await mount(context);
  const stack = document.querySelector("[data-job-stack]");
  assert.match(stack.className, /\bsm:hidden\b/, "the stack is the phone's list");
  assert.match(document.querySelector('[data-slot="table"]').className, /\bmax-sm:hidden\b/, "and the table is everyone else's");
  const items = [...stack.querySelectorAll("[data-job-item]")];
  assert.equal(items.length, jobs.length);
  const gate = items.find(item => item.dataset.jobItem === "t_gate");
  assert.equal(gate.querySelector('a[href="#/jobs/t_gate"]').textContent, "Approve the deploy");
  assert.doesNotMatch(gate.querySelector("a").className, /\btruncate\b|line-clamp/, "the title is never cut off");
  assert.equal(gate.querySelector('[data-slot="status-badge"]').textContent, "Needs approval");
  assert.match(gate.textContent, /acme\/api/);
  assert.equal(gate.querySelector("time").dateTime, at(5), "and its age");
  assert.match(gate.className, /bg-\(--status-attention-tint\)/);
});

// The screen is drawn from components/ui and the tokens alone, so none of the
// class names its old styles.css block defined may come back, and no colour
// or length may be written into it by hand.
test("the jobs screen uses none of its old classes and no raw colour or size", async () => {
  const folder = new URL("./jobs/", import.meta.url);
  const retired = ["jobs", "job-title", "job-detail", "job-updated", "job-pr", "job-risk", "job-preset", "job-source", "job-filters", "quick-filters", "filter-chip", "filter-chip-count", "source-filter", "link-button", "page-actions", "board", "board-column", "board-column-head", "board-dot", "board-count", "board-card", "board-card-title", "board-card-foot", "gate-badge", "preset-badge", "pagination", "pill", "page", "page-head", "empty", "list-card", "jobs-skeleton", "page-refresh", "page-updating", "state-working"];
  const banned = [
    [/#[0-9a-f]{3,8}\b/i, "a hex colour"],
    [/\b(?:rgba?|hsla?|oklch|oklab|color-mix)\(/, "a colour function"],
    [/\d(?:px|rem)\b/, "a px or rem length"],
    [/\bstyle=\{/, "an inline style"],
  ];
  for (const name of await readdir(folder)) {
    const source = await readFile(new URL(name, folder), "utf8");
    const classes = [...source.matchAll(/className=(?:"([^"]*)"|\{[^}]*?"([^"]*)")/g)].flatMap(match => (match[1] ?? match[2]).split(/\s+/));
    for (const retiredClass of retired) assert.ok(!classes.includes(retiredClass), `${name} uses the retired class ${retiredClass}`);
    const code = source.replace(/\/\/.*$/gm, "");
    for (const [pattern, what] of banned) assert.doesNotMatch(code, pattern, `${name} has ${what}`);
  }
});
