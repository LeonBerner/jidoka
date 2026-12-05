import assert from "node:assert/strict";
import test from "node:test";
import React, { act } from "react";
import { JSDOM } from "jsdom";
import { testVite } from "./test-vite.js";
import { connectFailure, connectReply, connectRequest, isJobsCall, isListRunners, isPipelinesCall, isSetupCall, contract, runner } from "./test-fixtures.js";

const { UserRole } = await contract();

// new-job.ts is TypeScript, so it loads through Vite.
const { canStart, createJobRequest, fieldErrors, harnessOptionLabel, hasOnlineRunner, initialInputValues, initialPipeline, keyFor, modelPlaceholder, newJobKey, pipelineInputs, supportedHarnesses, titleOf } = await (await testVite()).ssrLoadModule("/src/new-job.ts");

test("a new job is a CreateJob request with a key of its own", () => {
  assert.equal(newJobKey(() => "abc"), "ui-abc");
  assert.notEqual(newJobKey(), newJobKey());
  assert.match(newJobKey(), /^ui-[0-9a-f]{32}$/);
  const expected = (fields = {}) => ({
    key: "ui-1", repository: "owner/repo", pipeline: "coding", baseBranch: "", inputs: {}, harness: "", model: "", work: { case: "prompt", value: "Fix it" }, ...fields,
  });
  assert.deepEqual(
    createJobRequest({ key: "ui-1", pipeline: "coding", repo: "owner/repo", prompt: "  Fix it \n" }),
    expected(),
    "the repository is its own field, not an input called repo",
  );
  assert.deepEqual(
    createJobRequest({ key: "ui-1", pipeline: "coding", repo: "owner/repo", prompt: "Fix it", harness: "  ", model: "  " }),
    expected(),
  );
  assert.deepEqual(
    createJobRequest({ key: "ui-1", pipeline: "coding", repo: "owner/repo", prompt: "Fix it", harness: " codex ", model: " gpt-5-codex " }),
    expected({ harness: "codex", model: "gpt-5-codex" }),
  );
  assert.deepEqual(
    createJobRequest({ key: "ui-1", pipeline: "coding", repo: "owner/repo", prompt: "Fix it", harness: "claude", model: "" }),
    expected({ harness: "claude" }),
  );
  assert.deepEqual(
    createJobRequest({ key: "ui-1", pipeline: "coding", repo: "owner/repo", prompt: "Fix it", harness: "", model: "opus" }),
    expected({ model: "opus" }),
  );
  assert.deepEqual(
    createJobRequest({ key: "ui-1", pipeline: "coding", repo: "owner/repo", baseBranch: "  release/1.2  ", prompt: "Fix it" }),
    expected({ baseBranch: "release/1.2" }),
  );
  assert.deepEqual(
    createJobRequest({ key: "ui-1", pipeline: "coding", repo: "owner/repo", baseBranch: "   ", prompt: "Fix it" }),
    expected(),
  );
  assert.deepEqual(
    createJobRequest({ key: "ui-1", pipeline: "coding", repo: "owner/repo", prompt: "Fix it", inputs: { repo: "other/repo", ticket: "ENG-4" } }).inputs,
    { ticket: "ENG-4" },
    "an input called repo never reaches the API, which refuses it",
  );
});

test("a job needs a pipeline, a repository and a prompt", () => {
  assert.equal(canStart({ pipeline: "coding", repo: "owner/repo", prompt: "Fix it" }), true);
  for (const missing of [{ pipeline: "" }, { repo: "" }, { prompt: "   \n" }]) {
    assert.equal(canStart({ pipeline: "coding", repo: "owner/repo", prompt: "Fix it", ...missing }), false);
  }
});

test("the default pipeline is chosen first when it exists", () => {
  const pipelines = [{ name: "coding" }, { name: "spec" }];
  assert.equal(initialPipeline(pipelines, "spec"), "spec");
  assert.equal(initialPipeline(pipelines, "ghost"), "coding");
  assert.equal(initialPipeline([], "coding"), "");
});

test("the title is the prompt's first line, cut like the server cuts it", () => {
  assert.equal(titleOf("\n  Fix the toasts  \nMore detail"), "Fix the toasts");
  assert.equal(titleOf("x".repeat(80)), "x".repeat(80));
  assert.equal(titleOf("é".repeat(90)), `${"é".repeat(79)}…`);
  assert.equal(titleOf(""), "");
});

test("a retry of the same fields keeps its key and an edit gets a new one", () => {
  let count = 0;
  const make = () => `ui-${++count}`;
  const first = keyFor(null, { repo: "owner/repo", prompt: "Fix it" }, make);
  assert.equal(first.key, "ui-1");
  assert.equal(keyFor(first, { repo: "owner/repo", prompt: "Fix it" }, make), first);
  assert.equal(keyFor(first, { repo: "owner/repo", prompt: "Fix it", harness: "", model: "  " }, make), first);
  assert.equal(keyFor(first, { repo: "owner/repo", prompt: "Fix it better" }, make).key, "ui-2");
  const withHarness = keyFor(first, { repo: "owner/repo", prompt: "Fix it", harness: "codex" }, make);
  assert.equal(withHarness.key, "ui-3");
  assert.equal(keyFor(withHarness, { repo: "owner/repo", prompt: "Fix it", harness: " codex ", model: "" }, make), withHarness);
  const withModel = keyFor(withHarness, { repo: "owner/repo", prompt: "Fix it", harness: "codex", model: "gpt-5-codex" }, make);
  assert.equal(withModel.key, "ui-4");
  const withBase = keyFor(withModel, { repo: "owner/repo", prompt: "Fix it", harness: "codex", model: "gpt-5-codex", baseBranch: "develop" }, make);
  assert.equal(withBase.key, "ui-5");
  assert.equal(keyFor(withBase, { repo: "owner/repo", prompt: "Fix it", harness: "codex", model: "gpt-5-codex", baseBranch: " develop " }, make), withBase);
});

test("pipelineInputs, initialInputValues, canStart and createJobRequest handle declared pipeline inputs", () => {
  // The API lists a pipeline's inputs by name, and a default of "" is a default.
  const deploy = {
    name: "deploy",
    inputs: [
      { name: "environment", description: "Target environment" },
      { name: "notes", description: "Optional notes", defaultValue: "" },
      { name: "region", description: "AWS region", defaultValue: "us-east-1" },
    ],
  };
  const declared = pipelineInputs(deploy);
  assert.deepEqual(declared, [
    { name: "environment", description: "Target environment", default: undefined, required: true },
    { name: "notes", description: "Optional notes", default: "", required: false },
    { name: "region", description: "AWS region", default: "us-east-1", required: false },
  ]);
  assert.deepEqual(initialInputValues(deploy), { environment: "", notes: "", region: "us-east-1" });
  assert.equal(canStart({ pipeline: "deploy", repo: "owner/repo", prompt: "Deploy", inputs: { environment: "", region: "us-east-1" }, pipelineInputs: declared }), false);
  assert.equal(canStart({ pipeline: "deploy", repo: "owner/repo", prompt: "Deploy", inputs: { environment: "staging", region: "us-east-1" }, pipelineInputs: declared }), true);
  assert.deepEqual(
    createJobRequest({ key: "ui-1", pipeline: "deploy", repo: "owner/repo", prompt: "Deploy", inputs: { environment: "staging", notes: "", region: "eu-west-1" }, pipelineInputs: declared }),
    { key: "ui-1", repository: "owner/repo", pipeline: "deploy", baseBranch: "", inputs: { environment: "staging", notes: "", region: "eu-west-1" }, harness: "", model: "", work: { case: "prompt", value: "Deploy" } },
  );
});

test("fieldErrors names each field a job cannot start without, in the form's order", () => {
  const declared = pipelineInputs({ inputs: [{ name: "cluster", description: "" }, { name: "environment", description: "" }, { name: "region", description: "", defaultValue: "us-east-1" }] });
  assert.deepEqual(fieldErrors({ prompt: "  ", inputs: { environment: " ", region: "" }, pipelineInputs: declared }), {
    "input:cluster": "Enter a value for cluster",
    "input:environment": "Enter a value for environment",
    prompt: "Say what the agent should do",
  });
  assert.deepEqual(Object.keys(fieldErrors({ prompt: "", pipelineInputs: declared })), ["input:cluster", "input:environment", "prompt"], "inputs come before the prompt, as on the form");
  assert.deepEqual(fieldErrors({ prompt: "Deploy", inputs: { cluster: "a", environment: "b" }, pipelineInputs: declared }), {}, "an input with a default is optional");
  assert.deepEqual(fieldErrors({ prompt: "Fix it" }), {});
});

test("harness labels show online status and model placeholders match the selected harness", () => {
  assert.deepEqual(supportedHarnesses, ["agy", "claude", "codex", "pi"]);
  assert.equal(harnessOptionLabel("claude", new Set()), "Claude Code");
  assert.equal(harnessOptionLabel("claude", new Set(["claude"])), "Claude Code");
  assert.equal(harnessOptionLabel("codex", new Set(["claude"])), "Codex (no online runner)");

  assert.equal(modelPlaceholder(""), "Pipeline / harness default");
  assert.match(modelPlaceholder("claude"), /sonnet|opus/);
  assert.match(modelPlaceholder("codex"), /gpt-5-codex/);
  assert.match(modelPlaceholder("agy"), /gemini/);
  assert.match(modelPlaceholder("pi"), /Harness default/);

  const now = Date.parse("2026-11-29T12:00:00Z");
  assert.equal(hasOnlineRunner([], now), false);
  assert.equal(hasOnlineRunner([runner({ name: "stale", lastContact: "2026-11-29T11:58:00Z" })], now), false);
  assert.equal(hasOnlineRunner([runner({ name: "fresh", lastContact: "2026-11-29T11:59:30Z" })], now), true);
});

function setupDOM() {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/new" });
  const previous = new Map();
  for (const name of ["window", "document", "navigator", "HTMLElement", "MouseEvent", "KeyboardEvent", "Event", "localStorage", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;
  return {
    dom,
    cleanup() {
      dom.window.close();
      for (const [name, descriptor] of previous) {
        if (descriptor) Object.defineProperty(globalThis, name, descriptor);
        else delete globalThis[name];
      }
    },
  };
}

test("NewJobPage renders declared pipeline inputs, enforces required fields, and sends them as inputs", { timeout: 30000 }, async context => {
  const { dom, cleanup } = setupDOM();
  const posted = [];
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
      posted.push(connectRequest(url, options));
      return connectReply({ job: { id: "t_deploy1" }, created: true });
    }
    throw new Error(`unexpected ${url}`);
  };
  const server = await testVite();
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(document.getElementById("root"));
  context.after(async () => {
    await act(async () => root.unmount());
    cleanup();
  });
  const { NewJobPage } = await server.ssrLoadModule("/src/new-job/new-job-page.tsx");
  await act(async () => root.render(React.createElement(NewJobPage, { onSignedOut() {} })));
  await eventually(() => assert.ok(document.querySelector("#new-job-pipeline")));

  // The pipeline select announces what the chosen pipeline runs.
  assert.match(document.querySelector("#new-job-pipeline").getAttribute("aria-describedby"), /new-job-pipeline-about/);

  // Default pipeline declares no inputs.
  assert.equal(document.querySelector("[data-pipeline-inputs]"), null);

  // Switch to deploy pipeline: inputs render with default pre-filled and required marked.
  await choose("#new-job-pipeline", "deploy");
  assert.ok(document.querySelector("[data-pipeline-inputs]"));
  assert.equal(document.querySelector("[data-pipeline-inputs] legend").textContent, "Pipeline inputs");
  assert.equal(document.querySelector("#new-job-input-region").value, "us-east-1");
  assert.equal(document.querySelector("#new-job-input-environment").required, true);
  assert.equal(document.querySelector("#new-job-input-region").required, false);

  await type("#new-job-prompt", "Deploy release");
  const submitBtn = () => document.querySelector('form button[type="submit"]');
  const environment = () => document.querySelector("#new-job-input-environment");
  assert.equal(environment().hasAttribute("aria-invalid"), false, "no error shows before Start job is pressed");

  // Start job with the required input empty: the error is on that field, focus goes to it, nothing is posted.
  await act(async () => submitBtn().dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
  assert.equal(posted.length, 0, "required input environment is still empty");
  assert.equal(environment().getAttribute("aria-invalid"), "true");
  const note = document.getElementById(environment().getAttribute("aria-describedby"));
  assert.equal(note.textContent, "Enter a value for environment");
  assert.equal(note.getAttribute("role"), "alert");
  assert.equal(document.activeElement, environment());
  assert.equal(document.querySelector('[data-slot="error-banner"]'), null, "a field error is not a banner");

  await type("#new-job-input-environment", "staging");
  assert.equal(environment().hasAttribute("aria-invalid"), false, "the error clears as the field is filled");

  await act(async () => submitBtn().dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
  await eventually(() => assert.equal(posted.length, 1));
  assert.equal(posted[0].pipeline, "deploy");
  assert.equal(posted[0].repository, "owner/repo");
  assert.deepEqual(posted[0].inputs, { environment: "staging", region: "us-east-1" });
  assert.equal(window.location.hash, "#/jobs/t_deploy1", "the new job opens");
});

test("NewJobPage lets you pick an optional harness and model and clears model when switching harness", { timeout: 30000 }, async context => {
  const { cleanup } = setupDOM();
  const submitted = [];
  const reply = (status, body) => ({ ok: status < 400, status, json: async () => body });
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
      submitted.push(connectRequest(url, options));
      return connectReply({ job: { id: "t_1", state: "JOB_STATE_QUEUED" }, created: true });
    }
    throw new Error(`unexpected ${url}`);
  };
  const server = await testVite();
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(document.getElementById("root"));
  context.after(async () => {
    await act(async () => root.unmount());
    cleanup();
  });
  const { NewJobPage } = await server.ssrLoadModule("/src/new-job/new-job-page.tsx");
  await act(async () => root.render(React.createElement(NewJobPage, { onSignedOut: () => {} })));

  await eventually(() => assert.ok(document.querySelector("#new-job-harness")));
  const harnessOptions = [...document.querySelectorAll("#new-job-harness option")].map(opt => opt.textContent);
  assert.deepEqual(harnessOptions, [
    "Pipeline default",
    "Antigravity (no online runner)",
    "Claude Code",
    "Codex (no online runner)",
    "Pi (no online runner)",
  ]);

  const modelInput = () => document.querySelector("#new-job-model");
  assert.equal(modelInput().placeholder, "Pipeline / harness default");

  await choose("#new-job-harness", "claude");
  assert.match(modelInput().placeholder, /sonnet|opus/);
  await type("#new-job-model", "opus");
  assert.equal(modelInput().value, "opus");

  // Switching harness clears model and updates placeholder.
  await choose("#new-job-harness", "codex");
  assert.equal(modelInput().value, "");
  assert.match(modelInput().placeholder, /gpt-5-codex/);
  await type("#new-job-model", "gpt-5-codex");
  await type("#new-job-prompt", "Add tests for harness selection");

  await act(async () => document.querySelector('form button[type="submit"]').click());
  await eventually(() => assert.equal(submitted.length, 1));
  assert.deepEqual(
    { ...submitted[0], key: undefined },
    { key: undefined, repository: "owner/repo", pipeline: "coding", prompt: "Add tests for harness selection", harness: "codex", model: "gpt-5-codex" },
  );
});

test("NewJobPage still loads when listing the runners fails", { timeout: 30000 }, async context => {
  const { cleanup } = setupDOM();
  const reply = (status, body) => ({ ok: status < 400, status, json: async () => body });
  globalThis.fetch = async url => {
    if (isPipelinesCall(url, "ListPipelines")) return connectReply({ defaultPipeline: "coding", pipelines: [{ name: "coding", description: "Implement.", steps: [] }] });
    if (isSetupCall(url, "ListRepositories")) return connectReply({ repositories: ["owner/repo"] });
    if (isListRunners(url)) return connectFailure("internal", "runners unavailable");
    throw new Error(`unexpected ${url}`);
  };
  const server = await testVite();
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(document.getElementById("root"));
  context.after(async () => {
    await act(async () => root.unmount());
    cleanup();
  });
  const { NewJobPage } = await server.ssrLoadModule("/src/new-job/new-job-page.tsx");
  await act(async () => root.render(React.createElement(NewJobPage, { onSignedOut: () => {} })));

  await eventually(() => assert.ok(document.querySelector("#new-job-harness")));
  const harnessOptions = [...document.querySelectorAll("#new-job-harness option")].map(opt => opt.textContent);
  assert.deepEqual(harnessOptions, ["Pipeline default", "Antigravity", "Claude Code", "Codex", "Pi"]);
  assert.equal(document.querySelector('[data-slot="notice"]'), null, "runners fetch error must not show false 0-runner warning");
});

test("NewJobPage replaces form with role-aware empty state when 0 repos exist, and warns without blocking when 0 runners are online", { timeout: 30000 }, async context => {
  const { cleanup } = setupDOM();
  const reply = (status, body) => ({ ok: status < 400, status, json: async () => body });
  let repositories = [];
  let runners = [];
  globalThis.fetch = async url => {
    if (isPipelinesCall(url, "ListPipelines")) return connectReply({ defaultPipeline: "coding", pipelines: [{ name: "coding", description: "Implement.", steps: [] }] });
    if (isSetupCall(url, "ListRepositories")) return connectReply({ repositories });
    if (isListRunners(url)) return connectReply({ runners, queue: { waiting: 0 } });
    throw new Error(`unexpected ${url}`);
  };
  const server = await testVite();
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(document.getElementById("root"));
  context.after(async () => {
    await act(async () => root.unmount());
    cleanup();
  });
  const { NewJobPage } = await server.ssrLoadModule("/src/new-job/new-job-page.tsx");

  // 1. 0 repositories + admin: replaces form with empty state linking to #/settings/projects.
  await act(async () => root.render(React.createElement(NewJobPage, { key: "empty-admin", role: UserRole.ADMIN, onSignedOut: () => {} })));
  await eventually(() => assert.ok(document.querySelector('[data-slot="empty-state"]')));
  assert.equal(document.querySelector("form[data-new-job]"), null, "broken disabled form is replaced when 0 repos exist");
  assert.ok(document.querySelector('[data-slot="empty-state"] a[href="#/settings/projects"]'), "admin sees link to Projects");
  assert.equal(document.querySelectorAll('[data-slot="empty-state"] a').length, 1, "the empty state has one action: Projects");
  assert.equal(document.querySelector('[data-slot="notice"]'), null);

  // 2. 0 repositories + member: replaces form with member guidance and NO #/settings/projects dead-end link.
  await act(async () => root.render(React.createElement(NewJobPage, { key: "empty-member", role: UserRole.MEMBER, onSignedOut: () => {} })));
  await eventually(() => assert.match(document.querySelector('[data-slot="empty-state"]')?.textContent || "", /Ask an admin/));
  assert.equal(document.querySelector("form[data-new-job]"), null);
  assert.equal(document.querySelector('a[href="#/settings/projects"]'), null, "member must not see admin-only Projects link");

  // 3. >=1 repository + 0 online runners (offline runner only): shows non-blocking warning linking to #/runners while keeping form usable.
  repositories = ["owner/app"];
  runners = [{ name: "stale-box", lastContact: "2026-01-01T00:00:00Z", harnesses: ["steps", "claude"] }];
  await act(async () => root.render(React.createElement(NewJobPage, { key: "zero-runners", role: UserRole.MEMBER, onSignedOut: () => {} })));
  await eventually(() => assert.ok(document.querySelector("form[data-new-job]")));
  const warning = document.querySelector('[data-slot="notice"][role="status"]');
  assert.ok(warning, "expected non-blocking 0-runner warning banner");
  assert.match(warning.textContent, /No runners are online/);
  assert.ok(warning.querySelector('a[href="#/runners"]'), "warning links to #/runners");
  const staleHarnessOptions = [...document.querySelectorAll("#new-job-harness option")].map(opt => opt.textContent);
  assert.deepEqual(staleHarnessOptions, ["Pipeline default", "Antigravity", "Claude Code", "Codex", "Pi"], "stale offline runner must not populate onlineHarnesses");
  await type("#new-job-prompt", "Queue even while offline");
  assert.equal(document.querySelector('form[data-new-job] button[type="submit"]').disabled, false, "0-runner warning is non-blocking");

  // 4. >=1 repository + online runner: hides 0-runner warning.
  runners = [{ name: "live-box", lastContact: new Date().toISOString(), harnesses: ["steps", "claude"] }];
  await act(async () => root.render(React.createElement(NewJobPage, { key: "online-runner", role: UserRole.MEMBER, onSignedOut: () => {} })));
  await eventually(() => assert.ok(document.querySelector("form[data-new-job]")));
  assert.equal(document.querySelector('[data-slot="notice"]'), null, "online runner hides 0-runner warning");
});

async function type(selector, value) {
  const element = document.querySelector(selector);
  const setter = Object.getOwnPropertyDescriptor(Object.getPrototypeOf(element), "value").set;
  await act(async () => {
    setter.call(element, value);
    element.dispatchEvent(new window.Event("input", { bubbles: true }));
  });
}

async function choose(selector, value) {
  const element = document.querySelector(selector);
  await act(async () => {
    element.value = value;
    element.dispatchEvent(new window.Event("change", { bubbles: true }));
  });
}

async function eventually(check, attempts = 60) {
  for (let i = 0; i < attempts; i++) {
    try { check(); return; } catch (error) { if (i === attempts - 1) throw error; }
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }
}
