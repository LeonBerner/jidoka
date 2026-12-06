import { expect, test, vi } from "vitest";
import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { InsightsService, create, getJob, job, JobSchema, JobState, type Job, PullRequestState, stats } from "./test-fixtures";
import { mockApi } from "./test-api";
import { click, eventually, query, queryAll, render, setValue } from "./test-dom";
import { JobsPage } from "@/jobs/jobs-page";
import { JobView } from "@/job/page";
import { DashboardPage } from "@/dashboard/dashboard-page";
import { Source } from "@/source-mark";
import { orderSources } from "@/jobs";

const now = new Date().toISOString();
const fromLinear = job({ id: "t_lin", title: "Fix the toasts", repository: "owner/repo", pipeline: "default", state: JobState.PR_READY, source: "linear", sourceUrl: "https://linear.app/team/issue/ENG-158/fix", pullRequest: { number: 12, url: "https://github.com/owner/repo/pull/12", state: PullRequestState.OPEN }, createdAt: now, updatedAt: now });
const fromCurl = job({ id: "t_api", title: "Bump the deps", repository: "owner/repo", pipeline: "default", state: JobState.DONE, source: "api", pullRequest: { number: 9, url: "https://github.com/owner/repo/pull/9", state: PullRequestState.MERGED }, createdAt: now, updatedAt: now });

test("the jobs list shows each job's source and its pull request as a chip", () => {
  vi.stubGlobal("localStorage", { getItem: () => "list", setItem() {} });
  const list = renderToStaticMarkup(React.createElement(JobsPage, { jobs: [fromLinear, fromCurl], runners: [], loaded: true }));

  const rows = [...list.matchAll(/<tr [^>]*data-job-row[^>]*>(.*?)<\/tr>/g)].map(match => match[1]);
  const linear = rows.find(row => row.includes("Fix the toasts"));
  const curl = rows.find(row => row.includes("Bump the deps"));
  expect(linear).toMatch(/<span data-slot="badge" class="[^"]*\bsource" data-source="linear"><svg[^>]*>.*?<\/svg><span>Linear<\/span><\/span>/);
  expect(curl).toMatch(/data-source="api"><svg[^>]*>.*?<\/svg><span>API<\/span>/);
  expect(linear).toMatch(/<a data-slot="badge" href="https:\/\/github.com\/owner\/repo\/pull\/12" target="_blank" rel="noreferrer" class="[^"]*\bpr-chip" data-state="open" aria-label="Pull request #12, open"><svg[^>]*lucide-git-pull-request[^>]*>.*?<\/svg><span class="tabular-nums">#12<\/span><span class="pr-chip-state font-normal">Open<\/span><\/a>/);
  expect(linear).toMatch(/<span data-slot="status-badge"[^>]*data-andon="attention"[^>]*><svg[^>]*lucide-hand[^>]*>.*?<\/svg>Needs you<\/span>/);
  expect(curl).toMatch(/<a data-slot="status-badge"[^>]*\bpr-chip" data-andon="done" data-state="merged"[^>]*><svg[^>]*lucide-git-merge[^>]*>.*Merged<\/span><\/a>/);
  expect(curl).toMatch(/<span data-slot="status-badge"[^>]*data-andon="done"[^>]*><svg[^>]*lucide-check[^>]*>.*?<\/svg>Done<\/span>/);

  for (const label of ["Running", "Done", "Failed", "Needs a person", "Cancelled"]) expect(list, label).toMatch(new RegExp(`>${label}<span data-slot="segmented-count"`));
  expect(list).toMatch(/<option value="" selected="">All sources<\/option><option value="api">API<\/option><option value="linear">Linear<\/option>/);
});

test("a job from Linear links to its issue, and one from curl links nowhere", () => {
  const page = (found: Job) => renderToStaticMarkup(React.createElement(JobView, { detail: getJob({ job: found }) }));

  const linear = page(fromLinear);
  expect(linear).toMatch(/<dt[^>]*>Source<\/dt><dd[^>]*><span data-slot="badge" class="[^"]*\bsource" data-source="linear">.*?Linear<\/span><\/span><a data-slot="text-link" href="https:\/\/linear.app\/team\/issue\/ENG-158\/fix" target="_blank" rel="noreferrer"[^>]*>Open in Linear/);

  const curl = page(fromCurl);
  expect(curl).toMatch(/<dt[^>]*>Source<\/dt><dd[^>]*><span data-slot="badge" class="[^"]*\bsource" data-source="api">.*?API<\/span><\/span><\/dd>/);

  const unsafe = page(create(JobSchema, { ...fromLinear, sourceUrl: "javascript:alert(1)" }));
  expect(unsafe).not.toMatch(/javascript:/);
});

test("filtering the jobs list by source or state shows only those jobs", async () => {
  localStorage.setItem("jidoka-jobs-view", "list");
  const fromWeb = job({ id: "t_web", title: "Tidy the README", repository: "owner/repo", pipeline: "default", source: "web", state: JobState.FAILED, createdAt: now, updatedAt: now });
  await render(React.createElement(JobsPage, { jobs: [fromLinear, fromCurl, fromWeb], runners: [], loaded: true }));
  const titles = () => queryAll("[data-job-row] [data-job-title]").map(cell => cell.textContent).sort();
  expect(titles()).toStrictEqual(["Bump the deps", "Fix the toasts", "Tidy the README"]);

  const select = query<HTMLSelectElement>('select[aria-label="Source"]');
  await setValue(select, "linear");
  expect(titles()).toStrictEqual(["Fix the toasts"]);

  await setValue(select, "");
  const chip = query('[aria-label="Show jobs that are"] [data-value="failed"]');
  await click(chip);
  expect(chip.getAttribute("aria-pressed")).toBe("true");
  expect(titles()).toStrictEqual(["Tidy the README"]);

  // Clicking the chosen chip again shows every job.
  await click(chip);
  expect(titles().length).toBe(3);
});

test("the dashboard breaks jobs down by source", async () => {
  const jobs = (total: number, done: number, failed: number) => ({ total, active: 0, done, failed, cancelled: 0 });
  mockApi().on(InsightsService.method.getStats, () => stats({
    jobs: jobs(5, 4, 1), runs: { total: 5, succeeded: 4, failed: 1 }, successRate: 0.8,
    runTime: { median: 60000, p90: 90000 }, waitTime: { median: 1000, p90: 2000 }, tokens: 10,
    bySource: [{ name: "linear", jobs: jobs(3, 3, 0), runTime: 60000 }, { name: "api", jobs: jobs(2, 1, 1) }],
  }));
  await render(React.createElement(DashboardPage, { onSignedOut() {} }));
  await eventually(() => query('[aria-labelledby="sources-table"] tbody'));
  const rows = queryAll('[aria-labelledby="sources-table"] tbody tr');
  expect(rows.map(row => [query("th", row).textContent, query("td", row).textContent])).toStrictEqual([["Linear", "3"], ["API", "2"]]);
  expect(rows[0].querySelector('th .source[data-source="linear"] svg'), "each source has its icon").toBeTruthy();
});

test("a job from Forgejo issues shows the Forgejo mark and label", () => {
  const mark = renderToStaticMarkup(React.createElement(Source, { source: "forgejo" }));
  expect(mark).toMatch(/^<span data-slot="badge" class="[^"]*\bsource" data-source="forgejo"><svg[^>]*class="lucide lucide-anvil[^"]*"[^>]*>.*?<\/svg><span>Forgejo<\/span><\/span>$/);
  expect(orderSources(["forgejo", "api", "github"])).toStrictEqual(["api", "github", "forgejo"]);
});
