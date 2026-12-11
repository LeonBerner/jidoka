import { expect, test } from "vitest";
import React from "react";
import { JobPage, JobView } from "@/job/page";
import { mockApi } from "./test-api";
import { eventually, query, render, staticHtml } from "./test-dom";
import { JobService, JobState, RunService, delivery, getJob, job, runEvents } from "./test-fixtures";

const now = new Date().toISOString();
const inMinutes = (minutes: number) => new Date(Date.now() + minutes * 60_000).toISOString();
const detail = (...deliveries: Parameters<typeof delivery>[0][]) => getJob({
  job: job({ id: "j_1", title: "Fix the toasts", repository: "owner/repo", pipeline: "default", state: JobState.PR_READY, createdAt: now, updatedAt: now }),
  deliveries: deliveries.map(delivery),
});
const view = (...deliveries: Parameters<typeof delivery>[0][]) => staticHtml(React.createElement(JobView, { detail: detail(...deliveries) }));

test("a delivery that failed shows what it was, the server's error, its attempts and when it tries again", () => {
  const html = view({ kind: "message", attempts: 3, lastError: "github: 502 Bad Gateway", nextAttemptAt: inMinutes(4), createdAt: now });
  expect(html).toMatch(/data-deliveries/);
  expect(html).toMatch(/Comment on the issue/);
  expect(html).toMatch(/github: 502 Bad Gateway/);
  expect(html).toMatch(/3 attempts/);
  expect(html).toMatch(/Retrying in (3m|4m)/);
});

test("a delivery Jidoka gave up on says so, and does not promise a retry", () => {
  const html = view({ kind: "webhook", attempts: 1, lastError: "404 Not Found", givenUp: true, createdAt: now });
  expect(html).toMatch(/Webhook/);
  expect(html).toMatch(/1 attempt</);
  expect(html).toMatch(/Gave up/);
  expect(html).toMatch(/404 Not Found/);
  expect(html).not.toMatch(/Retrying/);
});

test("each known kind has words, and a kind the page does not know shows as its name", () => {
  const html = view(
    { kind: "trigger", attempts: 1, lastError: "x", nextAttemptAt: inMinutes(1) },
    { kind: "tracker", attempts: 1, lastError: "x", nextAttemptAt: inMinutes(1) },
    { kind: "screenshots", attempts: 1, lastError: "x", nextAttemptAt: inMinutes(1) },
    { kind: "carrier-pigeon", attempts: 1, lastError: "x", nextAttemptAt: inMinutes(1) },
  );
  expect(html).toMatch(/Start the child job/);
  expect(html).toMatch(/Update the tracker/);
  expect(html).toMatch(/Delete the screenshots branch/);
  expect(html).toMatch(/carrier-pigeon/);
});

test("a delivery with no failed attempt shows nothing, and a job with none has no panel", () => {
  expect(view({ kind: "message", attempts: 0, nextAttemptAt: inMinutes(0) })).not.toMatch(/data-deliveries/);
  expect(view()).not.toMatch(/data-deliveries/);
});

test("a retry that is due says it is retrying now", () => {
  expect(view({ kind: "message", attempts: 2, lastError: "timeout", nextAttemptAt: inMinutes(-1) })).toMatch(/Retrying now/);
});

test("the job page loads a job's deliveries from GetJob", async () => {
  mockApi()
    .on(JobService.method.getJob, () => detail({ kind: "message", attempts: 2, lastError: "timeout", nextAttemptAt: inMinutes(10) }))
    .on(RunService.method.listRunEvents, () => runEvents());
  await render(React.createElement(JobPage, { jobID: "j_1" }));
  await eventually(() => query("[data-delivery]"));
  expect(query("[data-delivery]").textContent).toMatch(/Comment on the issue.*timeout.*2 attempts/);
});
