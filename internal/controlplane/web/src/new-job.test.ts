import { expect, test } from "vitest";
import React, { act } from "react";
import { JSDOM } from "jsdom";
import { connectFailure, connectReply, connectRequest, isJobsCall, isListRunners, isPipelinesCall, isSetupCall, pipelineSpec, runner, UserRole } from "./test-fixtures";


import { canStart, createJobRequest, fieldErrors, harnessOptionLabel, hasOnlineRunner, initialInputValues, initialPipeline, keyFor, modelPlaceholder, newJobKey, pipelineInputs, supportedHarnesses, titleOf } from "@/new-job";
import { query, queryAll } from "./test-dom";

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
  expect(createJobRequest({ key: "ui-1", pipeline: "coding", repo: "owner/repo", prompt: "Fix it", inputs: { repo: "other/repo", ticket: "ENG-4" } }).inputs, "an input called repo never reaches the API, which refuses it").toStrictEqual({ ticket: "ENG-4" });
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

function setupDOM() {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/new" });
  const previous = new Map<string, PropertyDescriptor | undefined>();
  for (const name of ["window", "document", "navigator", "HTMLElement", "MouseEvent", "KeyboardEvent", "Event", "localStorage", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }
  Reflect.set(globalThis, "IS_REACT_ACT_ENVIRONMENT", true);
  return {
    dom,
    cleanup() {
      dom.window.close();
      for (const [name, descriptor] of previous) {
        if (descriptor) Object.defineProperty(globalThis, name, descriptor);
        else Reflect.deleteProperty(globalThis, name);
      }
    },
  };
}

test("NewJobPage renders declared pipeline inputs, enforces required fields, and sends them as inputs", { timeout: 30000 }, async context => {
  const { dom, cleanup } = setupDOM();
  const posted: { pipeline?: string; repository?: string; inputs?: Record<string, string> }[] = [];
  globalThis.fetch = async (url, options = {}) => {
    if (isPipelinesCall(url, "ListPipelines")) {
      return connectReply({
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
      });
    }
    if (isSetupCall(url, "ListRepositories")) return connectReply({ repositories: ["owner/repo"] });
    if (isListRunners(url)) return connectReply({ runners: [] });
    if (isJobsCall(url, "CreateJob") && options.method === "POST") {
      posted.push(connectRequest<(typeof posted)[number]>(url, options));
      return connectReply({ job: { id: "t_deploy1" }, created: true });
    }
    throw new Error(`unexpected ${url}`);
  };
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(query("#root"));
  context.onTestFinished(async () => {
    await act(async () => root.unmount());
    cleanup();
  });
  const { NewJobPage } = await (await import("@/new-job/new-job-page"));
  await act(async () => root.render(React.createElement(NewJobPage, { onSignedOut() {} })));
  await eventually(() => expect(document.querySelector("#new-job-pipeline")).toBeTruthy());

  // The pipeline select announces what the chosen pipeline runs.
  expect(query("#new-job-pipeline").getAttribute("aria-describedby")).toMatch(/new-job-pipeline-about/);

  // Default pipeline declares no inputs.
  expect(document.querySelector("[data-pipeline-inputs]")).toBe(null);

  // Switch to deploy pipeline: inputs render with default pre-filled and required marked.
  await choose("#new-job-pipeline", "deploy");
  expect(document.querySelector("[data-pipeline-inputs]")).toBeTruthy();
  expect(query("[data-pipeline-inputs] legend").textContent).toBe("Pipeline inputs");
  expect(query<HTMLInputElement>("#new-job-input-region").value).toBe("us-east-1");
  expect(query<HTMLInputElement>("#new-job-input-environment").required).toBe(true);
  expect(query<HTMLInputElement>("#new-job-input-region").required).toBe(false);

  await type("#new-job-prompt", "Deploy release");
  const submitBtn = () => query<HTMLButtonElement>('form button[type="submit"]');
  const environment = () => query<HTMLInputElement>("#new-job-input-environment");
  expect(environment().hasAttribute("aria-invalid"), "no error shows before Start job is pressed").toBe(false);

  // Start job with the required input empty: the error is on that field, focus goes to it, nothing is posted.
  await act(async () => submitBtn().dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
  expect(posted.length, "required input environment is still empty").toBe(0);
  expect(environment().getAttribute("aria-invalid")).toBe("true");
  const note = query(`#${environment().getAttribute("aria-describedby")}`);
  expect(note.textContent).toBe("Enter a value for environment");
  expect(note.getAttribute("role")).toBe("alert");
  expect(document.activeElement).toBe(environment());
  expect(document.querySelector('[data-slot="error-banner"]'), "a field error is not a banner").toBe(null);

  await type("#new-job-input-environment", "staging");
  expect(environment().hasAttribute("aria-invalid"), "the error clears as the field is filled").toBe(false);

  await act(async () => submitBtn().dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
  await eventually(() => expect(posted.length).toBe(1));
  expect(posted[0].pipeline).toBe("deploy");
  expect(posted[0].repository).toBe("owner/repo");
  expect(posted[0].inputs).toStrictEqual({ environment: "staging", region: "us-east-1" });
  expect(window.location.hash, "the new job opens").toBe("#/jobs/t_deploy1");
});

test("NewJobPage lets you pick an optional harness and model and clears model when switching harness", { timeout: 30000 }, async context => {
  const { cleanup } = setupDOM();
  const submitted: { key?: string; repository?: string; pipeline?: string; prompt?: string; harness?: string; model?: string }[] = [];
  const reply = (status: number, body: unknown) => ({ ok: status < 400, status, json: async () => body });
  globalThis.fetch = async (url, options = {}) => {
    if (isPipelinesCall(url, "ListPipelines")) return connectReply({ defaultPipeline: "coding", pipelines: [{ name: "coding", description: "Implement.", steps: [] }] });
    if (isSetupCall(url, "ListRepositories")) return connectReply({ repositories: ["owner/repo"] });
    if (isListRunners(url)) return connectReply({
      runners: [
        { name: "r1", lastContact: new Date().toISOString(), harnesses: ["steps", "claude"] },
        { name: "stale-codex", lastContact: "2026-01-01T00:00:00Z", harnesses: ["steps", "codex"] },
      ],
      queue: { waiting: 0 },
    });
    if (isJobsCall(url, "CreateJob") && options.method === "POST") {
      submitted.push(connectRequest<(typeof submitted)[number]>(url, options));
      return connectReply({ job: { id: "t_1", state: "JOB_STATE_QUEUED" }, created: true });
    }
    throw new Error(`unexpected ${url}`);
  };
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(query("#root"));
  context.onTestFinished(async () => {
    await act(async () => root.unmount());
    cleanup();
  });
  const { NewJobPage } = await (await import("@/new-job/new-job-page"));
  await act(async () => root.render(React.createElement(NewJobPage, { onSignedOut: () => {} })));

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

  await choose("#new-job-harness", "claude");
  expect(modelInput().placeholder).toMatch(/sonnet|opus/);
  await type("#new-job-model", "opus");
  expect(modelInput().value).toBe("opus");

  // Switching harness clears model and updates placeholder.
  await choose("#new-job-harness", "codex");
  expect(modelInput().value).toBe("");
  expect(modelInput().placeholder).toMatch(/gpt-5-codex/);
  await type("#new-job-model", "gpt-5-codex");
  await type("#new-job-prompt", "Add tests for harness selection");

  await act(async () => query('form button[type="submit"]').click());
  await eventually(() => expect(submitted.length).toBe(1));
  expect({ ...submitted[0], key: undefined }).toStrictEqual({ key: undefined, repository: "owner/repo", pipeline: "coding", prompt: "Add tests for harness selection", harness: "codex", model: "gpt-5-codex" });
});

test("NewJobPage still loads when listing the runners fails", { timeout: 30000 }, async context => {
  const { cleanup } = setupDOM();
  const reply = (status: number, body: unknown) => ({ ok: status < 400, status, json: async () => body });
  globalThis.fetch = async url => {
    if (isPipelinesCall(url, "ListPipelines")) return connectReply({ defaultPipeline: "coding", pipelines: [{ name: "coding", description: "Implement.", steps: [] }] });
    if (isSetupCall(url, "ListRepositories")) return connectReply({ repositories: ["owner/repo"] });
    if (isListRunners(url)) return connectFailure("internal", "runners unavailable");
    throw new Error(`unexpected ${url}`);
  };
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(query("#root"));
  context.onTestFinished(async () => {
    await act(async () => root.unmount());
    cleanup();
  });
  const { NewJobPage } = await (await import("@/new-job/new-job-page"));
  await act(async () => root.render(React.createElement(NewJobPage, { onSignedOut: () => {} })));

  await eventually(() => expect(document.querySelector("#new-job-harness")).toBeTruthy());
  const harnessOptions = queryAll("#new-job-harness option").map(opt => opt.textContent);
  expect(harnessOptions).toStrictEqual(["Pipeline default", "Antigravity", "Claude Code", "Codex", "Pi"]);
  expect(document.querySelector('[data-slot="notice"]'), "runners fetch error must not show false 0-runner warning").toBe(null);
});

test("NewJobPage replaces form with role-aware empty state when 0 repos exist, and warns without blocking when 0 runners are online", { timeout: 30000 }, async context => {
  const { cleanup } = setupDOM();
  const reply = (status: number, body: unknown) => ({ ok: status < 400, status, json: async () => body });
  let repositories: string[] = [];
  let runners: { name: string; lastContact: string; harnesses: string[] }[] = [];
  globalThis.fetch = async url => {
    if (isPipelinesCall(url, "ListPipelines")) return connectReply({ defaultPipeline: "coding", pipelines: [{ name: "coding", description: "Implement.", steps: [] }] });
    if (isSetupCall(url, "ListRepositories")) return connectReply({ repositories });
    if (isListRunners(url)) return connectReply({ runners, queue: { waiting: 0 } });
    throw new Error(`unexpected ${url}`);
  };
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(query("#root"));
  context.onTestFinished(async () => {
    await act(async () => root.unmount());
    cleanup();
  });
  const { NewJobPage } = await (await import("@/new-job/new-job-page"));

  // 1. 0 repositories + admin: replaces form with empty state linking to #/settings/projects.
  await act(async () => root.render(React.createElement(NewJobPage, { key: "empty-admin", role: UserRole.ADMIN, onSignedOut: () => {} })));
  await eventually(() => expect(document.querySelector('[data-slot="empty-state"]')).toBeTruthy());
  expect(document.querySelector("form[data-new-job]"), "broken disabled form is replaced when 0 repos exist").toBe(null);
  expect(document.querySelector('[data-slot="empty-state"] a[href="#/settings/projects"]'), "admin sees link to Projects").toBeTruthy();
  expect(document.querySelectorAll('[data-slot="empty-state"] a').length, "the empty state has one action: Projects").toBe(1);
  expect(document.querySelector('[data-slot="notice"]')).toBe(null);

  // 2. 0 repositories + member: replaces form with member guidance and NO #/settings/projects dead-end link.
  await act(async () => root.render(React.createElement(NewJobPage, { key: "empty-member", role: UserRole.MEMBER, onSignedOut: () => {} })));
  await eventually(() => expect(document.querySelector('[data-slot="empty-state"]')?.textContent || "").toMatch(/Ask an admin/));
  expect(document.querySelector("form[data-new-job]")).toBe(null);
  expect(document.querySelector('a[href="#/settings/projects"]'), "member must not see admin-only Projects link").toBe(null);

  // 3. >=1 repository + 0 online runners (offline runner only): shows non-blocking warning linking to #/runners while keeping form usable.
  repositories = ["owner/app"];
  runners = [{ name: "stale-box", lastContact: "2026-01-01T00:00:00Z", harnesses: ["steps", "claude"] }];
  await act(async () => root.render(React.createElement(NewJobPage, { key: "zero-runners", role: UserRole.MEMBER, onSignedOut: () => {} })));
  await eventually(() => expect(document.querySelector("form[data-new-job]")).toBeTruthy());
  const warning = query('[data-slot="notice"][role="status"]');
  expect(warning, "expected non-blocking 0-runner warning banner").toBeTruthy();
  expect(warning.textContent).toMatch(/No runners are online/);
  expect(warning.querySelector('a[href="#/runners"]'), "warning links to #/runners").toBeTruthy();
  const staleHarnessOptions = queryAll("#new-job-harness option").map(opt => opt.textContent);
  expect(staleHarnessOptions, "stale offline runner must not populate onlineHarnesses").toStrictEqual(["Pipeline default", "Antigravity", "Claude Code", "Codex", "Pi"]);
  await type("#new-job-prompt", "Queue even while offline");
  expect(query<HTMLButtonElement>('form[data-new-job] button[type="submit"]').disabled, "0-runner warning is non-blocking").toBe(false);

  // 4. >=1 repository + online runner: hides 0-runner warning.
  runners = [{ name: "live-box", lastContact: new Date().toISOString(), harnesses: ["steps", "claude"] }];
  await act(async () => root.render(React.createElement(NewJobPage, { key: "online-runner", role: UserRole.MEMBER, onSignedOut: () => {} })));
  await eventually(() => expect(document.querySelector("form[data-new-job]")).toBeTruthy());
  expect(document.querySelector('[data-slot="notice"]'), "online runner hides 0-runner warning").toBe(null);
});

async function type(selector: string, value: string) {
  const element = query(selector);
  const setter = Object.getOwnPropertyDescriptor(Object.getPrototypeOf(element), "value")?.set;
  if (!setter) throw new Error(`${selector} has no value setter`);
  await act(async () => {
    setter.call(element, value);
    element.dispatchEvent(new window.Event("input", { bubbles: true }));
  });
}

async function choose(selector: string, value: string) {
  const element = query<HTMLSelectElement>(selector);
  await act(async () => {
    element.value = value;
    element.dispatchEvent(new window.Event("change", { bubbles: true }));
  });
}

async function eventually(check: () => void, attempts = 60) {
  for (let i = 0; i < attempts; i++) {
    try { check(); return; } catch (error) { if (i === attempts - 1) throw error; }
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }
}
