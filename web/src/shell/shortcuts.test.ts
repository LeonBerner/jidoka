import { expect, onTestFinished, test } from "vitest";
import * as c from "@/testing/fixtures";
import { mockApi } from "@/testing/api";
import { buttonNamed, click, eventually, focus, openApp, press, query } from "@/testing/dom";

test("global n shortcut navigates to #/new outside inputs/modals and ignores inputs, modifiers, modals, and viewers", async () => {
  mockApi()
    .on(c.IdentityService.method.getAuthStatus, () => c.authStatus())
    .on(c.IdentityService.method.getMe, () => c.me())
    .on(c.SetupService.method.getSetup, () => c.getSetup())
    .on(c.RunnerService.method.listRunners, () => ({ runners: [], queue: { waiting: 0 } }))
    .on(c.JobService.method.listJobs, () => ({ doneTotal: 0 }))
    .on(c.SetupService.method.listRepositories, () => c.listRepositories(["owner/repo"]))
    .on(c.PipelineService.method.listPipelines, () => ({ defaultPipeline: "coding", pipelines: [{ name: "coding", description: "Implement.", steps: [{ name: "checkout", agents: [] }] }] }))
    .on(c.AgentService.method.listAgents, () => ({ agents: [] }))
    .on(c.AutomationService.method.listAutomations, () => ({ automations: [] }))
    .on(c.JobService.method.getJob, () => ({ job: c.job({ id: "j_1", title: "Sample", state: c.JobState.DONE, repository: "owner/repo", pipeline: "coding", createdBy: "alice", createdAt: Date.now(), updatedAt: Date.now() }) }));
  await openApp("#/jobs");
  await eventually(() => expect(query("h1").textContent).toBe("Jobs"));

  for (const mod of [{ ctrlKey: true }, { metaKey: true }, { altKey: true }]) {
    await press(document.body, "n", mod);
    expect(window.location.hash).toBe("#/jobs");
  }

  const searchInput = document.querySelector("input");
  if (searchInput) {
    await focus(searchInput);
    await press(searchInput, "n");
    expect(window.location.hash).toBe("#/jobs");
    searchInput.blur();
  }

  const ta = document.createElement("textarea");
  document.body.appendChild(ta);
  await focus(ta);
  await press(ta, "n");
  expect(window.location.hash).toBe("#/jobs");
  ta.remove();

  window.location.hash = "#/automations";
  await eventually(() => expect(query("h1").textContent).toBe("Automations"));
  await click(buttonNamed("New automation"));
  await eventually(() => query('[role="dialog"]'));
  await press(document.body, "n");
  expect(window.location.hash, "n must not hijack while modal dialog is open").toBe("#/automations");
  await click(query('[role="dialog"] button[aria-label="Close"]'));
  await eventually(() => expect(document.querySelector('[role="dialog"]')).toBe(null));

  await press(document.body, "n");
  await eventually(() => expect(window.location.hash).toBe("#/new"));
  await eventually(() => expect(query("h1").textContent).toBe("New job"));
});

test("global n shortcut does nothing for viewer role", async () => {
  mockApi()
    .on(c.IdentityService.method.getAuthStatus, () => c.authStatus())
    .on(c.IdentityService.method.getMe, () => c.me({ role: c.UserRole.VIEWER, tokenName: "obs" }))
    .on(c.RunnerService.method.listRunners, () => ({ runners: [], queue: { waiting: 0 } }));
  await openApp("#/runners");

  await eventually(() => expect(query("h1").textContent).toBe("Runners"));
  await press(document.body, "n");
  expect(window.location.hash, "viewer pressing n must not navigate to #/new").toBe("#/runners");
});

test("global n shortcut does nothing when signed out", async () => {
  mockApi().on(c.IdentityService.method.getAuthStatus, () => c.authStatus({ authenticated: false }));
  await openApp("#/jobs");

  await eventually(() => query("#token"));
  await press(document.body, "n");
  expect(window.location.hash, "signed-out user pressing n must not navigate to #/new").toBe("#/jobs");
});

test("[ hides the sidebar and shows it again, as its button does, but not while typing", async () => {
  mockApi()
    .on(c.IdentityService.method.getAuthStatus, () => c.authStatus())
    .on(c.IdentityService.method.getMe, () => c.me())
    .on(c.SetupService.method.getSetup, () => c.getSetup())
    .on(c.RunnerService.method.listRunners, () => ({ runners: [], queue: { waiting: 0 } }))
    .on(c.JobService.method.listJobs, () => ({ doneTotal: 0 }));
  await openApp("#/jobs");
  await eventually(() => expect(query("h1").textContent).toBe("Jobs"));
  const sidebar = () => document.querySelector("[data-sidebar]");
  const toggle = () => query('button[aria-keyshortcuts="["]');
  expect(sidebar()).toBeTruthy();
  expect(toggle().getAttribute("aria-label")).toBe("Hide sidebar");

  await press(document.body, "[");
  expect(sidebar(), "[ hides the sidebar").toBe(null);
  expect(toggle().getAttribute("aria-label")).toBe("Show sidebar");
  await press(document.body, "[");
  expect(sidebar(), "[ again shows it").toBeTruthy();

  const field = document.createElement("textarea");
  document.body.appendChild(field);
  onTestFinished(() => field.remove());
  await focus(field);
  await press(field, "[");
  expect(sidebar(), "[ in a text field is typing").toBeTruthy();
  field.blur();

  await click(toggle());
  expect(sidebar(), "the button hides it").toBe(null);
  await click(toggle());
  expect(sidebar(), "and shows it").toBeTruthy();
});
