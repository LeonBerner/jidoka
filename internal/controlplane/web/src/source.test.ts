import { expect, test } from "vitest";
import React from "react";
import { InsightsService, create, getJob, job, JobSchema, JobService, JobState, type Job, PullRequestState, stats } from "./test-fixtures";
import { listJobsFrom, mockApi } from "./test-api";
import { buttonNamed, click, eventually, query, queryAll, render, setValue, staticHtml } from "./test-dom";
import { JobsPage } from "@/jobs/jobs-page";
import { JobView } from "@/job/page";
import { DashboardPage } from "@/dashboard/dashboard-page";
import { Source } from "@/source-mark";
import { orderSources } from "@/jobs";

const now = new Date().toISOString();
const fromLinear = job({ id: "j_lin", title: "Fix the toasts", repository: "owner/repo", pipeline: "default", state: JobState.PR_READY, source: "linear", sourceUrl: "https://linear.app/team/issue/ENG-158/fix", pullRequest: { number: 12, url: "https://github.com/owner/repo/pull/12", state: PullRequestState.OPEN }, createdAt: now, updatedAt: now });
const fromCurl = job({ id: "j_api", title: "Bump the deps", repository: "owner/repo", pipeline: "default", state: JobState.DONE, source: "api", pullRequest: { number: 9, url: "https://github.com/owner/repo/pull/9", state: PullRequestState.MERGED }, createdAt: now, updatedAt: now });

// showJobs puts the jobs list on screen with the jobs given, as the control plane sends them.
async function showJobs(jobs: Job[]) {
  mockApi()
    .on(JobService.method.listJobs, listJobsFrom(jobs))
    .on(JobService.method.getJob, ({ jobId }) => getJob({ job: jobs.find(item => item.id === jobId) }));
  await render(React.createElement(JobsPage, { runners: [] }));
  await eventually(() => expect(queryAll("[data-job-row]")).toHaveLength(jobs.length));
}

test("the jobs list shows each job's source and its pull request as a chip", async () => {
  await showJobs([fromLinear, fromCurl]);
  const linear = query('[data-job-row="j_lin"]');
  const curl = query('[data-job-row="j_api"]');
  expect(query("[data-job-meta]", linear).innerHTML).toMatch(/<svg[^>]*lucide-square-kanban[^>]*>.*?<\/svg>Linear<\/span>$/);
  expect(query("[data-job-meta]", curl).innerHTML).toMatch(/<svg[^>]*lucide-terminal[^>]*>.*?<\/svg>API<\/span>$/);
  expect(query(".pr-chip", linear).outerHTML).toMatch(/^<a data-slot="badge" href="https:\/\/github.com\/owner\/repo\/pull\/12" target="_blank" rel="noreferrer" class="[^"]*\bpr-chip" data-state="open" aria-label="Pull request #12, open"><svg[^>]*lucide-git-pull-request[^>]*>.*?<\/svg><span class="tabular-nums">#12<\/span><span class="pr-chip-state font-normal">Open<\/span><\/a>$/);
  expect(query(".pr-chip", curl).outerHTML).toMatch(/^<a data-slot="status-badge"[^>]*\bpr-chip" data-andon="done" data-state="merged"[^>]*><svg[^>]*lucide-git-merge[^>]*>.*Merged<\/span><\/a>$/);
  expect(query('[data-slot="status-icon"]', linear).getAttribute("aria-label")).toBe("Needs you");
  expect(queryAll('select[aria-label="Source"] option').map(option => option.textContent)).toStrictEqual(["Any source", "API", "Linear"]);
});

test("a job from Linear links to its issue, and one from curl links nowhere", () => {
  const page = (found: Job) => staticHtml(React.createElement(JobView, { detail: getJob({ job: found }) }));

  const linear = page(fromLinear);
  expect(linear).toMatch(/<dt[^>]*>Source<\/dt><dd[^>]*><span data-slot="badge" class="[^"]*\bsource" data-source="linear">.*?Linear<\/span><\/span><a data-slot="text-link" href="https:\/\/linear.app\/team\/issue\/ENG-158\/fix" target="_blank" rel="noreferrer"[^>]*>Open in Linear/);

  const curl = page(fromCurl);
  expect(curl).toMatch(/<dt[^>]*>Source<\/dt><dd[^>]*><span data-slot="badge" class="[^"]*\bsource" data-source="api">.*?API<\/span><\/span><\/dd>/);

  const unsafe = page(create(JobSchema, { ...fromLinear, sourceUrl: "javascript:alert(1)" }));
  expect(unsafe).not.toMatch(/javascript:/);
});

test("filtering the jobs list by source or state shows only those jobs", async () => {
  const fromWeb = job({ id: "j_web", title: "Tidy the README", repository: "owner/repo", pipeline: "default", source: "web", state: JobState.FAILED, createdAt: now, updatedAt: now });
  await showJobs([fromLinear, fromCurl, fromWeb]);
  const titles = () => queryAll("[data-job-row] [data-job-title]").map(cell => cell.textContent).sort();
  expect(titles()).toStrictEqual(["Bump the deps", "Fix the toasts", "Tidy the README"]);

  const source = query<HTMLSelectElement>('select[aria-label="Source"]');
  await setValue(source, "linear");
  expect(titles()).toStrictEqual(["Fix the toasts"]);

  await setValue(source, "");
  await setValue(query<HTMLSelectElement>('select[aria-label="State"]'), "failed");
  expect(titles()).toStrictEqual(["Tidy the README"]);

  await click(buttonNamed("Clear filters"));
  expect(titles().length).toBe(3);
});

test("the dashboard breaks jobs down by source", async () => {
  const jobs = (total: number, done: number, failed: number) => ({ total, active: 0, done, failed, cancelled: 0 });
  mockApi().on(InsightsService.method.getStats, () => stats({
    jobs: jobs(5, 4, 1), runs: { total: 5, succeeded: 4, failed: 1 }, successRate: 0.8,
    runTime: { median: 60000, p90: 90000 }, waitTime: { median: 1000, p90: 2000 }, tokens: 10,
    bySource: [{ name: "linear", jobs: jobs(3, 3, 0), runTime: 60000 }, { name: "api", jobs: jobs(2, 1, 1) }],
  }));
  await render(React.createElement(DashboardPage));
  await eventually(() => query('[aria-labelledby="sources-table"] tbody'));
  const rows = queryAll('[aria-labelledby="sources-table"] tbody tr');
  expect(rows.map(row => [query("th", row).textContent, query("td", row).textContent])).toStrictEqual([["Linear", "3"], ["API", "2"]]);
  expect(rows[0].querySelector('th .source[data-source="linear"] svg'), "each source has its icon").toBeTruthy();
});

test("a job from Forgejo issues shows the Forgejo mark and label", () => {
  const mark = staticHtml(React.createElement(Source, { source: "forgejo" }));
  expect(mark).toMatch(/^<span data-slot="badge" class="[^"]*\bsource" data-source="forgejo"><svg[^>]*class="lucide lucide-anvil[^"]*"[^>]*>.*?<\/svg><span>Forgejo<\/span><\/span>$/);
  expect(orderSources(["forgejo", "api", "github"])).toStrictEqual(["api", "github", "forgejo"]);
});
