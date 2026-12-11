import { expect, test } from "vitest";
import React from "react";
import { canStart, createJobRequest, fieldErrors, formStart, harnessOptionLabel, hasOnlineRunner, initialInputValues, initialPipeline, keyFor, modelPlaceholder, newJobKey, pipelineInputs, supportedHarnesses, titleOf } from "@/new-job";
import { NewJobPage } from "@/new-job/new-job-page";
import { getJob, historyEntry, HistoryKind, job, JobService, JobState, PipelineService, pipelineSpec, runner, RunnerService, SetupService, UserRole, type Runner } from "./test-fixtures";
import { connectFailure, mockApi } from "./test-api";
import { click, eventually, query, queryAll, render, setValue, visit } from "./test-dom";

test("a new job is a CreateJob request with a key of its own", () => {
  expect(newJobKey(() => "abc")).toBe("ui-abc");
  expect(newJobKey()).not.toBe(newJobKey());
  expect(newJobKey()).toMatch(/^ui-[0-9a-f]{32}$/);
  const expected = (fields = {}) => ({
    key: "ui-1", repository: "owner/repo", pipeline: "coding", baseBranch: "", inputs: {}, harness: "", model: "", work: { case: "prompt", value: "Fix it" }, ...fields,
  });
  expect(createJobRequest({ key: "ui-1", pipeline: "coding", repo: "owner/repo", prompt: "  Fix it \n" }), "the repository is its own field, not an input called repo").toStrictEqual(expected());
  expect(createJobRequest({ key: "ui-1", pipeline: "coding", repo: "owner/repo", prompt: "Fix it", harness: "  ", model: "  " })).toStrictEqual(expected());
  expect(createJobRequest({ key: "ui-1", pipeline: "coding", repo: "owner/repo", prompt: "Fix it", harness: " codex ", model: " gpt-5-codex " })).toStrictEqual(expected({ harness: "codex", model: "gpt-5-codex" }));
  expect(createJobRequest({ key: "ui-1", pipeline: "coding", repo: "owner/repo", prompt: "Fix it", harness: "claude", model: "" })).toStrictEqual(expected({ harness: "claude" }));
  expect(createJobRequest({ key: "ui-1", pipeline: "coding", repo: "owner/repo", prompt: "Fix it", harness: "", model: "opus" })).toStrictEqual(expected({ model: "opus" }));
  expect(createJobRequest({ key: "ui-1", pipeline: "coding", repo: "owner/repo", baseBranch: "  release/1.2  ", prompt: "Fix it" })).toStrictEqual(expected({ baseBranch: "release/1.2" }));
  expect(createJobRequest({ key: "ui-1", pipeline: "coding", repo: "owner/repo", baseBranch: "   ", prompt: "Fix it" })).toStrictEqual(expected());
  expect(createJobRequest({ key: "ui-1", pipeline: "coding", repo: "owner/repo", prompt: "Fix it", inputs: { repo: "other/repo", issue: "ENG-4" } }).inputs, "an input called repo never reaches the API, which refuses it").toStrictEqual({ issue: "ENG-4" });
});

test("a job needs a pipeline, a repository and a prompt", () => {
  expect(canStart({ pipeline: "coding", repo: "owner/repo", prompt: "Fix it" })).toBe(true);
  for (const missing of [{ pipeline: "" }, { repo: "" }, { prompt: "   \n" }]) {
    expect(canStart({ pipeline: "coding", repo: "owner/repo", prompt: "Fix it", ...missing })).toBe(false);
  }
});

test("the default pipeline is chosen first when it exists", () => {
  const pipelines = [{ name: "coding" }, { name: "spec" }];
  expect(initialPipeline(pipelines, "spec")).toBe("spec");
  expect(initialPipeline(pipelines, "ghost")).toBe("coding");
  expect(initialPipeline([], "coding")).toBe("");
});

test("the title is the prompt's first line, cut like the server cuts it", () => {
  expect(titleOf("\n  Fix the toasts  \nMore detail")).toBe("Fix the toasts");
  expect(titleOf("x".repeat(80))).toBe("x".repeat(80));
  expect(titleOf("é".repeat(90))).toBe(`${"é".repeat(79)}…`);
  expect(titleOf("")).toBe("");
});

test("a retry of the same fields keeps its key and an edit gets a new one", () => {
  let count = 0;
  const make = () => `ui-${++count}`;
  const first = keyFor(null, { repo: "owner/repo", prompt: "Fix it" }, make);
  expect(first.key).toBe("ui-1");
  expect(keyFor(first, { repo: "owner/repo", prompt: "Fix it" }, make)).toBe(first);
  expect(keyFor(first, { repo: "owner/repo", prompt: "Fix it", harness: "", model: "  " }, make)).toBe(first);
  expect(keyFor(first, { repo: "owner/repo", prompt: "Fix it better" }, make).key).toBe("ui-2");
  const withHarness = keyFor(first, { repo: "owner/repo", prompt: "Fix it", harness: "codex" }, make);
  expect(withHarness.key).toBe("ui-3");
  expect(keyFor(withHarness, { repo: "owner/repo", prompt: "Fix it", harness: " codex ", model: "" }, make)).toBe(withHarness);
  const withModel = keyFor(withHarness, { repo: "owner/repo", prompt: "Fix it", harness: "codex", model: "gpt-5-codex" }, make);
  expect(withModel.key).toBe("ui-4");
  const withBase = keyFor(withModel, { repo: "owner/repo", prompt: "Fix it", harness: "codex", model: "gpt-5-codex", baseBranch: "develop" }, make);
  expect(withBase.key).toBe("ui-5");
  expect(keyFor(withBase, { repo: "owner/repo", prompt: "Fix it", harness: "codex", model: "gpt-5-codex", baseBranch: " develop " }, make)).toBe(withBase);
});

test("pipelineInputs, initialInputValues, canStart and createJobRequest handle declared pipeline inputs", () => {
  // The API lists a pipeline's inputs by name, and a default of "" is a default.
  const deploy = pipelineSpec({
    name: "deploy",
    inputs: [
      { name: "environment", description: "Target environment" },
      { name: "notes", description: "Optional notes", defaultValue: "" },
      { name: "region", description: "AWS region", defaultValue: "us-east-1" },
    ],
  });
  const declared = pipelineInputs(deploy);
  expect(declared).toStrictEqual([
    { name: "environment", description: "Target environment", default: undefined, required: true },
    { name: "notes", description: "Optional notes", default: "", required: false },
    { name: "region", description: "AWS region", default: "us-east-1", required: false },
  ]);
  expect(initialInputValues(deploy)).toStrictEqual({ environment: "", notes: "", region: "us-east-1" });
  expect(canStart({ pipeline: "deploy", repo: "owner/repo", prompt: "Deploy", inputs: { environment: "", region: "us-east-1" }, pipelineInputs: declared })).toBe(false);
  expect(canStart({ pipeline: "deploy", repo: "owner/repo", prompt: "Deploy", inputs: { environment: "staging", region: "us-east-1" }, pipelineInputs: declared })).toBe(true);
  expect(createJobRequest({ key: "ui-1", pipeline: "deploy", repo: "owner/repo", prompt: "Deploy", inputs: { environment: "staging", notes: "", region: "eu-west-1" }, pipelineInputs: declared })).toStrictEqual({ key: "ui-1", repository: "owner/repo", pipeline: "deploy", baseBranch: "", inputs: { environment: "staging", notes: "", region: "eu-west-1" }, harness: "", model: "", work: { case: "prompt", value: "Deploy" } });
});

test("fieldErrors names each field a job cannot start without, in the form's order", () => {
  const declared = pipelineInputs(pipelineSpec({ inputs: [{ name: "cluster", description: "" }, { name: "environment", description: "" }, { name: "region", description: "", defaultValue: "us-east-1" }] }));
  expect(fieldErrors({ prompt: "  ", inputs: { environment: " ", region: "" }, pipelineInputs: declared })).toStrictEqual({
    "input:cluster": "Enter a value for cluster",
    "input:environment": "Enter a value for environment",
    prompt: "Say what the agent should do",
  });
  expect(Object.keys(fieldErrors({ prompt: "", pipelineInputs: declared })), "inputs come before the prompt, as on the form").toStrictEqual(["input:cluster", "input:environment", "prompt"]);
  expect(fieldErrors({ prompt: "Deploy", inputs: { cluster: "a", environment: "b" }, pipelineInputs: declared }), "an input with a default is optional").toStrictEqual({});
  expect(fieldErrors({ prompt: "Fix it" })).toStrictEqual({});
});

test("harness labels show online status and model placeholders match the selected harness", () => {
  expect(supportedHarnesses).toStrictEqual(["agy", "claude", "codex", "pi"]);
  expect(harnessOptionLabel("claude", new Set())).toBe("Claude Code");
  expect(harnessOptionLabel("claude", new Set(["claude"]))).toBe("Claude Code");
  expect(harnessOptionLabel("codex", new Set(["claude"]))).toBe("Codex (no online runner)");

  expect(modelPlaceholder("")).toBe("Pipeline / harness default");
  expect(modelPlaceholder("claude")).toMatch(/sonnet|opus/);
  expect(modelPlaceholder("codex")).toMatch(/gpt-5-codex/);
  expect(modelPlaceholder("agy")).toMatch(/gemini/);
  expect(modelPlaceholder("pi")).toMatch(/Harness default/);

  const now = Date.parse("2026-11-29T12:00:00Z");
  expect(hasOnlineRunner([], now)).toBe(false);
  expect(hasOnlineRunner([runner({ name: "stale", lastContact: "2026-11-29T11:58:00Z" })], now)).toBe(false);
  expect(hasOnlineRunner([runner({ name: "fresh", lastContact: "2026-11-29T11:59:30Z" })], now)).toBe(true);
});

test("Start one like this opens the form filled from the job, and starts a job of its own", async () => {
  visit("#/new?from=j_old");
  const source = getJob({
    job: job({ id: "j_old", title: "Deploy the release", repository: "owner/api", baseBranch: "release/2", pipeline: "deploy", harness: "codex", model: "gpt-5-codex", inputs: { environment: "staging", region: "eu-west-1" }, state: JobState.DONE }),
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
  expect([sent.repository, sent.baseBranch, sent.pipeline, sent.inputs, sent.harness, sent.model, sent.work.value]).toStrictEqual(["owner/api", "release/2", "deploy", { environment: "staging", region: "eu-west-1" }, "codex", "gpt-5-codex", "Deploy the release\n\nRoll it out to staging first."]);
  expect(sent.key, "a request of its own, not the old job's").toMatch(/^ui-/);

  // A job that cannot be read leaves the form empty, and says so.
  fails = true;
  await render(React.createElement(NewJobPage, { key: "gone", from: "j_gone" }));
  await eventually(() => expect(query("[data-slot=error-banner]").textContent).toMatch(/Couldn’t fill the form from j_gone: job not found/));
  expect(value("new-job-prompt")).toBe("");
  expect(value("new-job-pipeline"), "the form's own default").toBe("default");
});

test("a draft keeps only what the form still offers", () => {
  const options = { pipelines: [{ name: "default", inputs: [] }], defaultPipeline: "default", repositories: ["owner/repo"] };
  const draft = { repo: "owner/gone", baseBranch: "", pipeline: "removed", inputs: { x: "1" }, harness: "old-harness", model: "m", prompt: "Do it" };
  expect(formStart(options, draft)).toStrictEqual({ repo: "owner/repo", baseBranch: "", pipeline: "default", inputs: {}, harness: "", model: "m", prompt: "Do it" });
  expect(formStart(options).prompt).toBe("");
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

  // The pipeline select announces what the chosen pipeline runs.
  expect(query("#new-job-pipeline").getAttribute("aria-describedby")).toMatch(/new-job-pipeline-about/);

  // Default pipeline declares no inputs.
  expect(document.querySelector("[data-pipeline-inputs]")).toBe(null);

  // Switch to deploy pipeline: inputs render with default pre-filled and required marked.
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

  // Start job with the required input empty: the error is on that field, focus goes to it, nothing is posted.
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
        runner({ name: "r1", lastContact: new Date().toISOString(), harnesses: ["steps", "claude"] }),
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

  // Switching harness clears model and updates placeholder.
  await setValue(query("#new-job-harness"), "codex");
  expect(modelInput().value).toBe("");
  expect(modelInput().placeholder).toMatch(/gpt-5-codex/);
  await setValue(query("#new-job-model"), "gpt-5-codex");
  await setValue(query("#new-job-prompt"), "Add tests for harness selection");

  await click(query('form button[type="submit"]'));
  await eventually(() => expect(submitted().length).toBe(1));
  expect({ ...submitted()[0], key: undefined }).toStrictEqual({ key: undefined, repository: "owner/repo", pipeline: "coding", prompt: "Add tests for harness selection", harness: "codex", model: "gpt-5-codex" });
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

  // 1. 0 repositories + admin: replaces form with empty state linking to #/settings/projects.
  await render(React.createElement(NewJobPage, { key: "empty-admin", role: UserRole.ADMIN }));
  await eventually(() => expect(document.querySelector('[data-slot="empty-state"]')).toBeTruthy());
  expect(document.querySelector("form[data-new-job]"), "broken disabled form is replaced when 0 repos exist").toBe(null);
  expect(document.querySelector('[data-slot="empty-state"] a[href="#/settings/projects"]'), "admin sees link to Projects").toBeTruthy();
  expect(document.querySelectorAll('[data-slot="empty-state"] a').length, "the empty state has one action: Projects").toBe(1);
  expect(document.querySelector('[data-slot="notice"]')).toBe(null);

  // 2. 0 repositories + member: replaces form with member guidance and NO #/settings/projects dead-end link.
  await render(React.createElement(NewJobPage, { key: "empty-member", role: UserRole.MEMBER }));
  await eventually(() => expect(document.querySelector('[data-slot="empty-state"]')?.textContent || "").toMatch(/Ask an admin/));
  expect(document.querySelector("form[data-new-job]")).toBe(null);
  expect(document.querySelector('a[href="#/settings/projects"]'), "member must not see admin-only Projects link").toBe(null);

  // 3. >=1 repository + 0 online runners (offline runner only): shows non-blocking warning linking to #/runners while keeping form usable.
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

  // 4. >=1 repository + online runner: hides 0-runner warning.
  runners = [runner({ name: "live-box", lastContact: new Date().toISOString(), harnesses: ["steps", "claude"] })];
  await render(React.createElement(NewJobPage, { key: "online-runner", role: UserRole.MEMBER }));
  await eventually(() => expect(document.querySelector("form[data-new-job]")).toBeTruthy());
  expect(document.querySelector('[data-slot="notice"]'), "online runner hides 0-runner warning").toBe(null);
});
