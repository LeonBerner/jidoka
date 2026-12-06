import { expect, test } from "vitest";
import React, { act } from "react";
import { JSDOM } from "jsdom";
import { automation, connectFailure, connectReply, connectRequest, isAutomationsCall, isJobsCall, isPipelinesCall, isSetupCall, job, JobState, listAutomations, ListAutomationsResponseSchema, listPipelines, ListPipelinesResponseSchema, pipelineSpec, reply, runner } from "./test-fixtures.js";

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
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(document.getElementById("root"));
  context.onTestFinished(async () => {
    await act(async () => root.unmount());
    cleanup();
  });

  globalThis.fetch = async url => {
    if (isJobsCall(url, "ListJobs")) return connectReply({ doneTotal: 0, doneLimit: 20 });
    throw new Error(`unexpected ${url}`);
  };

  const { JobsPage } = await (await import("@/jobs/jobs-page"));
  await act(async () => root.render(React.createElement(JobsPage, { runners: [], onSignedOut() {} })));

  await eventually(() => expect(document.querySelector('[aria-label="Show jobs as"]')).toBeTruthy());
  expect([...document.querySelectorAll(`[aria-label="Show jobs as"] button`)].map(btn => btn.textContent)).toStrictEqual(["Board", "List"]);
  expect(document.querySelector("tr[data-automation]")).toBe(null);
});


// serve answers the control plane's calls from the state a test holds. Reads
// answer from automations, pipelines and repositories; every other procedure
// is answered by its handler in on, which gets the request's message.
function serve({ automations = () => [], pipelines = [pipelineSpec({ name: "default" })], repositories = ["owner/app"], on = {} }) {
  return async (url, options = {}) => {
    if (isSetupCall(url, "ListRepositories")) return connectReply({ repositories });
    if (isPipelinesCall(url, "ListPipelines")) return reply(ListPipelinesResponseSchema, listPipelines({ pipelines, defaultPipeline: "default" }));
    if (isAutomationsCall(url, "ListAutomations")) return reply(ListAutomationsResponseSchema, listAutomations(automations()));
    const procedure = String(url).split("?")[0].split("/").pop();
    if (on[procedure]) return on[procedure](connectRequest(url, options));
    throw new Error(`unexpected ${url}`);
  };
}

async function mount(context, url = "http://localhost/#/automations") {
  const { dom, cleanup } = setupDOM(url);
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(document.getElementById("root"));
  context.onTestFinished(async () => {
    await act(async () => root.unmount());
    cleanup();
  });
  // The page loads when it renders, so the fetch a test sets before then is the one its client uses.
  const render = async runners => {
    const { AutomationsPage } = await (await import("@/automations/automations-page"));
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

  await eventually(() => expect(document.querySelectorAll("tr[data-automation]").length).toBe(2));
  expect(document.querySelector("h1").textContent).toBe("Automations");

  const rows = [...document.querySelectorAll("tr[data-automation]")];
  // Row 0: file-based scheduled automation (no Edit/Delete buttons).
  expect(rows[0].textContent).toMatch(/nightly-review/);
  expect(rows[0].textContent).toMatch(/File/);
  expect(rows[0].textContent).toMatch(/0 9 \* \* 1-5/);
  expect(rows[0].textContent).toMatch(/Done/);
  expect(rows[0].querySelector("a[data-last-run]").getAttribute("href")).toBe("#/jobs/t_last1");
  expect(rows[0].querySelector('button[aria-label="Edit nightly-review"]')).toBe(null);

  // Row 1: UI-managed manual automation with Codex override.
  expect(rows[1].textContent).toMatch(/manual-codex-audit/);
  expect(rows[1].textContent).toMatch(/Codex.*gpt-5-codex/);
  expect(rows[1].textContent).toMatch(/Manual/);
  expect(rows[1].querySelector('button[aria-label="Edit manual-codex-audit"]')).toBeTruthy();
  expect(rows[1].querySelector('button[aria-label="Delete manual-codex-audit"]')).toBeTruthy();

  // Create a new manual automation via the dialog.
  const newBtn = [...document.querySelectorAll("header button")].find(btn => btn.textContent.includes("New automation"));
  await click(dom, newBtn);
  await eventually(() => expect(document.querySelector("#automation-edit-name")).toBeTruthy());
  await setControlValue(document.querySelector("#automation-edit-name"), "quick-lint");
  await setControlValue(document.querySelector("#automation-edit-harness"), "codex");
  await setControlValue(document.querySelector("#automation-edit-model"), "gpt-5.3-codex");
  await setControlValue(document.querySelector("#automation-edit-prompt"), "Fix lint issues.");
  await submit(dom);

  await eventually(() => expect(createCalls.length).toBe(1));
  expect(createCalls[0]).toStrictEqual({
    name: "quick-lint",
    spec: { repository: "owner/app", pipeline: "default", harness: "codex", model: "gpt-5.3-codex", prompt: "Fix lint issues." },
  });
  await eventually(() => expect(document.querySelectorAll("tr[data-automation]").length).toBe(3));

  // Click Run on nightly-review -> opens modal pre-filled; submit as-is -> navigates to normal job route.
  const firstRunButton = document.querySelector('button[aria-label="Run nightly-review"]');
  await click(dom, firstRunButton);
  await eventually(() => expect(document.querySelector("#automation-run-prompt")).toBeTruthy());
  expect(document.querySelector("#automation-run-prompt").value).toBe("Review open pull requests and summarize blockers.");

  await submit(dom);
  await eventually(() => expect(runCalls.length).toBe(1));
  expect(runCalls[0], "a run left as saved overrides nothing").toStrictEqual({ name: "nightly-review" });
  expect(window.location.hash).toBe("#/jobs/t_run_1");

  // Reopen Run, override repo + pipeline + harness + model + prompt, verify Reset and submit override.
  window.location.hash = "#/automations";
  await click(dom, firstRunButton);
  await eventually(() => expect(document.querySelector("#automation-run-harness")).toBeTruthy());
  await setControlValue(document.querySelector("#automation-run-repo"), "owner/api");
  await setControlValue(document.querySelector("#automation-run-pipeline"), "neon");
  await setControlValue(document.querySelector("#automation-run-harness"), "codex");
  await setControlValue(document.querySelector("#automation-run-model"), "gpt-5-codex");
  await setControlValue(document.querySelector("#automation-run-prompt"), "Focus only on security PRs.");
  expect(document.querySelector(`[role="dialog"]`).textContent).toMatch(/Edited for this run/);

  // Error keeps dialog open; retry succeeds and opens the job.
  failNextRun = true;
  await submit(dom);
  await eventually(() => expect(document.querySelector('[role="dialog"] [role="alert"]')?.textContent || "").toMatch(/prompt cannot be empty/));

  await submit(dom);
  await eventually(() => expect(runCalls.length).toBe(3));
  expect(runCalls[2]).toStrictEqual({
    name: "nightly-review",
    repository: "owner/api",
    pipeline: "neon",
    harness: "codex",
    model: "gpt-5-codex",
    prompt: "Focus only on security PRs.",
  });
  expect(window.location.hash).toBe("#/jobs/t_run_3");

  // Edit UI-managed automation and verify runs_on labels are preserved on update.
  await click(dom, document.querySelector('button[aria-label="Edit manual-codex-audit"]'));
  await eventually(() => expect(document.querySelector("#automation-edit-prompt")).toBeTruthy());
  await setControlValue(document.querySelector("#automation-edit-prompt"), "Audit outdated and vulnerable dependencies.");
  await submit(dom);
  await eventually(() => expect(updateCalls.length).toBe(1));
  expect(updateCalls[0]).toStrictEqual({
    name: "manual-codex-audit",
    spec: { repository: "owner/api", pipeline: "default", harness: "codex", model: "gpt-5-codex", prompt: "Audit outdated and vulnerable dependencies.", runsOn: ["gpu", "vpc"] },
  });

  // Delete UI-managed automation with inline confirmation.
  await click(dom, document.querySelector('button[aria-label="Delete manual-codex-audit"]'));
  const confirmBtn = [...document.querySelectorAll('tr[data-automation="manual-codex-audit"] button')].find(btn => btn.textContent === "Delete");
  await click(dom, confirmBtn);
  await eventually(() => expect(deleteCalls).toStrictEqual(["manual-codex-audit"]));
});

test("Automations empty state offers New automation and documents factory/automations/", { timeout: 30000 }, async context => {
  const { render } = await mount(context);
  globalThis.fetch = serve({});
  await render([]);

  await eventually(() => expect(document.querySelector('[data-slot="empty-state"]')).toBeTruthy());
  const text = document.querySelector('[data-slot="empty-state"]').textContent;
  expect(text).toMatch(/No automations yet/);
  expect(text).toMatch(/factory\/automations\//);
  expect(document.querySelector("tr[data-automation]")).toBe(null);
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
  await eventually(() => expect(document.querySelector('[data-slot="empty-state"]')).toBeTruthy());

  // Create automation with deploy pipeline -> inputs render and save in the request.
  const newBtn = [...document.querySelectorAll("header button")].find(btn => btn.textContent.includes("New automation"));
  await click(dom, newBtn);
  await eventually(() => expect(document.querySelector("#automation-edit-pipeline")).toBeTruthy());
  await setControlValue(document.querySelector("#automation-edit-name"), "deploy-staging");
  await setControlValue(document.querySelector("#automation-edit-pipeline"), "deploy");
  await eventually(() => expect(document.querySelector("#automation-edit-input-environment")).toBeTruthy());
  expect(document.querySelector("#automation-edit-input-region").value).toBe("us-east-1");
  await setControlValue(document.querySelector("#automation-edit-prompt"), "Deploy staging build.");
  expect(document.querySelector('[role="dialog"] button[type="submit"]').disabled).toBe(true);
  await setControlValue(document.querySelector("#automation-edit-input-environment"), "staging");
  expect(document.querySelector('[role="dialog"] button[type="submit"]').disabled).toBe(false);
  await submit(dom);

  await eventually(() => expect(createdMessages.length).toBe(1));
  expect(createdMessages[0].spec.pipeline).toBe("deploy");
  expect(createdMessages[0].spec.inputs).toStrictEqual({ environment: "staging", region: "us-east-1" });

  // Open Run dialog, override environment -> sends an inputs override.
  await eventually(() => expect(document.querySelector('button[aria-label="Run deploy-staging"]')).toBeTruthy());
  await click(dom, document.querySelector('button[aria-label="Run deploy-staging"]'));
  await eventually(() => expect(document.querySelector("#automation-run-input-environment")).toBeTruthy());
  expect(document.querySelector("#automation-run-input-environment").value).toBe("staging");
  await setControlValue(document.querySelector("#automation-run-input-environment"), "prod");
  expect(document.querySelector(`[role="dialog"]`).textContent).toMatch(/Edited for this run/);
  await submit(dom);
  await eventually(() => expect(runMessages.length).toBe(1));
  expect(runMessages[0]).toStrictEqual({ name: "deploy-staging", inputs: { values: { environment: "prod", region: "us-east-1" } } });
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
  await eventually(() => expect(document.querySelector('button[aria-label="Edit deploy-staging"]')).toBeTruthy());

  // Open Edit dialog and save immediately while ListPipelines is still in flight.
  await click(dom, document.querySelector('button[aria-label="Edit deploy-staging"]'));
  await eventually(() => expect(document.querySelector("#automation-edit-prompt")).toBeTruthy());
  await setControlValue(document.querySelector("#automation-edit-prompt"), "Deploy staging build with smoke checks.");
  await submit(dom);

  await eventually(() => expect(updateCalls.length).toBe(1));
  expect(updateCalls[0]).toStrictEqual({
    name: "deploy-staging",
    spec: { repository: "owner/app", pipeline: "deploy", prompt: "Deploy staging build with smoke checks.", inputs: { environment: "staging", region: "us-east-1" } },
  });

  // Resolve pipelines and switch to a pipeline with no declared inputs -> inputs are filtered out.
  resolvePipelines();
  await eventually(() => expect(document.querySelector('[role="dialog"]')).toBe(null));
  await click(dom, document.querySelector('button[aria-label="Edit deploy-staging"]'));
  await eventually(() => expect(document.querySelector("#automation-edit-input-environment")).toBeTruthy());
  await setControlValue(document.querySelector("#automation-edit-pipeline"), "default");
  await eventually(() => expect(document.querySelector("#automation-edit-input-environment")).toBe(null));
  await submit(dom);

  await eventually(() => expect(updateCalls.length).toBe(2));
  expect("inputs" in updateCalls[1].spec).toBe(false);
});
