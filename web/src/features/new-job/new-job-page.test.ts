import { expect, test } from "vitest";
import React, { act } from "react";
import { NewJobPage } from "./new-job-page";
import * as c from "@/testing/fixtures";
import { getJob, historyEntry, HistoryKind, job, JobService, JobState, runner, UserRole, type Runner } from "@/testing/fixtures";
import { connectFailure, mockApi } from "@/testing/api";
import { click, eventually, query, queryAll, render, setValue, visit, deferred, found } from "@/testing/dom";

test("Start one like this opens the form filled from the job, and starts a job of its own", async () => {
  visit("#/new?from=j_old");
  const source = getJob({
    job: job({ id: "j_old", title: "Deploy the release", repository: "owner/api", baseBranch: "release/2", pipeline: "deploy", options: { harness: "codex", model: "gpt-5-codex" }, inputs: { environment: "staging", region: "eu-west-1" }, state: JobState.DONE }),
    history: [historyEntry({ id: 1n, kind: HistoryKind.REQUEST, author: "alice", body: "Deploy the release\n\nRoll it out to staging first." })],
  });
  let fails = false;
  const api = mockApi()
    .on(PipelineService.method.listPipelines, () => ({
      defaultPipeline: "default",
      pipelines: [
        { name: "default", steps: [{ name: "work" }] },
        { name: "deploy", inputs: [{ name: "environment" }, { name: "region", defaultValue: "us-east-1" }], steps: [{ name: "deploy" }] },
      ],
    }))
    .on(SetupService.method.listRepositories, () => ({ repositories: ["owner/repo", "owner/api"] }))
    .on(RunnerService.method.listRunners, () => ({ runners: [] }))
    .on(JobService.method.getJob, () => fails ? connectFailure("not_found", "job not found") : source)
    .on(JobService.method.createJob, () => ({ job: { id: "j_new" }, created: true }));
  await render(React.createElement(NewJobPage, { from: "j_old" }));
  await eventually(() => expect(document.querySelector("#new-job-prompt")).toBeTruthy());

  expect(api.calls(JobService.method.getJob).map(call => call.wire)).toStrictEqual([{ jobId: "j_old" }]);
  expect(query("[data-new-job-from]").textContent).toBe("Filled from j_old");
  expect(query("[data-new-job-from] a").getAttribute("href")).toBe("#/jobs/j_old");
  const value = (id: string) => query<HTMLInputElement>(`#${id}`).value;
  expect(["new-job-repo", "new-job-base-branch", "new-job-pipeline", "new-job-input-environment", "new-job-input-region", "new-job-harness", "new-job-model", "new-job-prompt"].map(value)).toStrictEqual(
    ["owner/api", "release/2", "deploy", "staging", "eu-west-1", "codex", "gpt-5-codex", "Deploy the release\n\nRoll it out to staging first."],
  );
  await click(query('form button[type="submit"]'));
  await eventually(() => expect(api.calls(JobService.method.createJob)).toHaveLength(1));
  const sent = api.calls(JobService.method.createJob)[0].request;
  expect([sent.repository, sent.baseBranch, sent.pipeline, sent.inputs, sent.options?.harness, sent.options?.model, sent.work.value]).toStrictEqual(["owner/api", "release/2", "deploy", { environment: "staging", region: "eu-west-1" }, "codex", "gpt-5-codex", "Deploy the release\n\nRoll it out to staging first."]);
  expect(sent.key, "a request of its own, not the old job's").toMatch(/^ui-/);

  fails = true;
  await render(React.createElement(NewJobPage, { key: "gone", from: "j_gone" }));
  await eventually(() => expect(query("[data-slot=error-banner]").textContent).toMatch(/Couldn’t fill the form from j_gone: job not found/));
  expect(value("new-job-prompt")).toBe("");
  expect(value("new-job-pipeline"), "the form's own default").toBe("default");
});

test("NewJobPage renders declared pipeline inputs, enforces required fields, and sends them as inputs", async () => {
  visit("#/new");
  const api = mockApi()
    .on(PipelineService.method.listPipelines, () => ({
      defaultPipeline: "default",
      pipelines: [
        { name: "default", description: "Default.", steps: [{ name: "work" }] },
        {
          name: "deploy",
          description: "Deploy service.",
          inputs: [
            { name: "environment", description: "Target env" },
            { name: "region", description: "AWS region", defaultValue: "us-east-1" },
          ],
          steps: [{ name: "deploy" }],
        },
      ],
    }))
    .on(SetupService.method.listRepositories, () => ({ repositories: ["owner/repo"] }))
    .on(RunnerService.method.listRunners, () => ({ runners: [] }))
    .on(JobService.method.createJob, () => ({ job: { id: "j_deploy1" }, created: true }));
  const posted = () => api.calls(JobService.method.createJob).map(call => call.request);
  await render(React.createElement(NewJobPage));
  await eventually(() => expect(document.querySelector("#new-job-pipeline")).toBeTruthy());

  expect(query("#new-job-pipeline").getAttribute("aria-describedby")).toMatch(/new-job-pipeline-about/);

  expect(document.querySelector("[data-pipeline-inputs]")).toBe(null);

  await setValue(query("#new-job-pipeline"), "deploy");
  expect(document.querySelector("[data-pipeline-inputs]")).toBeTruthy();
  expect(query("[data-pipeline-inputs] legend").textContent).toBe("Pipeline inputs");
  expect(query<HTMLInputElement>("#new-job-input-region").value).toBe("us-east-1");
  expect(query<HTMLInputElement>("#new-job-input-environment").required).toBe(true);
  expect(query<HTMLInputElement>("#new-job-input-region").required).toBe(false);

  await setValue(query("#new-job-prompt"), "Deploy release");
  const submitBtn = () => query<HTMLButtonElement>('form button[type="submit"]');
  const environment = () => query<HTMLInputElement>("#new-job-input-environment");
  expect(environment().hasAttribute("aria-invalid"), "no error shows before Start job is pressed").toBe(false);

  await click(submitBtn());
  expect(posted().length, "required input environment is still empty").toBe(0);
  expect(environment().getAttribute("aria-invalid")).toBe("true");
  const note = query(`#${environment().getAttribute("aria-describedby")}`);
  expect(note.textContent).toBe("Enter a value for environment");
  expect(note.getAttribute("role")).toBe("alert");
  expect(document.activeElement).toBe(environment());
  expect(document.querySelector('[data-slot="error-banner"]'), "a field error is not a banner").toBe(null);

  await setValue(query("#new-job-input-environment"), "staging");
  expect(environment().hasAttribute("aria-invalid"), "the error clears as the field is filled").toBe(false);

  await click(submitBtn());
  await eventually(() => expect(posted().length).toBe(1));
  expect(posted()[0].pipeline).toBe("deploy");
  expect(posted()[0].repository).toBe("owner/repo");
  expect(posted()[0].inputs).toStrictEqual({ environment: "staging", region: "us-east-1" });
  expect(window.location.hash, "the new job opens").toBe("#/jobs/j_deploy1");
});

test("NewJobPage lets you pick an optional harness and model and clears model when switching harness", async () => {
  visit("#/new");
  const api = mockApi()
    .on(PipelineService.method.listPipelines, () => ({ defaultPipeline: "coding", pipelines: [{ name: "coding", description: "Implement.", steps: [] }] }))
    .on(SetupService.method.listRepositories, () => ({ repositories: ["owner/repo"] }))
    .on(RunnerService.method.listRunners, () => ({
      runners: [
        runner({ name: "r1", lastContact: new Date().toISOString(), online: true, harnesses: ["steps", "claude"] }),
        runner({ name: "stale-codex", lastContact: "2026-01-01T00:00:00Z", harnesses: ["steps", "codex"] }),
      ],
      queue: { waiting: 0 },
    }))
    .on(JobService.method.createJob, () => ({ job: { id: "j_1", state: JobState.QUEUED }, created: true }));
  const submitted = () => api.calls(JobService.method.createJob).map(call => call.wire);
  await render(React.createElement(NewJobPage));

  await eventually(() => expect(document.querySelector("#new-job-harness")).toBeTruthy());
  const harnessOptions = queryAll("#new-job-harness option").map(opt => opt.textContent);
  expect(harnessOptions).toStrictEqual([
    "Pipeline default",
    "Antigravity (no online runner)",
    "Claude Code",
    "Codex (no online runner)",
    "Pi (no online runner)",
  ]);

  const modelInput = () => query<HTMLInputElement>("#new-job-model");
  expect(modelInput().placeholder).toBe("Pipeline / harness default");

  await setValue(query("#new-job-harness"), "claude");
  expect(modelInput().placeholder).toMatch(/sonnet|opus/);
  await setValue(query("#new-job-model"), "opus");
  expect(modelInput().value).toBe("opus");

  await setValue(query("#new-job-harness"), "codex");
  expect(modelInput().value).toBe("");
  expect(modelInput().placeholder).toMatch(/gpt-5-codex/);
  await setValue(query("#new-job-model"), "gpt-5-codex");
  await setValue(query("#new-job-prompt"), "Add tests for harness selection");

  await click(query('form button[type="submit"]'));
  await eventually(() => expect(submitted().length).toBe(1));
  expect({ ...submitted()[0], key: undefined }).toStrictEqual({ key: undefined, repository: "owner/repo", pipeline: "coding", prompt: "Add tests for harness selection", options: { harness: "codex", model: "gpt-5-codex" } });
});

test("NewJobPage still loads when listing the runners fails", async () => {
  visit("#/new");
  mockApi()
    .on(PipelineService.method.listPipelines, () => ({ defaultPipeline: "coding", pipelines: [{ name: "coding", description: "Implement.", steps: [] }] }))
    .on(SetupService.method.listRepositories, () => ({ repositories: ["owner/repo"] }))
    .on(RunnerService.method.listRunners, () => connectFailure("internal", "runners unavailable"));
  await render(React.createElement(NewJobPage));

  await eventually(() => expect(document.querySelector("#new-job-harness")).toBeTruthy());
  const harnessOptions = queryAll("#new-job-harness option").map(opt => opt.textContent);
  expect(harnessOptions).toStrictEqual(["Pipeline default", "Antigravity", "Claude Code", "Codex", "Pi"]);
  expect(document.querySelector('[data-slot="notice"]'), "runners fetch error must not show false 0-runner warning").toBe(null);
});

test("NewJobPage replaces form with role-aware empty state when 0 repos exist, and warns without blocking when 0 runners are online", async () => {
  visit("#/new");
  let repositories: string[] = [];
  let runners: Runner[] = [];
  mockApi()
    .on(PipelineService.method.listPipelines, () => ({ defaultPipeline: "coding", pipelines: [{ name: "coding", description: "Implement.", steps: [] }] }))
    .on(SetupService.method.listRepositories, () => ({ repositories }))
    .on(RunnerService.method.listRunners, () => ({ runners, queue: { waiting: 0 } }));

  await render(React.createElement(NewJobPage, { key: "empty-admin", role: UserRole.ADMIN }));
  await eventually(() => expect(document.querySelector('[data-slot="empty-state"]')).toBeTruthy());
  expect(document.querySelector("form[data-new-job]"), "broken disabled form is replaced when 0 repos exist").toBe(null);
  expect(document.querySelector('[data-slot="empty-state"] a[href="#/settings/projects"]'), "admin sees link to Projects").toBeTruthy();
  expect(document.querySelectorAll('[data-slot="empty-state"] a').length, "the empty state has one action: Projects").toBe(1);
  expect(document.querySelector('[data-slot="notice"]')).toBe(null);

  await render(React.createElement(NewJobPage, { key: "empty-member", role: UserRole.MEMBER }));
  await eventually(() => expect(document.querySelector('[data-slot="empty-state"]')?.textContent || "").toMatch(/Ask an admin/));
  expect(document.querySelector("form[data-new-job]")).toBe(null);
  expect(document.querySelector('a[href="#/settings/projects"]'), "member must not see admin-only Projects link").toBe(null);

  repositories = ["owner/app"];
  runners = [runner({ name: "stale-box", lastContact: "2026-01-01T00:00:00Z", harnesses: ["steps", "claude"] })];
  await render(React.createElement(NewJobPage, { key: "zero-runners", role: UserRole.MEMBER }));
  await eventually(() => expect(document.querySelector("form[data-new-job]")).toBeTruthy());
  const warning = query('[data-slot="notice"][role="status"]');
  expect(warning, "expected non-blocking 0-runner warning banner").toBeTruthy();
  expect(warning.textContent).toMatch(/No runners are online/);
  expect(warning.querySelector('a[href="#/runners"]'), "warning links to #/runners").toBeTruthy();
  const staleHarnessOptions = queryAll("#new-job-harness option").map(opt => opt.textContent);
  expect(staleHarnessOptions, "stale offline runner must not populate onlineHarnesses").toStrictEqual(["Pipeline default", "Antigravity", "Claude Code", "Codex", "Pi"]);
  await setValue(query("#new-job-prompt"), "Queue even while offline");
  expect(query<HTMLButtonElement>('form[data-new-job] button[type="submit"]').disabled, "0-runner warning is non-blocking").toBe(false);

  runners = [runner({ name: "live-box", lastContact: new Date().toISOString(), online: true, harnesses: ["steps", "claude"] })];
  await render(React.createElement(NewJobPage, { key: "online-runner", role: UserRole.MEMBER }));
  await eventually(() => expect(document.querySelector("form[data-new-job]")).toBeTruthy());
  expect(document.querySelector('[data-slot="notice"]'), "online runner hides 0-runner warning").toBe(null);
});

test("NewJobPage disables all sibling inputs with spinner while starting, and retries failed page load", async () => {
  let pipelineCalls = 0;
  const createJob = deferred();
  mockApi()
    .on(c.PipelineService.method.listPipelines, () => {
      pipelineCalls += 1;
      if (pipelineCalls === 1) return connectFailure("internal", "pipelines temporarily unavailable");
      return { defaultPipeline: "ship", pipelines: [{ name: "ship", description: "Ship it", steps: [{ name: "code" }] }] };
    })
    .on(c.SetupService.method.listRepositories, () => ({ repositories: ["owner/repo"] }))
    .on(c.RunnerService.method.listRunners, () => ({ runners: [] }))
    .on(c.JobService.method.createJob, () => createJob.promise);

  visit("#/new");
  await render(React.createElement(NewJobPage));

  await eventually(() => {
    const banner = document.querySelector('[data-slot="error-banner"][role="alert"]');
    expect(banner, "expected an error banner").toBeTruthy();
    expect(banner?.textContent).toMatch(/pipelines temporarily unavailable/);
    expect(banner?.querySelector("button"), "expected Retry button in error banner").toBeTruthy();
  });
  await click(query('[data-slot="error-banner"] button'));
  await eventually(() => expect(document.querySelector("#new-job-prompt")).toBeTruthy());
  expect(document.querySelector('[data-slot="error-banner"]')).toBe(null);

  await setValue(query<HTMLTextAreaElement>("#new-job-prompt"), "Fix the tests");
  const submitBtn = query<HTMLButtonElement>('form[data-new-job] button[type="submit"]');
  await click(submitBtn);

  expect(query<HTMLSelectElement>("#new-job-repo").disabled, "repo select disabled while starting").toBe(true);
  expect(query<HTMLSelectElement>("#new-job-pipeline").disabled, "pipeline select disabled while starting").toBe(true);
  expect(query<HTMLSelectElement>("#new-job-harness").disabled, "harness select disabled while starting").toBe(true);
  expect(query<HTMLInputElement>("#new-job-model").disabled, "model input disabled while starting").toBe(true);
  expect(query<HTMLTextAreaElement>("#new-job-prompt").disabled, "prompt textarea disabled while starting").toBe(true);
  expect(submitBtn.disabled).toBe(true);
  expect(submitBtn.textContent).toMatch(/Starting/);
  expect(submitBtn.querySelector(".lucide-loader-circle"), "expected the running LoaderCircle on submit button").toBeTruthy();

  createJob.resolve(connectFailure("internal", "runner queue full"));
  await eventually(() => expect(query<HTMLTextAreaElement>("#new-job-prompt").disabled).toBe(false));
  expect(query<HTMLSelectElement>("#new-job-repo").disabled).toBe(false);
  expect(query<HTMLSelectElement>("#new-job-pipeline").disabled).toBe(false);
  expect(document.querySelector('[role="alert"]')?.textContent || "").toMatch(/runner queue full/);
});

const { PipelineService, RunnerService, SetupService } = c;

test("New job holds the place of its form on a cold load", async () => {
  const pipelines = deferred<c.ListPipelinesResponse>();
  mockApi()
    .on(PipelineService.method.listPipelines, () => pipelines.promise)
    .on(SetupService.method.listRepositories, () => c.listRepositories(["owner/repo"]))
    .on(RunnerService.method.listRunners, () => ({ runners: [] }));

  await render(React.createElement(NewJobPage));
  expect(document.querySelector("[data-new-job-skeleton][role='status'][aria-busy='true']")).toBeTruthy();
  expect(document.querySelector("[data-new-job-skeleton] [data-prompt-skeleton]"), "the skeleton holds the prompt's place").toBeTruthy();
  expect(query("h1").textContent, "the title shows while the form loads").toBe("New job");
  expect(document.querySelector("p.page-note[role='status']")).toBe(null);

  await act(async () => pipelines.resolve(c.listPipelines({ defaultPipeline: "ship", pipelines: [c.pipelineSpec({ name: "ship", steps: [{ name: "work" }] })] })));
  await eventually(() => expect(document.querySelector("#new-job-prompt")).toBeTruthy());
  expect(document.querySelector("[data-new-job-skeleton]")).toBe(null);
});
