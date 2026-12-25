import { expect, test } from "vitest";
import React from "react";
import { getJob, job, JobService, JobState, type Job, PullRequestState } from "@/testing/fixtures";
import { listJobsFrom, mockApi } from "@/testing/api";
import { buttonNamed, click, eventually, query, queryAll, render, setValue } from "@/testing/dom";
import { JobsPage } from "./jobs-page";

const now = new Date().toISOString();
const fromLinear = job({ id: "j_lin", title: "Fix the toasts", repository: "owner/repo", pipeline: "default", state: JobState.PR_READY, source: "linear", sourceUrl: "https://linear.app/team/issue/ENG-158/fix", pullRequest: { number: 12, url: "https://github.com/owner/repo/pull/12", state: PullRequestState.OPEN }, createdAt: now, updatedAt: now });
const fromCurl = job({ id: "j_api", title: "Bump the deps", repository: "owner/repo", pipeline: "default", state: JobState.DONE, source: "api", pullRequest: { number: 9, url: "https://github.com/owner/repo/pull/9", state: PullRequestState.MERGED }, createdAt: now, updatedAt: now });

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
