// The Jobs screen as redesigned on the design system (#23): what it shows a
// person who scans it, on a desk and on a phone, and what it keeps between
// visits.
import { expect, test } from "vitest";
import React from "react";
import { JobsPage } from "@/jobs/jobs-page";
import { job as buildJob, JobState, PullRequestState } from "./test-fixtures";
import { buttonNamed, click, query, queryAll, render, setValue, unmount, visit } from "./test-dom";
import { scanned } from "./test-files";

const now = Date.UTC(2026, 10, 24, 12, 0, 0);
const at = (minutesAgo: number) => new Date(now - minutesAgo * 60_000).toISOString();
const job = (id: string, title: string, fields: Parameters<typeof buildJob>[0]) => buildJob({ id, title, repository: "acme/api", pipeline: "default", source: "web", createdAt: at(5), updatedAt: at(5), ...fields });

const jobs = [
  job("t_gate", "Approve the deploy", { state: JobState.WAITING, gate: { step: "deploy", message: "Promote build 41?" } }),
  job("t_review", "Review the schema change", { state: JobState.PR_READY, pullRequest: { number: 7, state: PullRequestState.OPEN, url: "https://github.com/acme/api/pull/7" } }),
  job("t_fail", "Fix the flaky retry test", { state: JobState.FAILED, source: "linear" }),
  job("t_done", "Rename the settings route", { state: JobState.DONE }),
  job("t_queued", "Upgrade the Go toolchain", { state: JobState.QUEUED }),
];

const jobsPage = () => React.createElement(JobsPage, { jobs, runners: [], loaded: true });

async function showJobs(view = "list") {
  visit("#/jobs");
  localStorage.setItem("jidoka-jobs-view", view);
  await render(jobsPage());
}

const rowTitles = () => queryAll("[data-job-row] [data-job-title]").map(link => link.textContent);
const chip = (value: string) => query(`[aria-label="Show jobs that are"] [data-value="${value}"]`);
const sourceSelect = () => query<HTMLSelectElement>('select[aria-label="Source"]');

test("the filters are one toolbar, and they last when a person leaves Jobs and comes back", async () => {
  await showJobs();
  const toolbar = query('[data-slot="toolbar"][aria-label="Filter jobs"]');
  expect(toolbar.contains(chip("failed")), "the state filters are in the toolbar").toBeTruthy();
  expect(toolbar.contains(sourceSelect()), "and so is the source").toBeTruthy();

  await setValue(sourceSelect(), "linear");
  await click(chip("failed"));
  expect(rowTitles()).toStrictEqual(["Fix the flaky retry test"]);

  // Open a job, then come back: the page unmounts and mounts again.
  await unmount();
  await render(jobsPage());
  expect(chip("failed").getAttribute("aria-pressed")).toBe("true");
  expect(sourceSelect().value).toBe("linear");
  expect(rowTitles()).toStrictEqual(["Fix the flaky retry test"]);

  // A new tab starts with every job.
  await unmount();
  sessionStorage.clear();
  await render(jobsPage());
  expect(chip("").getAttribute("aria-pressed")).toBe("true");
  expect(rowTitles().length).toBe(jobs.length);
});

test("a filter that matches nothing says so and clears in one click", async () => {
  await showJobs();
  await click(chip("cancelled"));
  const empty = query('[data-slot="empty-state"]');
  expect(empty.textContent).toMatch(/No jobs match these filters/);
  expect(empty.querySelector("[data-hairline]"), "a filtered list is not an empty one, so it has no figure").toBe(null);

  await click(buttonNamed("Clear filters", empty));
  expect(document.querySelector('[data-slot="empty-state"]')).toBe(null);
  expect(rowTitles().length).toBe(jobs.length);
  expect(chip("").getAttribute("aria-pressed")).toBe("true");
  expect(JSON.parse(sessionStorage.getItem("jidoka-jobs-filters") ?? "null")).toStrictEqual({ source: "", quick: "" });
});

test("every row and card shows its state as an andon badge, and jobs waiting on a person stand on the attention ground", async () => {
  await showJobs("board");
  const attention = /bg-\(--status-attention-tint\)/;
  for (const card of queryAll("[data-job-card]")) {
    const badge = query('[data-slot="status-badge"]', card);
    expect(badge, `${card.dataset.jobCard} has a status badge`).toBeTruthy();
    expect(attention.test(card.className), `${card.dataset.jobCard} is on the attention ground only if it waits on a person`).toBe(badge.dataset.andon === "attention");
  }
  const gate = query('[data-job-card="t_gate"] [data-slot="status-badge"]');
  expect(gate.textContent).toBe("Needs approval");
  expect(gate.title).toBe("Gate (deploy): Promote build 41?");

  await click(buttonNamed("List", query('[aria-label="Show jobs as"]')));
  const waiting = queryAll("[data-job-row]").filter(row => attention.test(row.className)).map(row => row.dataset.jobRow);
  expect(waiting.sort()).toStrictEqual(["t_gate", "t_review"]);
  const expected: Record<string, string> = { t_gate: "attention", t_review: "attention", t_fail: "stopped", t_done: "done", t_queued: "queued" };
  for (const row of queryAll("[data-job-row]")) {
    const lead = query(":scope > :first-child", row);
    expect(lead.dataset.column, "the state leads each row").toBe("status");
    expect(query('[data-slot="status-badge"]', lead).dataset.andon).toBe(expected[row.dataset.jobRow ?? ""]);
  }
});

test("on a phone each job is one row of its title, state, repository and age", async () => {
  await showJobs();
  const stack = query("[data-job-stack]");
  expect(stack.className, "the stack is the phone's list").toMatch(/\bsm:hidden\b/);
  expect(query('[data-slot="table"]').className, "and the table is everyone else's").toMatch(/\bmax-sm:hidden\b/);
  const items = queryAll("[data-job-item]", stack);
  expect(items.length).toBe(jobs.length);
  const gate = query('[data-job-item="t_gate"]', stack);
  expect(query('a[href="#/jobs/t_gate"]', gate).textContent).toBe("Approve the deploy");
  expect(query("a", gate).className, "the title is never cut off").not.toMatch(/\btruncate\b|line-clamp/);
  expect(query('[data-slot="status-badge"]', gate).textContent).toBe("Needs approval");
  expect(gate.textContent).toMatch(/acme\/api/);
  expect(query<HTMLTimeElement>("time", gate).dateTime, "and its age").toBe(at(5));
  expect(gate.className).toMatch(/bg-\(--status-attention-tint\)/);
});

// The screen is drawn from components/ui and the tokens alone, so none of the
// class names its old styles.css block defined may come back, and no colour
// or length may be written into it by hand.
test("the jobs screen uses none of its old classes and no raw colour or size", async () => {
  const sources = scanned(import.meta.glob<string>("./jobs/*", { query: "?raw", import: "default", eager: true }), "./jobs/", "./jobs/jobs-page.tsx");
  const retired = ["jobs", "job-title", "job-detail", "job-updated", "job-pr", "job-risk", "job-preset", "job-source", "job-filters", "quick-filters", "filter-chip", "filter-chip-count", "source-filter", "link-button", "page-actions", "board", "board-column", "board-column-head", "board-dot", "board-count", "board-card", "board-card-title", "board-card-foot", "gate-badge", "preset-badge", "pagination", "pill", "page", "page-head", "empty", "list-card", "jobs-skeleton", "page-refresh", "page-updating", "state-working"];
  const banned = [
    [/#[0-9a-f]{3,8}\b/i, "a hex colour"],
    [/\b(?:rgba?|hsla?|oklch|oklab|color-mix)\(/, "a colour function"],
    [/\d(?:px|rem)\b/, "a px or rem length"],
    [/\bstyle=\{/, "an inline style"],
  ];
  for (const [name, source] of sources) {
    const classes = [...source.matchAll(/className=(?:"([^"]*)"|\{[^}]*?"([^"]*)")/g)].flatMap(match => (match[1] ?? match[2]).split(/\s+/));
    for (const retiredClass of retired) expect(!classes.includes(retiredClass), `${name} uses the retired class ${retiredClass}`).toBeTruthy();
    const code = source.replace(/\/\/.*$/gm, "");
    for (const [pattern, what] of banned) expect(code, `${name} has ${what}`).not.toMatch(pattern);
  }
});
