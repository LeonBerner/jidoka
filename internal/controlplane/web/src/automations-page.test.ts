import { expect, test } from "vitest";
import React from "react";
import type { DescMessage, DescMethodUnary } from "@bufbuild/protobuf";
import { AutomationsPage } from "@/automations/automations-page";
import { JobsPage } from "@/jobs/jobs-page";
import { automation, AutomationService, job, JobService, JobState, pipelineSpec, PipelineService, runner, SetupService, type Automation, type Pipeline } from "./test-fixtures";
import { connectFailure, mockApi } from "./test-api";
import { buttonNamed, click, deferred, eventually, query, queryAll, render, setValue, visit } from "./test-dom";

// serve answers the reads the Automations page makes from the state a test
// holds. The calls that change something are left to the test.
function serve({ automations = () => [], pipelines = [pipelineSpec({ name: "default" })], repositories = ["owner/app"] }: { automations?: () => Automation[]; pipelines?: Pipeline[]; repositories?: string[] }) {
  return mockApi()
    .on(SetupService.method.listRepositories, () => ({ repositories }))
    .on(PipelineService.method.listPipelines, () => ({ pipelines, defaultPipeline: "default" }))
    .on(AutomationService.method.listAutomations, () => ({ automations: automations() }));
}

const submit = () => click(query('[role="dialog"] button[type="submit"]'));

test("Jobs page shows only Board and List (Automations tab is removed)", async () => {
  visit("#/jobs");
  localStorage.setItem("jidoka-jobs-view", "automations");
  mockApi().on(JobService.method.listJobs, () => ({ doneTotal: 0, doneLimit: 20 }));

  await render(React.createElement(JobsPage, { runners: [], onSignedOut() {} }));

  await eventually(() => expect(document.querySelector('[aria-label="Show jobs as"]')).toBeTruthy());
  expect(queryAll(`[aria-label="Show jobs as"] button`).map(btn => btn.textContent)).toStrictEqual(["Board", "List"]);
  expect(document.querySelector("tr[data-automation]")).toBe(null);
});

test("Automations page lists file and UI automations, creates/edits/deletes, and runs with overrides opening the job", async () => {
  visit("#/automations");
  const now = Date.now();
  const updatedAt = new Date(now - 5 * 60 * 1000).toISOString();

  let automations: Automation[] = [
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

  let failNextRun = false;
  let runs = 0;
  const { createAutomation, updateAutomation, deleteAutomation, runAutomation } = AutomationService.method;
  const api = serve({
    automations: () => automations,
    pipelines: [pipelineSpec({ name: "default" }), pipelineSpec({ name: "neon" })],
    repositories: ["owner/app", "owner/api"],
  })
    .on(createAutomation, ({ name, spec }) => {
      automations = [...automations, automation({ name, spec, editable: true })];
      return { automation: { name } };
    })
    .on(updateAutomation, ({ name, spec }) => {
      automations = automations.map(item => (item.name === name ? automation({ name, spec, editable: true }) : item));
      return { automation: { name } };
    })
    .on(deleteAutomation, ({ name }) => {
      automations = automations.filter(item => item.name !== name);
      return {};
    })
    .on(runAutomation, () => {
      runs++;
      if (failNextRun) {
        failNextRun = false;
        return connectFailure("invalid_argument", "prompt cannot be empty");
      }
      return { job: { id: `t_run_${runs}`, state: JobState.QUEUED, repository: "owner/app", title: "nightly-review" }, created: true };
    });
  const wires = <I extends DescMessage>(method: DescMethodUnary<I>) => api.calls(method).map(call => call.wire);

  await render(React.createElement(AutomationsPage, { runners: [runner({ name: "vm-runner", lastContact: new Date().toISOString(), harnesses: ["steps", "claude", "codex"] })], onSignedOut() {} }));

  await eventually(() => expect(document.querySelectorAll("tr[data-automation]").length).toBe(2));
  expect(query("h1").textContent).toBe("Automations");

  const rows = queryAll("tr[data-automation]");
  // Row 0: file-based scheduled automation (no Edit/Delete buttons).
  expect(rows[0].textContent).toMatch(/nightly-review/);
  expect(rows[0].textContent).toMatch(/File/);
  expect(rows[0].textContent).toMatch(/0 9 \* \* 1-5/);
  expect(rows[0].textContent).toMatch(/Done/);
  expect(query("a[data-last-run]", rows[0]).getAttribute("href")).toBe("#/jobs/t_last1");
  expect(rows[0].querySelector('button[aria-label="Edit nightly-review"]')).toBe(null);

  // Row 1: UI-managed manual automation with Codex override.
  expect(rows[1].textContent).toMatch(/manual-codex-audit/);
  expect(rows[1].textContent).toMatch(/Codex.*gpt-5-codex/);
  expect(rows[1].textContent).toMatch(/Manual/);
  expect(rows[1].querySelector('button[aria-label="Edit manual-codex-audit"]')).toBeTruthy();
  expect(rows[1].querySelector('button[aria-label="Delete manual-codex-audit"]')).toBeTruthy();

  // Create a new manual automation via the dialog.
  await click(buttonNamed("New automation"));
  await eventually(() => expect(document.querySelector("#automation-edit-name")).toBeTruthy());
  await setValue(query("#automation-edit-name"), "quick-lint");
  await setValue(query("#automation-edit-harness"), "codex");
  await setValue(query("#automation-edit-model"), "gpt-5.3-codex");
  await setValue(query("#automation-edit-prompt"), "Fix lint issues.");
  await submit();

  await eventually(() => expect(wires(createAutomation).length).toBe(1));
  expect(wires(createAutomation)[0]).toStrictEqual({
    name: "quick-lint",
    spec: { repository: "owner/app", pipeline: "default", harness: "codex", model: "gpt-5.3-codex", prompt: "Fix lint issues." },
  });
  await eventually(() => expect(document.querySelectorAll("tr[data-automation]").length).toBe(3));

  // Click Run on nightly-review -> opens modal pre-filled; submit as-is -> navigates to normal job route.
  const firstRunButton = query('button[aria-label="Run nightly-review"]');
  await click(firstRunButton);
  await eventually(() => expect(document.querySelector("#automation-run-prompt")).toBeTruthy());
  expect(query<HTMLTextAreaElement>("#automation-run-prompt").value).toBe("Review open pull requests and summarize blockers.");

  await submit();
  await eventually(() => expect(wires(runAutomation).length).toBe(1));
  expect(wires(runAutomation)[0], "a run left as saved overrides nothing").toStrictEqual({ name: "nightly-review" });
  expect(window.location.hash).toBe("#/jobs/t_run_1");

  // Reopen Run, override repo + pipeline + harness + model + prompt, verify Reset and submit override.
  window.location.hash = "#/automations";
  await click(firstRunButton);
  await eventually(() => expect(document.querySelector("#automation-run-harness")).toBeTruthy());
  await setValue(query("#automation-run-repo"), "owner/api");
  await setValue(query("#automation-run-pipeline"), "neon");
  await setValue(query("#automation-run-harness"), "codex");
  await setValue(query("#automation-run-model"), "gpt-5-codex");
  await setValue(query("#automation-run-prompt"), "Focus only on security PRs.");
  expect(query(`[role="dialog"]`).textContent).toMatch(/Edited for this run/);

  // Error keeps dialog open; retry succeeds and opens the job.
  failNextRun = true;
  await submit();
  await eventually(() => expect(document.querySelector('[role="dialog"] [role="alert"]')?.textContent || "").toMatch(/prompt cannot be empty/));

  await submit();
  await eventually(() => expect(wires(runAutomation).length).toBe(3));
  expect(wires(runAutomation)[2]).toStrictEqual({
    name: "nightly-review",
    repository: "owner/api",
    pipeline: "neon",
    harness: "codex",
    model: "gpt-5-codex",
    prompt: "Focus only on security PRs.",
  });
  expect(window.location.hash).toBe("#/jobs/t_run_3");

  // Edit UI-managed automation and verify runs_on labels are preserved on update.
  await click(query('button[aria-label="Edit manual-codex-audit"]'));
  await eventually(() => expect(document.querySelector("#automation-edit-prompt")).toBeTruthy());
  await setValue(query("#automation-edit-prompt"), "Audit outdated and vulnerable dependencies.");
  await submit();
  await eventually(() => expect(wires(updateAutomation).length).toBe(1));
  expect(wires(updateAutomation)[0]).toStrictEqual({
    name: "manual-codex-audit",
    spec: { repository: "owner/api", pipeline: "default", harness: "codex", model: "gpt-5-codex", prompt: "Audit outdated and vulnerable dependencies.", runsOn: ["gpu", "vpc"] },
  });

  // Delete UI-managed automation with inline confirmation.
  await click(query('button[aria-label="Delete manual-codex-audit"]'));
  await click(buttonNamed("Delete", query('tr[data-automation="manual-codex-audit"]')));
  await eventually(() => expect(wires(deleteAutomation)).toStrictEqual([{ name: "manual-codex-audit" }]));
});

test("Automations empty state offers New automation and documents factory/automations/", async () => {
  visit("#/automations");
  serve({});
  await render(React.createElement(AutomationsPage, { runners: [], onSignedOut() {} }));

  await eventually(() => expect(document.querySelector('[data-slot="empty-state"]')).toBeTruthy());
  const text = query('[data-slot="empty-state"]').textContent;
  expect(text).toMatch(/No automations yet/);
  expect(text).toMatch(/factory\/automations\//);
  expect(document.querySelector("tr[data-automation]")).toBe(null);
});

const deploy = pipelineSpec({
  name: "deploy",
  inputs: [{ name: "environment", description: "Target environment" }, { name: "region", description: "Cloud region", defaultValue: "us-east-1" }],
});

test("Automations dialogs edit and override pipeline inputs when the selected pipeline declares them", async () => {
  visit("#/automations");
  let automations: Automation[] = [];
  const { createAutomation, runAutomation } = AutomationService.method;
  const api = serve({ automations: () => automations, pipelines: [pipelineSpec({ name: "default" }), deploy] })
    .on(createAutomation, ({ name, spec }) => {
      automations = [...automations, automation({ name, spec, editable: true })];
      return { automation: { name } };
    })
    .on(runAutomation, () => ({ job: { id: "t_deploy_run", state: JobState.QUEUED }, created: true }));
  await render(React.createElement(AutomationsPage, { runners: [], onSignedOut() {} }));
  await eventually(() => expect(document.querySelector('[data-slot="empty-state"]')).toBeTruthy());

  // Create automation with deploy pipeline -> inputs render and save in the request.
  await click(buttonNamed("New automation"));
  await eventually(() => expect(document.querySelector("#automation-edit-pipeline")).toBeTruthy());
  await setValue(query("#automation-edit-name"), "deploy-staging");
  await setValue(query("#automation-edit-pipeline"), "deploy");
  await eventually(() => expect(document.querySelector("#automation-edit-input-environment")).toBeTruthy());
  expect(query<HTMLInputElement>("#automation-edit-input-region").value).toBe("us-east-1");
  await setValue(query("#automation-edit-prompt"), "Deploy staging build.");
  expect(query<HTMLButtonElement>('[role="dialog"] button[type="submit"]').disabled).toBe(true);
  await setValue(query("#automation-edit-input-environment"), "staging");
  expect(query<HTMLButtonElement>('[role="dialog"] button[type="submit"]').disabled).toBe(false);
  await submit();

  await eventually(() => expect(api.calls(createAutomation).length).toBe(1));
  const [created] = api.calls(createAutomation);
  expect(created.request.spec?.pipeline).toBe("deploy");
  expect(created.request.spec?.inputs).toStrictEqual({ environment: "staging", region: "us-east-1" });

  // Open Run dialog, override environment -> sends an inputs override.
  await eventually(() => expect(document.querySelector('button[aria-label="Run deploy-staging"]')).toBeTruthy());
  await click(query('button[aria-label="Run deploy-staging"]'));
  await eventually(() => expect(document.querySelector("#automation-run-input-environment")).toBeTruthy());
  expect(query<HTMLInputElement>("#automation-run-input-environment").value).toBe("staging");
  await setValue(query("#automation-run-input-environment"), "prod");
  expect(query(`[role="dialog"]`).textContent).toMatch(/Edited for this run/);
  await submit();
  await eventually(() => expect(api.calls(runAutomation).length).toBe(1));
  expect(api.calls(runAutomation)[0].wire).toStrictEqual({ name: "deploy-staging", inputs: { values: { environment: "prod", region: "us-east-1" } } });
});

test("Editing an automation preserves saved inputs when saved before pipeline metadata loads", async () => {
  visit("#/automations");
  const pipelinesPending = deferred<void>();
  const automations = [
    automation({
      name: "deploy-staging",
      spec: { repository: "owner/app", pipeline: "deploy", prompt: "Deploy staging build.", inputs: { environment: "staging", region: "us-east-1" } },
      editable: true,
    }),
  ];
  const pipelines = [pipelineSpec({ name: "default" }), deploy];
  const { updateAutomation } = AutomationService.method;
  const api = serve({ automations: () => automations, pipelines })
    .on(PipelineService.method.listPipelines, async () => {
      await pipelinesPending.promise;
      return { pipelines, defaultPipeline: "default" };
    })
    .on(updateAutomation, ({ name }) => ({ automation: { name } }));
  await render(React.createElement(AutomationsPage, { runners: [], onSignedOut() {} }));
  await eventually(() => expect(document.querySelector('button[aria-label="Edit deploy-staging"]')).toBeTruthy());

  // Open Edit dialog and save immediately while ListPipelines is still in flight.
  await click(query('button[aria-label="Edit deploy-staging"]'));
  await eventually(() => expect(document.querySelector("#automation-edit-prompt")).toBeTruthy());
  await setValue(query("#automation-edit-prompt"), "Deploy staging build with smoke checks.");
  await submit();

  await eventually(() => expect(api.calls(updateAutomation).length).toBe(1));
  expect(api.calls(updateAutomation)[0].wire).toStrictEqual({
    name: "deploy-staging",
    spec: { repository: "owner/app", pipeline: "deploy", prompt: "Deploy staging build with smoke checks.", inputs: { environment: "staging", region: "us-east-1" } },
  });

  // Resolve pipelines and switch to a pipeline with no declared inputs -> inputs are filtered out.
  pipelinesPending.resolve();
  await eventually(() => expect(document.querySelector('[role="dialog"]')).toBe(null));
  await click(query('button[aria-label="Edit deploy-staging"]'));
  await eventually(() => expect(document.querySelector("#automation-edit-input-environment")).toBeTruthy());
  await setValue(query("#automation-edit-pipeline"), "default");
  await eventually(() => expect(document.querySelector("#automation-edit-input-environment")).toBe(null));
  await submit();

  await eventually(() => expect(api.calls(updateAutomation).length).toBe(2));
  expect(api.calls(updateAutomation)[1].wire.spec).not.toHaveProperty("inputs");
});
