import { expect, test } from "vitest";
import React from "react";
import { create, getJob, job, JobSchema, JobState, type Job, PullRequestState } from "@/testing/fixtures";
import { staticHtml } from "@/testing/dom";
import { JobView } from "./page";
import { Source } from "@/components/source-mark";

const now = new Date().toISOString();
const fromLinear = job({ id: "j_lin", title: "Fix the toasts", repository: "owner/repo", pipeline: "default", state: JobState.PR_READY, source: "linear", sourceUrl: "https://linear.app/team/issue/ENG-158/fix", pullRequest: { number: 12, url: "https://github.com/owner/repo/pull/12", state: PullRequestState.OPEN }, createdAt: now, updatedAt: now });
const fromCurl = job({ id: "j_api", title: "Bump the deps", repository: "owner/repo", pipeline: "default", state: JobState.DONE, source: "api", pullRequest: { number: 9, url: "https://github.com/owner/repo/pull/9", state: PullRequestState.MERGED }, createdAt: now, updatedAt: now });

test("a job from Linear links to its issue, and one from curl links nowhere", () => {
  const page = (found: Job) => staticHtml(React.createElement(JobView, { detail: getJob({ job: found }) }));

  const linear = page(fromLinear);
  expect(linear).toMatch(/<dt[^>]*>Source<\/dt><dd[^>]*><span data-slot="badge" class="[^"]*\bsource" data-source="linear">.*?Linear<\/span><\/span><a data-slot="text-link" href="https:\/\/linear.app\/team\/issue\/ENG-158\/fix" target="_blank" rel="noreferrer"[^>]*>Open in Linear/);

  const curl = page(fromCurl);
  expect(curl).toMatch(/<dt[^>]*>Source<\/dt><dd[^>]*><span data-slot="badge" class="[^"]*\bsource" data-source="api">.*?API<\/span><\/span><\/dd>/);

  const unsafe = page(create(JobSchema, { ...fromLinear, sourceUrl: "javascript:alert(1)" }));
  expect(unsafe).not.toMatch(/javascript:/);
});
