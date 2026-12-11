// The Jobs screen on the design system: only state has colour, a narrow list
// keeps what a person scans, the preview stands beside the list only where it
// fits, and the screen is drawn from components/ui and the tokens alone.
import { expect, test } from "vitest";
import React, { act } from "react";
import { JobsPage } from "@/jobs/jobs-page";
import { getJob, job as buildJob, JobService, JobState, PullRequestState } from "./test-fixtures";
import { listJobsFrom, mockApi } from "./test-api";
import { eventually, query, queryAll, render } from "./test-dom";
import { scanned } from "./test-files";

const now = new Date().toISOString();
const job = (id: string, title: string, fields: Parameters<typeof buildJob>[0]) => buildJob({ id, title, repository: "acme/api", pipeline: "default", source: "web", createdAt: now, updatedAt: now, ...fields });

const jobs = [
  job("j_gate", "Approve the deploy", { state: JobState.WAITING, gate: { step: "deploy", message: "Promote build 41?" } }),
  job("j_review", "Review the schema change", { state: JobState.PR_READY, pullRequest: { number: 7, state: PullRequestState.OPEN, url: "https://github.com/acme/api/pull/7" } }),
  job("j_ci", "Bump the linter", { state: JobState.PR_READY, pullRequest: { number: 8, state: PullRequestState.OPEN, waitsForChecks: true } }),
  job("j_fail", "Fix the flaky retry test", { state: JobState.FAILED }),
  job("j_run", "Center the toasts", { state: JobState.RUNNING }),
  job("j_queued", "Upgrade the Go toolchain", { state: JobState.QUEUED }),
  job("j_done", "Rename the settings route", { state: JobState.DONE }),
  job("j_merged", "Drop the old flag", { state: JobState.DONE, pullRequest: { number: 3, state: PullRequestState.MERGED } }),
  job("j_stop", "Drop the old tables", { state: JobState.CANCELLED }),
];

async function showJobs() {
  mockApi()
    .on(JobService.method.listJobs, listJobsFrom(jobs))
    .on(JobService.method.getJob, ({ jobId }) => getJob({ job: jobs.find(item => item.id === jobId) }));
  await render(React.createElement(JobsPage, { runners: [] }));
  await eventually(() => expect(queryAll("[data-job-row]")).toHaveLength(jobs.length));
}

test("each row's state is its icon in the state's colour, which says its word to a screen reader", async () => {
  await showJobs();
  const states = queryAll("[data-job-row]").map(row => {
    const icon = query('[data-slot="status-icon"]', row);
    return [row.dataset.jobRow, icon.dataset.andon, icon.getAttribute("aria-label")];
  });
  expect(states).toStrictEqual([
    ["j_gate", "attention", "Needs approval"],
    ["j_review", "attention", "Needs you"],
    ["j_fail", "stopped", "Failed"],
    ["j_run", "running", "Running"],
    ["j_ci", "running", "Waiting for CI"],
    ["j_queued", "queued", "Queued"],
    ["j_done", "done", "Done"],
    ["j_merged", "done", "Merged"],
    ["j_stop", "cancelled", "Cancelled"],
  ]);
  expect(query('[data-job-row="j_run"] [data-slot="status-icon"]').getAttribute("class"), "the running icon is the one thing that moves").toMatch(/animate-spin-running/);
});

test("in a narrow list a row keeps its state, title and age, and lets its title wrap", async () => {
  await showJobs();
  const row = query('[data-job-row="j_review"]');
  expect(query("[data-job-meta]", row).className).toMatch(/@max-lg:hidden/);
  expect(query(".pr-chip", row).parentElement?.className).toMatch(/@max-lg:hidden/);
  expect(query("time", row).closest(".\\@max-lg\\:hidden"), "the age stays").toBe(null);
  expect(query("a[data-job-title]", row).className, "a title is cut off only where the row has room for the rest").toMatch(/(^| )@lg:truncate( |$)/);
});

test("the preview stands beside the list only where it fits, and where it does not a click on a row opens the job", async () => {
  await showJobs();
  const preview = query("[data-job-preview]");
  expect(preview.className).toMatch(/(^| )hidden( |$)/);
  expect(preview.className).toMatch(/@4xl\/page:flex/);

  // Hidden, as the narrow window's style hides it.
  preview.style.display = "none";
  const link = query<HTMLAnchorElement>('[data-job-row="j_done"] a[data-job-title]');
  const followed = await act(async () => link.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true, detail: 1, button: 0 })));
  expect(followed).toBe(true);
});

// The screen is drawn from components/ui and the tokens alone, so none of the
// class names its old styles.css block defined may come back, and no colour
// or length may be written into it by hand.
test("the jobs screen uses none of its old classes and no raw colour or size", async () => {
  const sources = scanned(import.meta.glob<string>("./jobs/*", { query: "?raw", import: "default", eager: true }), "./jobs/", "./jobs/jobs-page.tsx");
  const retired = ["jobs", "job-title", "job-detail", "job-updated", "job-pr", "job-risk", "job-source", "job-filters", "quick-filters", "filter-chip", "filter-chip-count", "source-filter", "link-button", "page-actions", "board", "board-column", "board-column-head", "board-dot", "board-count", "board-card", "board-card-title", "board-card-foot", "gate-badge", "pagination", "pill", "page", "page-head", "empty", "list-card", "jobs-skeleton", "page-refresh", "page-updating", "state-working"];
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
