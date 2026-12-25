import { expect, test } from "vitest";
import React from "react";
import { staticHtml } from "@/testing/dom";
import { getJob, job, JobState, run, RunState, StepState } from "@/testing/fixtures";
import { JobView } from "./page";

test("a run that saved its change as a patch offers it from the job page", () => {
  const now = new Date().toISOString();
  const failed = job({ id: "j_1", title: "Use Postgres", repository: "owner/repo", pipeline: "default", state: JobState.FAILED, createdAt: now, updatedAt: now });
  const publish = { id: "run_1", state: RunState.FAILED, startedAt: now, endedAt: now, steps: [{ name: "publish", state: StepState.FAILED }] };
  const page = (hasPatch: boolean) => staticHtml(React.createElement(JobView, { detail: getJob({ job: failed, runs: [run({ ...publish, hasPatch })] }) }));
  expect(page(true)).toMatch(/data-run-patch[^>]*>It couldn’t push its work\. <button[^>]*>See its change<\/button>/);
  expect(page(false), "a run with no patch offers none").not.toMatch(/data-run-patch/);
});
