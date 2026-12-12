// The factory directory's changes not yet reloaded (#288): on every page of
// the Factory, which files changed, each one's diff, and for an admin Run eval,
// which tries them on past jobs, and Reload, which says what it applied.
import { expect, test } from "vitest";
import React, { type ReactElement } from "react";
import type { MessageInitShape } from "@bufbuild/protobuf";
import { AutomationsPage } from "@/automations/automations-page";
import { EvalsPage } from "@/evals/evals-page";
import { AgentsPage } from "@/factory/agents-page";
import { PipelinePage } from "@/factory/pipeline-page";
import { PipelinesPage } from "@/factory/pipelines-page";
import { AgentService, AutomationService, EvalService, FactoryFileChangeKind, InsightsService, PipelineService, pipelineSpec, SetupService, stats, UserRole, type GetFactoryChangesResponseSchema } from "./test-fixtures";
import { connectFailure, mockApi } from "./test-api";
import { buttonNamed, click, deferred, eventually, found, query, queryAll, render, setValue, visit } from "./test-dom";

type Changes = MessageInitShape<typeof GetFactoryChangesResponseSchema>;

const promptDiff = "--- live/prompts/plan.md\n+++ candidate/prompts/plan.md\n@@ -1 +1 @@\n-Write a plan.\n+Write a short plan.\n";
const edited: Changes = {
  files: [
    { path: "agents/review.md", kind: FactoryFileChangeKind.ADDED, diff: "--- live/agents/review.md\n+++ candidate/agents/review.md\n@@ -0,0 +1 @@\n+Review it.\n" },
    { path: "prompts/plan.md", kind: FactoryFileChangeKind.CHANGED, diff: promptDiff },
    { path: "skills/huge/SKILL.md", kind: FactoryFileChangeKind.CHANGED, tooLarge: true },
  ],
  pipelines: ["default"],
  candidate: "9b20e41c",
};

// serve answers the reads of every Factory page, with the factory directory's
// changes as changes() says at the time of the call.
function serve(changes: () => Changes | Response) {
  return mockApi()
    .on(PipelineService.method.listPipelines, () => ({ pipelines: [pipelineSpec({ name: "default" }), pipelineSpec({ name: "web" })], defaultPipeline: "default" }))
    .on(PipelineService.method.getFactoryChanges, changes)
    .on(AgentService.method.listAgents, () => ({ agents: [] }))
    .on(AutomationService.method.listAutomations, () => ({ automations: [] }))
    .on(SetupService.method.listRepositories, () => ({ repositories: [] }))
    .on(InsightsService.method.getStats, () => stats());
}

const banner = () => document.querySelector<HTMLElement>("[data-factory-changes]");
const shown = async (page: ReactElement) => {
  await render(page);
  await eventually(() => expect(query("h1")).toBeTruthy());
  await eventually(() => expect(document.querySelector("[data-factory-skeleton], [aria-busy='true']")).toBeNull());
};

test("each page of the Factory shows the changes, and a pipeline's page only those that touch it", async () => {
  serve(() => edited);
  const pages: [string, ReactElement][] = [
    ["Pipelines", React.createElement(PipelinesPage)],
    ["the default pipeline", React.createElement(PipelinePage, { name: "default" })],
    ["Agents", React.createElement(AgentsPage)],
    ["Automations", React.createElement(AutomationsPage)],
    ["Evals", React.createElement(EvalsPage)],
  ];
  for (const [name, page] of pages) {
    await render(page);
    await eventually(() => expect(banner(), `${name} shows the changes`).toBeTruthy());
    expect(query("p", found(banner())).textContent).toBe("3 factory files changed since the last reload");
    expect(queryAll("[aria-label='Changed files'] li", found(banner())).map(item => item.textContent)).toStrictEqual(["agents/review.md (added)", "prompts/plan.md", "skills/huge/SKILL.md"]);
  }
  await shown(React.createElement(PipelinePage, { name: "web" }));
  expect(banner(), "a change that does not touch web stays off its page").toBeNull();
});

test("View diff shows each file's diff from the live factory, or that it is too large", async () => {
  serve(() => edited);
  await render(React.createElement(PipelinesPage, { role: UserRole.VIEWER }));
  await eventually(() => expect(banner()).toBeTruthy());
  expect(queryAll("button", found(banner())).map(button => button.textContent), "a viewer reads the diff, and cannot reload").toStrictEqual(["View diff"]);
  await click(buttonNamed("View diff"));
  const dialog = query('[role="dialog"]');
  expect(query("h2", dialog).textContent).toBe("Factory changes");
  expect(queryAll("[data-factory-file]", dialog).map(file => [query("h3", file).textContent, file.querySelector("pre")?.textContent ?? query("p", file).textContent])).toStrictEqual([
    ["factory/agents/review.mdAdded", "--- live/agents/review.md\n+++ candidate/agents/review.md\n@@ -0,0 +1 @@\n+Review it.\n"],
    ["factory/prompts/plan.mdChanged", promptDiff],
    ["factory/skills/huge/SKILL.mdChanged", "This diff is too large to show here. Compare the file in the factory directory."],
  ]);
});

test("Reload applies the changes, refreshes the factory and says what it applied", async () => {
  let changes: Changes = edited;
  const answer = deferred();
  const api = serve(() => changes).on(PipelineService.method.reload, () => answer.promise);
  await render(React.createElement(PipelinesPage));
  await eventually(() => expect(banner()).toBeTruthy());
  const reads = api.calls(PipelineService.method.listPipelines).length;

  await click(buttonNamed("Reload"));
  expect(buttonNamed("Reloading").disabled, "a reload is sent once").toBe(true);
  changes = {};
  answer.resolve(new Response(JSON.stringify({ changed: ["prompt updated: plan.md", "agent added: review"], restartNeeded: ["server.listen"] }), { headers: { "Content-Type": "application/json" } }));
  await eventually(() => expect(banner()).toBeNull());
  expect(api.calls(PipelineService.method.listPipelines).length, "the pipelines are read again").toBeGreaterThan(reads);
  const outcome = query("[data-reload-outcome]");
  expect(outcome.getAttribute("data-andon"), "a setting that waits for a restart needs a person").toBe("attention");
  expect(queryAll("p, li", outcome).map(line => line.textContent)).toStrictEqual([
    "Reloaded. Runs queued from now on use these changes:",
    "prompt updated: plan.md",
    "agent added: review",
    "Restart the control plane to apply server.listen.",
  ]);
});

test("a reload that fails says why, and the changes stay", async () => {
  serve(() => edited).on(PipelineService.method.reload, () => connectFailure("invalid_argument", "pipeline default: agent \"review\" is not in agents/"));
  await render(React.createElement(PipelinesPage));
  await eventually(() => expect(banner()).toBeTruthy());
  await click(buttonNamed("Reload"));
  await eventually(() => expect(query("[data-slot='error-banner']").textContent).toBe("Couldn’t reload. Pipeline default: agent \"review\" is not in agents/."));
  expect(banner()).toBeTruthy();
  expect(document.querySelector("[data-reload-outcome]")).toBeNull();
});

test("files that do not load turn Run eval and Reload off and say why, and a split control plane says to restart", async () => {
  let changes: Changes = { ...edited, problem: "pipeline default: yaml: line 2: did not find expected key", pipelines: [], candidate: "" };
  serve(() => changes);
  await render(React.createElement(PipelinesPage));
  await eventually(() => expect(banner()).toBeTruthy());
  expect([buttonNamed("Run eval").disabled, buttonNamed("Reload").disabled]).toStrictEqual([true, true]);
  expect(query("[data-slot='problem']", found(banner())).textContent).toBe("These files don’t load, so they can’t be reloaded. Pipeline default: yaml: line 2: did not find expected key.");

  changes = { problem: "prompts/linked.md: prompts/linked.md must be a regular file under 1 MiB" };
  await render(React.createElement(AgentsPage));
  await eventually(() => expect(query("p", found(banner())).textContent).toBe("The factory directory doesn’t load"));
  expect(queryAll("button", found(banner())).map(button => button.textContent), "with no file to show there is no diff").toStrictEqual(["Run eval", "Reload"]);

  changes = { ...edited, restartToApply: true };
  await render(React.createElement(EvalsPage));
  await eventually(() => expect(banner()?.textContent).toContain("Restart them to apply the changes."));
  expect(queryAll("button", found(banner())).map(button => button.textContent)).toStrictEqual(["View diff"]);
});

test("Run eval replays the newest finished jobs of the touched pipelines, warns of real pull requests, and opens the eval it starts", async () => {
  const api = serve(() => ({ ...edited, pipelines: ["default", "web"] }))
    .on(EvalService.method.startEval, () => ({ eval: "9b20e41c", jobs: [{ originalJobId: "j_1", evalJobId: "j_2" }] }));
  visit("#/pipelines");
  await render(React.createElement(PipelinesPage));
  await eventually(() => expect(banner()).toBeTruthy());
  expect(queryAll("button", found(banner())).map(button => button.textContent)).toStrictEqual(["View diff", "Run eval", "Reload"]);

  await click(buttonNamed("Run eval"));
  const dialog = query("[data-run-eval]");
  expect(query("h2", dialog).textContent).toBe("Run eval");
  expect(query("form p", dialog).textContent).toBe("It replays the newest jobs that finished on default and web, the pipelines these changes touch.");
  expect(query("[data-slot='notice']", dialog).textContent).toBe("Each replay opens a real pull request on its repository. Jidoka closes it once the replay ends, never merges it, starts no linked job and tells no tracker.");
  const count = query<HTMLInputElement>("input", dialog);
  expect(count.value, "an eval replays 20 jobs unless asked").toBe("20");

  await setValue(count, "101");
  expect(buttonNamed("Start eval").disabled, "the control plane replays at most 100").toBe(true);
  await setValue(count, "5");
  await click(buttonNamed("Start eval"));
  await eventually(() => expect(window.location.hash).toBe("#/evals/9b20e41c"));
  expect(api.calls(EvalService.method.startEval).map(call => call.wire)).toStrictEqual([{ candidateOnDisk: true, count: 5 }]);
  expect(document.querySelector("[data-run-eval]"), "the dialog closes once the eval starts").toBeNull();
});

test("Run eval says why it cannot start: changes that touch no pipeline, or a refusal from the control plane", async () => {
  let changes: Changes = { ...edited, pipelines: [] };
  serve(() => changes).on(EvalService.method.startEval, () => connectFailure("failed_precondition", "there is no job to replay: no job of the pipelines the candidate factory changes (default) has finished after it got as far as a checkout"));
  await render(React.createElement(PipelinesPage));
  await eventually(() => expect(banner()).toBeTruthy());
  expect(buttonNamed("Run eval").disabled).toBe(true);
  expect(banner()?.textContent).toContain("These changes touch no pipeline, so an eval has no job to replay.");

  changes = edited;
  await render(React.createElement(AgentsPage));
  await eventually(() => expect(buttonNamed("Run eval").disabled).toBe(false));
  await click(buttonNamed("Run eval"));
  await click(buttonNamed("Start eval"));
  await eventually(() => expect(query("[data-run-eval] [data-slot='error-banner']").textContent).toBe("Couldn’t start the eval. There is no job to replay: no job of the pipelines the candidate factory changes (default) has finished after it got as far as a checkout."));
});

test("nothing shows while the directory matches the live factory, or when the control plane cannot say", async () => {
  let changes: Changes | Response = {};
  serve(() => changes);
  await shown(React.createElement(PipelinesPage));
  expect(banner()).toBeNull();
  changes = connectFailure("internal", "internal error");
  await shown(React.createElement(AgentsPage));
  expect(banner()).toBeNull();
});
