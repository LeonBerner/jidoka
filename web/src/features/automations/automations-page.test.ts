import { expect, test } from "vitest";
import React, { act } from "react";
import type { DescMessage, DescMethodUnary } from "@bufbuild/protobuf";
import { AutomationsPage } from "./automations-page";
import * as c from "@/testing/fixtures";
import { automation, job, JobState, pipelineSpec, runner, type Automation, type Pipeline } from "@/testing/fixtures";
import { connectFailure, mockApi } from "@/testing/api";
import { buttonNamed, click, deferred, eventually, query, queryAll, render, setValue, visit } from "@/testing/dom";

function serve({ automations = () => [], pipelines = [pipelineSpec({ name: "default" })], repositories = ["owner/app"] }: { automations?: () => Automation[]; pipelines?: Pipeline[]; repositories?: string[] }) {
  return mockApi()
    .on(SetupService.method.listRepositories, () => ({ repositories }))
    .on(PipelineService.method.listPipelines, () => ({ pipelines, defaultPipeline: "default" }))
    .on(AutomationService.method.listAutomations, () => ({ automations: automations() }));
}

const submit = () => click(query('[role="dialog"] button[type="submit"]'));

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
      lastJob: { job: job({ id: "j_last1", state: JobState.DONE, repository: "owner/app", pipeline: "default", title: "nightly-review", createdAt: updatedAt, updatedAt }), outcome: "Reviewed 2 PRs." },
    }),
    automation({
      name: "manual-codex-audit",
      spec: { repository: "owner/api", pipeline: "default", options: { harness: "codex", model: "gpt-5-codex" }, runsOn: ["gpu", "vpc"], prompt: "Audit outdated dependencies." },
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
      return { job: { id: `j_run_${runs}`, state: JobState.QUEUED, repository: "owner/app", title: "nightly-review" }, created: true };
    });
  const wires = <I extends DescMessage>(method: DescMethodUnary<I>) => api.calls(method).map(call => call.wire);

  await render(React.createElement(AutomationsPage, { runners: [runner({ name: "vm-runner", lastContact: new Date().toISOString(), online: true, harnesses: ["steps", "claude", "codex"] })] }));

  await eventually(() => expect(document.querySelectorAll("tr[data-automation]").length).toBe(2));
  expect(query("h1").textContent).toBe("Automations");

  const rows = queryAll("tr[data-automation]");
  expect(rows[0].textContent).toMatch(/nightly-review/);
  expect(rows[0].textContent).toMatch(/File/);
  expect(rows[0].textContent).toMatch(/0 9 \* \* 1-5/);
  expect(rows[0].textContent).toMatch(/Done/);
  expect(query("a[data-last-run]", rows[0]).getAttribute("href")).toBe("#/jobs/j_last1");
  expect(rows[0].querySelector('button[aria-label="Edit nightly-review"]')).toBe(null);

  expect(rows[1].textContent).toMatch(/manual-codex-audit/);
  expect(rows[1].textContent).toMatch(/Codex.*gpt-5-codex/);
  expect(rows[1].textContent).toMatch(/Manual/);
  expect(rows[1].querySelector('button[aria-label="Edit manual-codex-audit"]')).toBeTruthy();
  expect(rows[1].querySelector('button[aria-label="Delete manual-codex-audit"]')).toBeTruthy();

  await click(buttonNamed("New automation"));
  await eventually(() => expect(document.querySelector("#automation-edit-name")).toBeTruthy());
  await setValue(query("#automation-edit-name"), "quick-lint");
  await setValue(query("#automation-edit-harness"), "codex");
  await setValue(query("#automation-edit-model"), "gpt-5.3-codex");
  await setValue(query("#automation-edit-prompt"), "Fix lint issues.");
  await setValue(query("#automation-edit-budget-tokens"), "300000");
  await setValue(query("#automation-edit-daily-budget-usd"), "20");
  await submit();

  await eventually(() => expect(wires(createAutomation).length).toBe(1));
  expect(wires(createAutomation)[0]).toStrictEqual({
    name: "quick-lint",
    spec: { repository: "owner/app", pipeline: "default", options: { harness: "codex", model: "gpt-5.3-codex" }, prompt: "Fix lint issues.", budget: { tokens: "300000" }, dailyBudget: { usd: 20 } },
  });
  await eventually(() => expect(document.querySelectorAll("tr[data-automation]").length).toBe(3));

  const firstRunButton = query('button[aria-label="Run nightly-review"]');
  await click(firstRunButton);
  await eventually(() => expect(document.querySelector("#automation-run-prompt")).toBeTruthy());
  expect(query<HTMLTextAreaElement>("#automation-run-prompt").value).toBe("Review open pull requests and summarize blockers.");

  await submit();
  await eventually(() => expect(wires(runAutomation).length).toBe(1));
  expect(wires(runAutomation)[0], "a run left as saved overrides nothing").toStrictEqual({ name: "nightly-review" });
  expect(window.location.hash).toBe("#/jobs/j_run_1");

  window.location.hash = "#/automations";
  await click(firstRunButton);
  await eventually(() => expect(document.querySelector("#automation-run-harness")).toBeTruthy());
  await setValue(query("#automation-run-repo"), "owner/api");
  await setValue(query("#automation-run-pipeline"), "neon");
  await setValue(query("#automation-run-harness"), "codex");
  await setValue(query("#automation-run-model"), "gpt-5-codex");
  await setValue(query("#automation-run-prompt"), "Focus only on security PRs.");
  expect(query(`[role="dialog"]`).textContent).toMatch(/Edited for this run/);

  failNextRun = true;
  await submit();
  await eventually(() => expect(document.querySelector('[role="dialog"] [role="alert"]')?.textContent || "").toMatch(/Prompt cannot be empty\./));

  await submit();
  await eventually(() => expect(wires(runAutomation).length).toBe(3));
  expect(wires(runAutomation)[2]).toStrictEqual({
    name: "nightly-review",
    repository: "owner/api",
    pipeline: "neon",
    options: { harness: "codex", model: "gpt-5-codex" },
    prompt: "Focus only on security PRs.",
  });
  expect(window.location.hash).toBe("#/jobs/j_run_3");

  await click(query('button[aria-label="Edit manual-codex-audit"]'));
  await eventually(() => expect(document.querySelector("#automation-edit-prompt")).toBeTruthy());
  await setValue(query("#automation-edit-prompt"), "Audit outdated and vulnerable dependencies.");
  await submit();
  await eventually(() => expect(wires(updateAutomation).length).toBe(1));
  expect(wires(updateAutomation)[0]).toStrictEqual({
    name: "manual-codex-audit",
    spec: { repository: "owner/api", pipeline: "default", options: { harness: "codex", model: "gpt-5-codex" }, prompt: "Audit outdated and vulnerable dependencies.", runsOn: ["gpu", "vpc"] },
  });

  await click(query('button[aria-label="Delete manual-codex-audit"]'));
  await click(buttonNamed("Delete", query('tr[data-automation="manual-codex-audit"]')));
  await eventually(() => expect(wires(deleteAutomation)).toStrictEqual([{ name: "manual-codex-audit" }]));
});

test("Automations empty state offers New automation and documents factory/automations/", async () => {
  visit("#/automations");
  serve({});
  await render(React.createElement(AutomationsPage, { runners: [] }));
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
    .on(runAutomation, () => ({ job: { id: "j_deploy_run", state: JobState.QUEUED }, created: true }));
  await render(React.createElement(AutomationsPage, { runners: [] }));
  await eventually(() => expect(document.querySelector('[data-slot="empty-state"]')).toBeTruthy());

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
  await render(React.createElement(AutomationsPage, { runners: [] }));
  await eventually(() => expect(document.querySelector('button[aria-label="Edit deploy-staging"]')).toBeTruthy());

  await click(query('button[aria-label="Edit deploy-staging"]'));
  await eventually(() => expect(document.querySelector("#automation-edit-prompt")).toBeTruthy());
  await setValue(query("#automation-edit-prompt"), "Deploy staging build with smoke checks.");
  await submit();

  await eventually(() => expect(api.calls(updateAutomation).length).toBe(1));
  expect(api.calls(updateAutomation)[0].wire).toStrictEqual({
    name: "deploy-staging",
    spec: { repository: "owner/app", pipeline: "deploy", prompt: "Deploy staging build with smoke checks.", inputs: { environment: "staging", region: "us-east-1" } },
  });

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

test("Automations says why its list did not load, and Retry loads it", async () => {
  let calls = 0;
  mockApi().on(c.AutomationService.method.listAutomations, () => {
    calls += 1;
    if (calls === 1) return connectFailure("internal", "automations fetch failed");
    return {};
  });

  await render(React.createElement(AutomationsPage, { runners: [] }));
  await eventually(() => expect(document.querySelector('[data-page="automations"] [data-slot="error-banner"][role="alert"]')?.textContent || "").toMatch(/automations fetch failed/));
  await click(query("[data-slot=\"error-banner\"] button"));
  await eventually(() => expect(document.querySelector("[data-slot=\"error-banner\"]")).toBe(null));
});

const { AutomationService, PipelineService, SetupService } = c;

function automationsApi() {
  const options = { held: deferred<void>(), failing: true };
  const nightlyAudit = c.automation({
    name: "nightly-audit",
    spec: { repository: "owner/app", pipeline: "default", schedule: "0 9 * * 1-5", timezone: "UTC", prompt: "Audit dependencies." },
    editable: true,
  });
  mockApi()
    .on(AutomationService.method.listAutomations, () => c.listAutomations([nightlyAudit]))
    .on(SetupService.method.listRepositories, async () => {
      await options.held.promise;
      return options.failing ? connectFailure("internal", "repositories unavailable") : { repositories: ["owner/app", "owner/api"] };
    })
    .on(PipelineService.method.listPipelines, async () => {
      await options.held.promise;
      return options.failing ? connectFailure("internal", "pipelines unavailable") : { defaultPipeline: "default", pipelines: [{ name: "default" }, { name: "neon" }] };
    });
  return options;
}

test("RunAutomationDialog shows loading status on a cold open, surfaces a load error with Retry, and retries cleanly", async () => {
  const options = automationsApi();
  await render(React.createElement(AutomationsPage, { runners: [] }));
  await eventually(() => expect(document.querySelectorAll("tr[data-automation]").length).toBe(1));

  await click(query('button[aria-label="Run nightly-audit"]'));
  expect(document.querySelector('[role="dialog"] [role="status"]')).toBeTruthy();
  await act(async () => options.held.resolve());
  await eventually(() => expect(document.querySelector('[role="dialog"] [data-slot="error-banner"][role="alert"]')?.textContent || "").toMatch(/repositories unavailable|pipelines unavailable/));

  options.failing = false;
  options.held = deferred<void>();
  await click(query('[role="dialog"] [data-slot="error-banner"] button'));
  await act(async () => options.held.resolve());
  await eventually(() => expect(document.querySelector('[role="dialog"] [data-slot="error-banner"]')).toBe(null));
  expect(document.querySelectorAll("#automation-run-repo option").length).toBe(2);
});

test("Automations renders list skeleton and shows option loading + retryable errors in the Editor dialog, and a reopened dialog starts from what it loaded", async () => {
  const list = deferred<c.ListAutomationsResponse>();
  let editorOptions = deferred<void>();
  let failOptions = true;
  const nightlyAudit = c.automation({
    name: "nightly-audit",
    spec: { repository: "owner/app", pipeline: "default", schedule: "0 9 * * 1-5", timezone: "UTC", prompt: "Audit dependencies." },
    editable: true,
  });
  mockApi()
    .on(AutomationService.method.listAutomations, () => list.promise)
    .on(SetupService.method.listRepositories, async () => {
      await editorOptions.promise;
      return failOptions ? connectFailure("internal", "repositories unavailable") : { repositories: ["owner/app", "owner/api"] };
    })
    .on(PipelineService.method.listPipelines, async () => {
      await editorOptions.promise;
      return failOptions ? connectFailure("internal", "pipelines unavailable") : { defaultPipeline: "default", pipelines: [{ name: "default" }, { name: "neon" }] };
    });

  await render(React.createElement(AutomationsPage, { runners: [] }));

  expect(document.querySelector("[data-automations-skeleton][role='status'][aria-busy='true']")).toBeTruthy();
  expect(document.querySelectorAll("[data-automations-skeleton] table [data-skeleton-row]").length).toBe(4);
  expect(document.querySelector("p.page-note[role='status']")).toBe(null);

  await act(async () => list.resolve(c.listAutomations([nightlyAudit])));
  await eventually(() => expect(document.querySelectorAll("tr[data-automation]").length).toBe(1));
  expect(document.querySelector("[data-automations-skeleton]")).toBe(null);

  await click(buttonNamed("New automation", query("header")));
  expect(document.querySelector('[role="dialog"] [role="status"]')).toBeTruthy();
  expect(document.querySelectorAll('[role="dialog"] [data-slot="skeleton"]').length).toBe(2);

  await act(async () => editorOptions.resolve());
  await eventually(() => expect(document.querySelector('[role="dialog"] [data-slot="error-banner"][role="alert"]')?.textContent || "").toMatch(/repositories unavailable|pipelines unavailable/));
  expect(document.querySelector('[role="dialog"] [role="status"]')).toBe(null);

  failOptions = false;
  editorOptions = deferred<void>();
  await click(query('[role="dialog"] [data-slot="error-banner"] button'));
  await act(async () => editorOptions.resolve());
  await eventually(() => expect(document.querySelector("#automation-edit-repo")).toBeTruthy());
  expect(document.querySelector('[role="dialog"] [data-slot="error-banner"]')).toBe(null);
  await click(query('[role="dialog"] button[aria-label="Close"]'));

  failOptions = true;
  editorOptions = deferred<void>();
  await click(query('button[aria-label="Run nightly-audit"]'));
  expect(document.querySelector('[role="dialog"] [role="status"]'), "the choices are already cached").toBe(null);
  expect(document.querySelectorAll("#automation-run-repo option").length, "so the form is filled at once").toBe(2);
  await act(async () => editorOptions.resolve());
  await eventually(() => expect(document.querySelector('[role="dialog"] [data-slot="error-banner"][role="alert"]')?.textContent || "").toMatch(/repositories unavailable|pipelines unavailable/));
  expect(document.querySelectorAll("#automation-run-repo option").length, "the failed refresh leaves the choices in place").toBe(2);

  failOptions = false;
  editorOptions = deferred<void>();
  await click(query('[role="dialog"] [data-slot="error-banner"] button'));
  await act(async () => editorOptions.resolve());
  await eventually(() => expect(document.querySelector('[role="dialog"] [data-slot="error-banner"]')).toBe(null));
  expect(document.querySelectorAll("#automation-run-repo option").length).toBe(2);
});
