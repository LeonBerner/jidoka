import assert from "node:assert/strict";
import test from "node:test";
import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { contract, runner } from "./test-fixtures.js";
import { testVite } from "./test-vite.js";

const { JobState, RunState, StepState, job, run, getJob } = await contract();

// The board and the job page are rendered as HTML, as the browser first gets them.
test("a running job shows its step, how long it has run and what it is doing", { timeout: 30000 }, async context => {
  const server = await testVite();
  const { JobsPage } = await server.ssrLoadModule("/src/jobs/jobs-page.tsx");

  const minutesAgo = minutes => new Date(Date.now() - minutes * 60000).toISOString();
  const running = job({ id: "t_1", title: "Center the toasts", repository: "owner/repo", pipeline: "default", state: JobState.RUNNING, createdAt: minutesAgo(9), updatedAt: minutesAgo(1) });
  const progress = { runId: "run_1", jobId: "t_1", startedAt: minutesAgo(9), step: "work", stepStartedAt: minutesAgo(7), action: "Run go test ./..." };
  const board = renderToStaticMarkup(React.createElement(JobsPage, { jobs: [running], runners: [runner({ name: "runner-1", jobs: [progress] })], loaded: true }));
  assert.match(board, /<code data-slot="code"[^>]*data-step="true">work<\/code><span data-elapsed="true"[^>]*>7m \ds<\/span>/);
  assert.match(board, /<p data-action="true"[^>]*title="Run go test \.\/\.\.\.">Run go test \.\/\.\.\.<\/p>/);

  assert.match(board, /<li data-job-card="t_1" data-state="running"/, "the running card is marked so it can show it is live");
  assert.match(board, /data-andon="running"[^>]*><svg[^>]*animate-spin-running[^>]*>.*?<\/svg>Running</, "its state badge is the one thing that moves");

  const quiet = renderToStaticMarkup(React.createElement(JobsPage, { jobs: [running], runners: [runner({ name: "runner-1", jobs: [{ ...progress, step: "", action: "" }] })], loaded: true }));
  assert.doesNotMatch(quiet, /data-now-doing/, "a job with no progress yet shows none");
});

test("a run that saved its change as a patch offers it from the job page", async context => {
  const server = await testVite();
  const { JobView } = await server.ssrLoadModule("/src/job/page.tsx");
  const now = new Date().toISOString();
  const failed = job({ id: "t_1", title: "Use Postgres", repository: "owner/repo", pipeline: "default", state: JobState.FAILED, createdAt: now, updatedAt: now });
  const publish = { id: "run_1", state: RunState.FAILED, startedAt: now, endedAt: now, steps: [{ name: "publish", state: StepState.FAILED }] };
  const page = hasPatch => renderToStaticMarkup(React.createElement(JobView, { detail: getJob({ job: failed, runs: [run({ ...publish, hasPatch })] }) }));
  assert.match(page(true), /data-attempt-patch.*Download the change as a patch/);
  assert.match(page(true), /Apply it with <code[^>]*>git am<\/code>/);
  assert.doesNotMatch(page(false), /data-attempt-patch/, "a run with no patch offers none");
});

test("a queued job names the harness no online runner has", async context => {
  const server = await testVite();
  const { JobView } = await server.ssrLoadModule("/src/job/page.tsx");
  const now = new Date().toISOString();
  const queued = job({ id: "t_1", title: "Review it", repository: "owner/repo", pipeline: "review", state: JobState.QUEUED, createdAt: now, updatedAt: now });
  const waiting = run({ id: "run_1", state: RunState.QUEUED });
  const page = waitingForHarnesses => renderToStaticMarkup(React.createElement(JobView, { detail: getJob({ job: queued, runs: [waiting], waitingForHarnesses }) }));
  assert.match(page(["codex"]), /Waiting for a runner with Codex/);
  assert.match(page(["codex"]), /No online runner has Codex, which this job’s agents run, so it cannot start/);
  assert.match(page(undefined), /Waiting for a runner</);
  assert.doesNotMatch(page(undefined), /data-slot="notice"/);

  const labelled = job({ id: "t_1", title: "Review it", repository: "owner/repo", pipeline: "review", state: JobState.QUEUED, createdAt: now, updatedAt: now, runsOn: ["arm64", "macos"] });
  const labelOnly = renderToStaticMarkup(React.createElement(JobView, { detail: getJob({ job: labelled, runs: [waiting], waitingForLabels: ["arm64"] }) }));
  assert.match(labelOnly, /Waiting for a runner with label arm64/);
  assert.match(labelOnly, /No online runner has label arm64, which this job targets, so it cannot start/);
  assert.match(labelOnly, /<dt[^>]*>Runs on<\/dt>.*data-runner-label="true">arm64<\/span>.*data-runner-label="true">macos<\/span>/);
});
