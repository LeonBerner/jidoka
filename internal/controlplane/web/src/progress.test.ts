import { expect, test } from "vitest";
import React from "react";
import { staticHtml } from "./test-dom";
import { getJob, Isolation, job, JobListView, JobService, JobState, pipelineStep, run, runner, runnerJob, RunState, StepState } from "./test-fixtures";
import { JobsPage } from "@/jobs/jobs-page";
import { JobView } from "@/job/page";

// The jobs list and the job page are rendered as HTML, as the browser first gets them.
test("a running job shows the step it is on, how long it has run and what its agent is doing", () => {
  const minutesAgo = (minutes: number) => new Date(Date.now() - minutes * 60000).toISOString();
  const running = job({ id: "j_1", title: "Center the toasts", repository: "owner/repo", pipeline: "default", state: JobState.RUNNING, createdAt: minutesAgo(9), updatedAt: minutesAgo(1) });
  const detail = getJob({ job: running, steps: ["checkout", "work", "publish"].map(name => pipelineStep({ name })), runs: [run({ id: "run_1", state: RunState.RUNNING, runner: "runner-1" })] });
  const progress = runnerJob({ runId: "run_1", jobId: "j_1", startedAt: minutesAgo(9), step: "work", stepStartedAt: minutesAgo(7), action: "Run go test ./..." });
  const jobs = (on: typeof progress) => staticHtml(React.createElement(JobsPage, { runners: [runner({ name: "runner-1", jobs: [on] })] }), answered => {
    answered(JobService.method.listJobs, { jobs: [running], total: 1 }, { view: JobListView.BOARD, doneLimit: 50 });
    answered(JobService.method.getJob, detail, { jobId: "j_1" });
  });

  const live = jobs(progress);
  expect(live).toMatch(/<li data-step="work" data-state="running"[^>]*>.*?<span[^>]*>7m \ds<\/span><\/li>/);
  expect(live).toMatch(/data-preview-now="true"[^>]*><code[^>]*>work<\/code><span[^>]*title="Run go test \.\/\.\.\.">Run go test \.\/\.\.\.<\/span>/);
  expect(live, "its row lights its steps").toMatch(/data-job-lamps="true" role="img" aria-label="Steps: checkout passed, work running, publish pending"/);
  expect(live, "its state icon is the one thing that moves").toMatch(/<li data-job-row="j_1" data-state="running"[^>]*><svg[^>]*animate-spin-running/);

  const quiet = jobs({ ...progress, step: "", action: "" });
  expect(quiet, "a job with no progress yet shows none").not.toMatch(/data-preview-now/);
});

test("a run that saved its change as a patch offers it from the job page", () => {
  const now = new Date().toISOString();
  const failed = job({ id: "j_1", title: "Use Postgres", repository: "owner/repo", pipeline: "default", state: JobState.FAILED, createdAt: now, updatedAt: now });
  const publish = { id: "run_1", state: RunState.FAILED, startedAt: now, endedAt: now, steps: [{ name: "publish", state: StepState.FAILED }] };
  const page = (hasPatch: boolean) => staticHtml(React.createElement(JobView, { detail: getJob({ job: failed, runs: [run({ ...publish, hasPatch })] }) }));
  expect(page(true)).toMatch(/data-run-patch[^>]*>It couldn’t push its work\. <button[^>]*>See its change<\/button>/);
  expect(page(false), "a run with no patch offers none").not.toMatch(/data-run-patch/);
});

test("a queued job names the harness no online runner has", () => {
  const now = new Date().toISOString();
  const queued = job({ id: "j_1", title: "Review it", repository: "owner/repo", pipeline: "review", state: JobState.QUEUED, createdAt: now, updatedAt: now });
  const waiting = run({ id: "run_1", state: RunState.QUEUED });
  const page = (waitingForHarnesses?: string[]) => staticHtml(React.createElement(JobView, { detail: getJob({ job: queued, runs: [waiting], waitingForHarnesses }) }));
  expect(page(["codex"])).toMatch(/Waiting for a runner with Codex/);
  expect(page(["codex"])).toMatch(/No online runner has Codex, which this job’s agents run, so it cannot start/);
  expect(page(undefined)).toMatch(/Waiting for a runner</);
  expect(page(undefined)).not.toMatch(/data-slot="notice"/);

  const labelled = job({ id: "j_1", title: "Review it", repository: "owner/repo", pipeline: "review", state: JobState.QUEUED, createdAt: now, updatedAt: now, runsOn: ["arm64", "macos"] });
  const labelOnly = staticHtml(React.createElement(JobView, { detail: getJob({ job: labelled, runs: [waiting], waitingForLabels: ["arm64"] }) }));
  expect(labelOnly).toMatch(/Waiting for a runner with label arm64/);
  expect(labelOnly).toMatch(/No online runner has label arm64, which this job targets, so it cannot start/);
  expect(labelOnly).toMatch(/data-queued.*It needs a runner labelled <span[^>]*data-runner-label="true">arm64<\/span><span[^>]*data-runner-label="true">macos<\/span>/);
  expect(labelOnly, "while it waits, its labels are where it says what it waits for").not.toMatch(/<dt[^>]*>Runs on<\/dt>/);

  const sealed = staticHtml(React.createElement(JobView, { detail: getJob({ job: queued, runs: [waiting], waitingForIsolation: Isolation.GVISOR }) }));
  expect(sealed).toMatch(/Waiting for a runner with at least gVisor isolation/);
  expect(sealed).toMatch(/No online runner gives at least gVisor isolation, which this job’s pipeline needs, so it cannot start/);
  const everything = staticHtml(React.createElement(JobView, { detail: getJob({ job: queued, runs: [waiting], waitingForHarnesses: ["codex"], waitingForIsolation: Isolation.GVISOR }) }));
  expect(everything).toMatch(/No online runner has Codex and at least gVisor isolation, which this job requires, so it cannot start/);
});
