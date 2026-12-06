// The Jobs screen as redesigned on the design system (#23): what it shows a
// person who scans it, on a desk and on a phone, and what it keeps between
// visits.
import { readdir, readFile } from "node:fs/promises";
import { expect, test } from "vitest";
import React, { act } from "react";
import { JSDOM } from "jsdom";
import { job as buildJob, JobState, PullRequestState } from "./test-fixtures.js";
import { srcDir } from "./test-files.js";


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
  const { createRoot } = await import("react-dom/client");
  const { JobsPage } = await (await import("@/jobs/jobs-page"));
  let root = null;
  const render = async () => {
    root = createRoot(document.getElementById("root"));
    await act(async () => root.render(React.createElement(JobsPage, { jobs, runners: [], loaded: true })));
  };
  const unmount = async () => { await act(async () => root.unmount()); };
  context.onTestFinished(async () => {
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
  expect(toolbar.contains(chip("failed")), "the state filters are in the toolbar").toBeTruthy();
  expect(toolbar.contains(sourceSelect()), "and so is the source").toBeTruthy();

  await chooseSource("linear");
  await click(chip("failed"));
  expect(rowTitles()).toStrictEqual(["Fix the flaky retry test"]);

  // Open a job, then come back: the page unmounts and mounts again.
  await unmount();
  await render();
  expect(chip("failed").getAttribute("aria-pressed")).toBe("true");
  expect(sourceSelect().value).toBe("linear");
  expect(rowTitles()).toStrictEqual(["Fix the flaky retry test"]);

  // A new tab starts with every job.
  await unmount();
  dom.window.sessionStorage.clear();
  await render();
  expect(chip("").getAttribute("aria-pressed")).toBe("true");
  expect(rowTitles().length).toBe(jobs.length);
});

test("a filter that matches nothing says so and clears in one click", { timeout: 30000 }, async context => {
  const { dom } = await mount(context);
  await click(chip("cancelled"));
  const empty = document.querySelector('[data-slot="empty-state"]');
  expect(empty.textContent).toMatch(/No jobs match these filters/);
  expect(empty.querySelector("[data-hairline]"), "a filtered list is not an empty one, so it has no figure").toBe(null);

  const clear = [...empty.querySelectorAll("button")].find(button => button.textContent === "Clear filters");
  await click(clear);
  expect(document.querySelector('[data-slot="empty-state"]')).toBe(null);
  expect(rowTitles().length).toBe(jobs.length);
  expect(chip("").getAttribute("aria-pressed")).toBe("true");
  expect(JSON.parse(dom.window.sessionStorage.getItem("jidoka-jobs-filters"))).toStrictEqual({ source: "", quick: "" });
});

test("every row and card shows its state as an andon badge, and jobs waiting on a person stand on the attention ground", { timeout: 30000 }, async context => {
  await mount(context, { view: "board" });
  const attention = /bg-\(--status-attention-tint\)/;
  for (const card of document.querySelectorAll("[data-job-card]")) {
    const badge = card.querySelector('[data-slot="status-badge"]');
    expect(badge, `${card.dataset.jobCard} has a status badge`).toBeTruthy();
    expect(attention.test(card.className), `${card.dataset.jobCard} is on the attention ground only if it waits on a person`).toBe(badge.dataset.andon === "attention");
  }
  const gate = document.querySelector('[data-job-card="t_gate"] [data-slot="status-badge"]');
  expect(gate.textContent).toBe("Needs approval");
  expect(gate.title).toBe("Gate (deploy): Promote build 41?");

  await click([...document.querySelectorAll('[aria-label="Show jobs as"] button')].find(button => button.textContent === "List"));
  const waiting = [...document.querySelectorAll("[data-job-row]")].filter(row => attention.test(row.className)).map(row => row.dataset.jobRow);
  expect(waiting.sort()).toStrictEqual(["t_gate", "t_review"]);
  const expected = { t_gate: "attention", t_review: "attention", t_fail: "stopped", t_done: "done", t_queued: "queued" };
  for (const row of document.querySelectorAll("[data-job-row]")) {
    expect(row.firstElementChild.dataset.column, "the state leads each row").toBe("status");
    expect(row.firstElementChild.querySelector('[data-slot="status-badge"]').dataset.andon).toBe(expected[row.dataset.jobRow]);
  }
});

test("on a phone each job is one row of its title, state, repository and age", { timeout: 30000 }, async context => {
  await mount(context);
  const stack = document.querySelector("[data-job-stack]");
  expect(stack.className, "the stack is the phone's list").toMatch(/\bsm:hidden\b/);
  expect(document.querySelector('[data-slot="table"]').className, "and the table is everyone else's").toMatch(/\bmax-sm:hidden\b/);
  const items = [...stack.querySelectorAll("[data-job-item]")];
  expect(items.length).toBe(jobs.length);
  const gate = items.find(item => item.dataset.jobItem === "t_gate");
  expect(gate.querySelector('a[href="#/jobs/t_gate"]').textContent).toBe("Approve the deploy");
  expect(gate.querySelector("a").className, "the title is never cut off").not.toMatch(/\btruncate\b|line-clamp/);
  expect(gate.querySelector('[data-slot="status-badge"]').textContent).toBe("Needs approval");
  expect(gate.textContent).toMatch(/acme\/api/);
  expect(gate.querySelector("time").dateTime, "and its age").toBe(at(5));
  expect(gate.className).toMatch(/bg-\(--status-attention-tint\)/);
});

// The screen is drawn from components/ui and the tokens alone, so none of the
// class names its old styles.css block defined may come back, and no colour
// or length may be written into it by hand.
test("the jobs screen uses none of its old classes and no raw colour or size", async () => {
  const folder = new URL("./jobs/", srcDir);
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
    for (const retiredClass of retired) expect(!classes.includes(retiredClass), `${name} uses the retired class ${retiredClass}`).toBeTruthy();
    const code = source.replace(/\/\/.*$/gm, "");
    for (const [pattern, what] of banned) expect(code, `${name} has ${what}`).not.toMatch(pattern);
  }
});
