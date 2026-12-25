import { expect, test } from "vitest";
import React from "react";
import { staticHtml } from "@/testing/dom";
import { getJob, Isolation, job, JobState, queueWait, run, runner, RunState } from "@/testing/fixtures";
import { JobView } from "./page";

test("a queued job names the harness, label or isolation no online runner has", () => {
  const now = new Date().toISOString();
  const queued = job({ id: "j_1", title: "Review it", repository: "owner/repo", pipeline: "review", state: JobState.QUEUED, createdAt: now, updatedAt: now, runsOn: ["arm64", "macos"] });
  const waiting = run({ id: "run_1", state: RunState.QUEUED });
  const page = (lacks: { harnesses?: string[]; labels?: string[]; isolation?: Isolation }) => staticHtml(React.createElement(JobView, { detail: getJob({ job: queued, runs: [waiting], wait: queueWait({ case: "runnerLacks", value: lacks }) }) }));

  const codex = page({ harnesses: ["codex"] });
  expect(codex).toMatch(/data-run-status[^>]*>.*Waiting for a runner with Codex</);
  expect(codex).toMatch(/data-wait-reason="runnerLacks".*No online runner has Codex<\/p><p[^>]*>Install it on a runner and restart the runner</);
  expect(page({ labels: ["arm64"] })).toMatch(/No online runner has label arm64<\/p><p[^>]*>Add it to a runner in runner\.yaml and restart the runner</);
  expect(page({ isolation: Isolation.GVISOR })).toMatch(/No online runner gives at least gVisor isolation<\/p><p[^>]*>Connect a runner that gives it, or lower the pipeline’s isolation</);
  expect(page({ harnesses: ["codex"], isolation: Isolation.GVISOR })).toMatch(/No online runner has Codex and at least gVisor isolation<\/p><p[^>]*>Configure a runner with them and restart the runner</);
  expect(codex, "the panel says it, and no notice says it again").not.toMatch(/data-slot="notice"/);
  expect(codex, "its labels are among its facts").toMatch(/<dt[^>]*>Runs on<\/dt>/);
});
