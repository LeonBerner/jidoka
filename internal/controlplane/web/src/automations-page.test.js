import assert from "node:assert/strict";
import test from "node:test";
import React, { act } from "react";
import { JSDOM } from "jsdom";
import { testVite } from "./test-vite.js";
import { connectFailure, connectReply, connectRequest, contract, isAutomationsCall, isJobsCall, isPipelinesCall, runner } from "./test-fixtures.js";

function setupDOM(url = "http://localhost/#/automations") {
  const dom = new JSDOM('<div id="root"></div>', { url });
  const previous = new Map();
  for (const name of ["window", "document", "navigator", "HTMLElement", "MouseEvent", "KeyboardEvent", "Event", "CustomEvent", "MutationObserver", "getComputedStyle", "requestAnimationFrame", "cancelAnimationFrame", "localStorage", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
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

async function eventually(check, attempts = 60) {
  for (let i = 0; i < attempts; i++) {
    try { check(); return; } catch (error) { if (i === attempts - 1) throw error; }
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }
}

async function setControlValue(element, value) {
  const setter = Object.getOwnPropertyDescriptor(Object.getPrototypeOf(element), "value").set;
  const eventName = element.tagName === "SELECT" ? "change" : "input";
  await act(async () => {
    setter.call(element, value);
    element.dispatchEvent(new window.Event(eventName, { bubbles: true }));
  });
}

test("Jobs page shows only Board and List (Automations tab is removed)", { timeout: 30000 }, async context => {
  const { dom, cleanup } = setupDOM("http://localhost/#/jobs");
  dom.window.localStorage.setItem("jidoka-jobs-view", "automations");
  const server = await testVite();
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(document.getElementById("root"));
  context.after(async () => {
    await act(async () => root.unmount());
    cleanup();
  });

  globalThis.fetch = async url => {
    if (isJobsCall(url, "ListJobs")) return connectReply({ doneTotal: 0, doneLimit: 20 });
    throw new Error(`unexpected ${url}`);
  };

  const { JobsPage } = await server.ssrLoadModule("/src/jobs/jobs-page.tsx");
  await act(async () => root.render(React.createElement(JobsPage, { runners: [], onSignedOut() {} })));

  await eventually(() => assert.ok(document.querySelector('[aria-label="Show jobs as"]')));
  assert.deepEqual([...document.querySelectorAll(`[aria-label="Show jobs as"] button`)].map(btn => btn.textContent), ["Board", "List"]);
  assert.equal(document.querySelector("tr[data-automation]"), null);
});

const { JobState, ListAutomationsResponseSchema, ListPipelinesResponseSchema, automation, job, listAutomations, listPipelines, pipelineSpec, reply } = await contract();

// serve answers the control plane's calls from the state a test holds. Reads
// answer from automations, pipelines and repositories; every other procedure
// is answered by its handler in on, which gets the request's message.
function serve({ automations = () => [], pipelines = [pipelineSpec({ name: "default" })], repositories = ["owner/app"], on = {} }) {
  return async (url, options = {}) => {
    if (url === "/api/v1/repositories") return { ok: true, status: 200, json: async () => ({ repositories }) };
    if (isPipelinesCall(url, "ListPipelines")) return reply(ListPipelinesResponseSchema, listPipelines({ pipelines, defaultPipeline: "default" }));
    if (isAutomationsCall(url, "ListAutomations")) return reply(ListAutomationsResponseSchema, listAutomations(automations()));
    const procedure = String(url).split("?")[0].split("/").pop();
    if (on[procedure]) return on[procedure](connectRequest(url, options));
    throw new Error(`unexpected ${url}`);
  };
}

async function mount(context, url = "http://localhost/#/automations") {
  const { dom, cleanup } = setupDOM(url);
  const server = await testVite();
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(document.getElementById("root"));
  context.after(async () => {
    await act(async () => root.unmount());
    cleanup();
  });
  // The page loads when it renders, so the fetch a test sets before then is the one its client uses.
  const render = async runners => {
    const { AutomationsPage } = await server.ssrLoadModule("/src/automations/automations-page.tsx");
    await act(async () => root.render(React.createElement(AutomationsPage, { runners, onSignedOut() {} })));
  };
  return { dom, render };
}

const click = (dom, element) => act(async () => element.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
const submit = dom => click(dom, document.querySelector('[role="dialog"] button[type="submit"]'));

test("Automations page lists file and UI automations, creates/edits/deletes, and runs with overrides opening the job", { timeout: 30000 }, async context => {
  const { dom, render } = await mount(context);
  const now = Date.now();
  const updatedAt = new Date(now - 5 * 60 * 1000).toISOString();

  let automations = [
    automation({
      name: "nightly-review",
      spec: { repository: "owner/app", pipeline: "default", schedule: "0 9 * * 1-5", timezone: "UTC", prompt: "Review open pull requests and summarize blockers." },
      nextDue: new Date(now + 2 * 60 * 60 * 1000).toISOString(),
      editable: false,
      lastJob: { job: job({ id: "t_last1", state: JobState.DONE, repository: "owner/app", pipeline: "default", title: "nightly-review", createdAt: updatedAt, updatedAt }), outcome: "Reviewed 2 PRs." },
    }),
    automation({
      name: "manual-codex-audit",
      spec: { repository: "owner/api", pipeline: "default", harness: "codex", model: "gpt-5-codex", runsOn: ["gpu", "vpc"], prompt: "Audit outdated dependencies." },
      editable: true,
    }),
  ];

  const runCalls = [];
  const createCalls = [];
  const updateCalls = [];
  const deleteCalls = [];
  let failNextRun = false;

  globalThis.fetch = serve({
    automations: () => automations,
    pipelines: [pipelineSpec({ name: "default" }), pipelineSpec({ name: "neon" })],
    repositories: ["owner/app", "owner/api"],
    on: {
      CreateAutomation: message => {
        createCalls.push(message);
        automations = [...automations, automation({ name: message.name, spec: message.spec, editable: true })];
        return connectReply({ automation: { name: message.name } });
      },
      UpdateAutomation: message => {
        updateCalls.push(message);
        automations = automations.map(item => (item.name === message.name ? automation({ name: message.name, spec: message.spec, editable: true }) : item));
        return connectReply({ automation: { name: message.name } });
      },
      DeleteAutomation: message => {
        deleteCalls.push(message.name);
        automations = automations.filter(item => item.name !== message.name);
        return connectReply({});
      },
      RunAutomation: message => {
        runCalls.push(message);
        if (failNextRun) {
          failNextRun = false;
          return connectFailure("invalid_argument", "prompt cannot be empty");
        }
        return connectReply({ job: { id: `t_run_${runCalls.length}`, state: "JOB_STATE_QUEUED", repository: "owner/app", title: "nightly-review" }, created: true });
      },
    },
  });

  await render([runner({ name: "vm-runner", lastContact: new Date().toISOString(), harnesses: ["steps", "claude", "codex"] })]);

  await eventually(() => assert.equal(document.querySelectorAll("tr[data-automation]").length, 2));
  assert.equal(document.querySelector("h1").textContent, "Automations");

  const rows = [...document.querySelectorAll("tr[data-automation]")];
  // Row 0: file-based scheduled automation (no Edit/Delete buttons).
  assert.match(rows[0].textContent, /nightly-review/);
  assert.match(rows[0].textContent, /File/);
  assert.match(rows[0].textContent, /0 9 \* \* 1-5/);
  assert.match(rows[0].textContent, /Done/);
  assert.equal(rows[0].querySelector("a[data-last-run]").getAttribute("href"), "#/jobs/t_last1");
  assert.equal(rows[0].querySelector('button[aria-label="Edit nightly-review"]'), null);

  // Row 1: UI-managed manual automation with Codex override.
  assert.match(rows[1].textContent, /manual-codex-audit/);
  assert.match(rows[1].textContent, /Codex.*gpt-5-codex/);
  assert.match(rows[1].textContent, /Manual/);
  assert.ok(rows[1].querySelector('button[aria-label="Edit manual-codex-audit"]'));
  assert.ok(rows[1].querySelector('button[aria-label="Delete manual-codex-audit"]'));

  // Create a new manual automation via the dialog.
  const newBtn = [...document.querySelectorAll("header button")].find(btn => btn.textContent.includes("New automation"));
  await click(dom, newBtn);
  await eventually(() => assert.ok(document.querySelector("#automation-edit-name")));
  await setControlValue(document.querySelector("#automation-edit-name"), "quick-lint");
  await setControlValue(document.querySelector("#automation-edit-harness"), "codex");
  await setControlValue(document.querySelector("#automation-edit-model"), "gpt-5.3-codex");
  await setControlValue(document.querySelector("#automation-edit-prompt"), "Fix lint issues.");
  await submit(dom);

  await eventually(() => assert.equal(createCalls.length, 1));
  assert.deepEqual(createCalls[0], {
    name: "quick-lint",
    spec: { repository: "owner/app", pipeline: "default", harness: "codex", model: "gpt-5.3-codex", prompt: "Fix lint issues." },
  });
  await eventually(() => assert.equal(document.querySelectorAll("tr[data-automation]").length, 3));

  // Click Run on nightly-review -> opens modal pre-filled; submit as-is -> navigates to normal job route.
  const firstRunButton = document.querySelector('button[aria-label="Run nightly-review"]');
  await click(dom, firstRunButton);
  await eventually(() => assert.ok(document.querySelector("#automation-run-prompt")));
  assert.equal(document.querySelector("#automation-run-prompt").value, "Review open pull requests and summarize blockers.");

  await submit(dom);
  await eventually(() => assert.equal(runCalls.length, 1));
  assert.deepEqual(runCalls[0], { name: "nightly-review" }, "a run left as saved overrides nothing");
  assert.equal(window.location.hash, "#/jobs/t_run_1");

  // Reopen Run, override repo + pipeline + harness + model + prompt, verify Reset and submit override.
  window.location.hash = "#/automations";
  await click(dom, firstRunButton);
  await eventually(() => assert.ok(document.querySelector("#automation-run-harness")));
  await setControlValue(document.querySelector("#automation-run-repo"), "owner/api");
  await setControlValue(document.querySelector("#automation-run-pipeline"), "neon");
  await setControlValue(document.querySelector("#automation-run-harness"), "codex");
  await setControlValue(document.querySelector("#automation-run-model"), "gpt-5-codex");
  await setControlValue(document.querySelector("#automation-run-prompt"), "Focus only on security PRs.");
  assert.match(document.querySelector(`[role="dialog"]`).textContent, /Edited for this run/);

  // Error keeps dialog open; retry succeeds and opens the job.
  failNextRun = true;
  await submit(dom);
  await eventually(() => assert.match(document.querySelector('[role="dialog"] [role="alert"]')?.textContent || "", /prompt cannot be empty/));

  await submit(dom);
  await eventually(() => assert.equal(runCalls.length, 3));
  assert.deepEqual(runCalls[2], {
    name: "nightly-review",
    repository: "owner/api",
    pipeline: "neon",
    harness: "codex",
    model: "gpt-5-codex",
    prompt: "Focus only on security PRs.",
  });
  assert.equal(window.location.hash, "#/jobs/t_run_3");

  // Edit UI-managed automation and verify runs_on labels are preserved on update.
  await click(dom, document.querySelector('button[aria-label="Edit manual-codex-audit"]'));
  await eventually(() => assert.ok(document.querySelector("#automation-edit-prompt")));
  await setControlValue(document.querySelector("#automation-edit-prompt"), "Audit outdated and vulnerable dependencies.");
  await submit(dom);
  await eventually(() => assert.equal(updateCalls.length, 1));
  assert.deepEqual(updateCalls[0], {
    name: "manual-codex-audit",
    spec: { repository: "owner/api", pipeline: "default", harness: "codex", model: "gpt-5-codex", prompt: "Audit outdated and vulnerable dependencies.", runsOn: ["gpu", "vpc"] },
  });

  // Delete UI-managed automation with inline confirmation.
  await click(dom, document.querySelector('button[aria-label="Delete manual-codex-audit"]'));
  const confirmBtn = [...document.querySelectorAll('tr[data-automation="manual-codex-audit"] button')].find(btn => btn.textContent === "Delete");
  await click(dom, confirmBtn);
  await eventually(() => assert.deepEqual(deleteCalls, ["manual-codex-audit"]));
});

test("Automations empty state offers New automation and documents factory/automations/", { timeout: 30000 }, async context => {
  const { render } = await mount(context);
  globalThis.fetch = serve({});
  await render([]);

  await eventually(() => assert.ok(document.querySelector('[data-slot="empty-state"]')));
  const text = document.querySelector('[data-slot="empty-state"]').textContent;
  assert.match(text, /No automations yet/);
  assert.match(text, /factory\/automations\//);
  assert.equal(document.querySelector("tr[data-automation]"), null);
});

const deploy = pipelineSpec({
  name: "deploy",
  inputs: [{ name: "environment", description: "Target environment" }, { name: "region", description: "Cloud region", defaultValue: "us-east-1" }],
});

test("Automations dialogs edit and override pipeline inputs when the selected pipeline declares them", { timeout: 30000 }, async context => {
  const { dom, render } = await mount(context);
  let automations = [];
  const createdMessages = [];
  const runMessages = [];
  globalThis.fetch = serve({
    automations: () => automations,
    pipelines: [pipelineSpec({ name: "default" }), deploy],
    on: {
      CreateAutomation: message => {
        createdMessages.push(message);
        automations = [...automations, automation({ name: message.name, spec: message.spec, editable: true })];
        return connectReply({ automation: { name: message.name } });
      },
      RunAutomation: message => {
        runMessages.push(message);
        return connectReply({ job: { id: "t_deploy_run", state: "JOB_STATE_QUEUED" }, created: true });
      },
    },
  });
  await render([]);
  await eventually(() => assert.ok(document.querySelector('[data-slot="empty-state"]')));

  // Create automation with deploy pipeline -> inputs render and save in the request.
  const newBtn = [...document.querySelectorAll("header button")].find(btn => btn.textContent.includes("New automation"));
  await click(dom, newBtn);
  await eventually(() => assert.ok(document.querySelector("#automation-edit-pipeline")));
  await setControlValue(document.querySelector("#automation-edit-name"), "deploy-staging");
  await setControlValue(document.querySelector("#automation-edit-pipeline"), "deploy");
  await eventually(() => assert.ok(document.querySelector("#automation-edit-input-environment")));
  assert.equal(document.querySelector("#automation-edit-input-region").value, "us-east-1");
  await setControlValue(document.querySelector("#automation-edit-prompt"), "Deploy staging build.");
  assert.equal(document.querySelector('[role="dialog"] button[type="submit"]').disabled, true);
  await setControlValue(document.querySelector("#automation-edit-input-environment"), "staging");
  assert.equal(document.querySelector('[role="dialog"] button[type="submit"]').disabled, false);
  await submit(dom);

  await eventually(() => assert.equal(createdMessages.length, 1));
  assert.equal(createdMessages[0].spec.pipeline, "deploy");
  assert.deepEqual(createdMessages[0].spec.inputs, { environment: "staging", region: "us-east-1" });

  // Open Run dialog, override environment -> sends an inputs override.
  await eventually(() => assert.ok(document.querySelector('button[aria-label="Run deploy-staging"]')));
  await click(dom, document.querySelector('button[aria-label="Run deploy-staging"]'));
  await eventually(() => assert.ok(document.querySelector("#automation-run-input-environment")));
  assert.equal(document.querySelector("#automation-run-input-environment").value, "staging");
  await setControlValue(document.querySelector("#automation-run-input-environment"), "prod");
  assert.match(document.querySelector(`[role="dialog"]`).textContent, /Edited for this run/);
  await submit(dom);
  await eventually(() => assert.equal(runMessages.length, 1));
  assert.deepEqual(runMessages[0], { name: "deploy-staging", inputs: { values: { environment: "prod", region: "us-east-1" } } });
});

test("Editing an automation preserves saved inputs when saved before pipeline metadata loads", { timeout: 30000 }, async context => {
  const { dom, render } = await mount(context);
  let resolvePipelines;
  const pipelinesPending = new Promise(resolve => { resolvePipelines = resolve; });
  const automations = [
    automation({
      name: "deploy-staging",
      spec: { repository: "owner/app", pipeline: "deploy", prompt: "Deploy staging build.", inputs: { environment: "staging", region: "us-east-1" } },
      editable: true,
    }),
  ];
  const updateCalls = [];

  const answer = serve({
    automations: () => automations,
    pipelines: [pipelineSpec({ name: "default" }), deploy],
    on: {
      UpdateAutomation: message => {
        updateCalls.push(message);
        return connectReply({ automation: { name: message.name } });
      },
    },
  });
  globalThis.fetch = (url, options) => (isPipelinesCall(url, "ListPipelines") ? pipelinesPending.then(() => answer(url, options)) : answer(url, options));
  await render([]);
  await eventually(() => assert.ok(document.querySelector('button[aria-label="Edit deploy-staging"]')));

  // Open Edit dialog and save immediately while ListPipelines is still in flight.
  await click(dom, document.querySelector('button[aria-label="Edit deploy-staging"]'));
  await eventually(() => assert.ok(document.querySelector("#automation-edit-prompt")));
  await setControlValue(document.querySelector("#automation-edit-prompt"), "Deploy staging build with smoke checks.");
  await submit(dom);

  await eventually(() => assert.equal(updateCalls.length, 1));
  assert.deepEqual(updateCalls[0], {
    name: "deploy-staging",
    spec: { repository: "owner/app", pipeline: "deploy", prompt: "Deploy staging build with smoke checks.", inputs: { environment: "staging", region: "us-east-1" } },
  });

  // Resolve pipelines and switch to a pipeline with no declared inputs -> inputs are filtered out.
  resolvePipelines();
  await eventually(() => assert.equal(document.querySelector('[role="dialog"]'), null));
  await click(dom, document.querySelector('button[aria-label="Edit deploy-staging"]'));
  await eventually(() => assert.ok(document.querySelector("#automation-edit-input-environment")));
  await setControlValue(document.querySelector("#automation-edit-pipeline"), "default");
  await eventually(() => assert.equal(document.querySelector("#automation-edit-input-environment"), null));
  await submit(dom);

  await eventually(() => assert.equal(updateCalls.length, 2));
  assert.equal("inputs" in updateCalls[1].spec, false);
});
