import { expect, test } from "vitest";
import { act } from "react";
import type { DescMessage, DescMethodUnary } from "@bufbuild/protobuf";

import { loadScenario, respond } from "../e2e/fixtures.js";
import { navHref, navigation } from "./routes";
import * as c from "./test-fixtures";
import { connectFailure, listJobsFrom, mockApi, type Handler } from "./test-api";
import { buttonNamed, click, deferred, eventually, found, hover, navigate, openApp, query, queryAll, setValue } from "./test-dom";

test("sign in, find a job, then read what its steps printed", async () => {
  let signedIn = false;
  const now = new Date().toISOString();
  const { IdentityService, InsightsService, JobService, PipelineService, RunnerService, RunService, SetupService, AgentService } = c;
  const { JobState, RunState, StepState, HistoryKind, PullRequestState } = c;
  const done = c.job({ id: "j_new", state: JobState.DONE, repository: "owner/repo", pipeline: "coding", pullRequest: { number: 44, url: "https://github.com/owner/repo/pull/44", state: PullRequestState.OPEN }, title: "Center the toasts", createdBy: "alice", createdAt: now, updatedAt: now });
  const older = c.create(c.JobSchema, { ...done, id: "j_old", title: "An older job", pullRequest: undefined, createdAt: c.at("2026-11-01T00:00:00Z") });
  const run = c.run({
    id: "run_1", runner: "runner-1", state: RunState.FAILED, startedAt: now, endedAt: now,
    steps: [{ name: "checkout", state: StepState.SUCCEEDED, duration: 5088 }, { name: "test", state: StepState.FAILED, duration: 900, error: "command exited with status 1" }, { name: "publish", state: StepState.SKIPPED }],
  });
  const events = [c.stepStarted("checkout", now), c.processOutput("Cloning into 'repo'\n"), c.stepStarted("test", now), c.processOutput("FAIL tests/styles.test.ts\n")];
  const oldJob = deferred<void>();
  let heldRun: PromiseWithResolvers<void> | undefined;

  const api = mockApi()
    .on(IdentityService.method.getAuthStatus, () => c.authStatus({ authenticated: signedIn }))
    .on(IdentityService.method.signIn, ({ token }) => {
      if (token !== "good") return connectFailure("unauthenticated", "invalid token");
      signedIn = true;
      return { tokenName: "alice" };
    });
  // Everything else needs someone signed in.
  const whenSignedIn = <I extends DescMessage, O extends DescMessage>(method: DescMethodUnary<I, O>, handler: Handler<I, O>) =>
    api.on(method, (request, call) => (signedIn ? handler(request, call) : connectFailure("unauthenticated", "a token is required")));
  whenSignedIn(IdentityService.method.getMe, () => c.me());
  whenSignedIn(SetupService.method.getSetup, () => c.getSetup());
  whenSignedIn(SetupService.method.listRepositories, () => c.listRepositories(["owner/repo"]));
  whenSignedIn(JobService.method.listJobs, listJobsFrom([older, done]));
  whenSignedIn(JobService.method.rerunJob, () => ({ job: c.create(c.JobSchema, { ...done, state: JobState.QUEUED }) }));
  whenSignedIn(InsightsService.method.getStats, ({ days }) => {
    const daily = Array.from({ length: days }, (_, index) => ({ day: `2026-11-${String(index + 1).padStart(2, "0")}`, jobs: 1, succeeded: index % 2, failed: 1, cancelled: 0, opened: 2, merged: index % 2, steps: { implement: 2, review: 1, lint: index % 2 } }));
    const jobs = { total: 3, active: 1, done: 1, failed: 1, cancelled: 0 };
    const group = { name: "coding", jobs, runTime: 90000 };
    return c.stats({ days, jobs, runs: { total: 4, succeeded: 3, failed: 1, cancelled: 0 }, successRate: 0.75, runTime: { median: 90000, p90: 300000 }, waitTime: { median: 2000, p90: 9000 }, tokens: 12345, costUsd: 1.5, daily, byPipeline: [group], byRepository: [{ ...group, name: "owner/repo" }],
      pullRequests: { opened: 6, merged: 3, mergeRate: 0.5 }, steps: ["implement", "review", "lint"],
      cycle: { merged: 3, reviewed: 2, toMerge: { median: 7_200_000, p90: 10_800_000 }, toPullRequest: { median: 1_800_000, p90: 2_400_000 }, toReview: { median: 3_600_000, p90: 3_600_000 } },
      touches: { replies: 2, reruns: 1, reviews: 1, perPullRequest: 4 / 3 } });
  });
  whenSignedIn(PipelineService.method.listPipelines, () => ({
    defaultPipeline: "coding",
    pipelines: [
      { name: "coding", description: "Implement the prompt and open a pull request.", steps: [{ name: "checkout" }, { name: "implement", agents: [{ name: "implement", harness: "claude" }] }, { name: "publish", agents: [{ name: "publish", harness: "claude" }] }] },
      { name: "spec", description: "Write a spec.", steps: [{ name: "checkout" }, { name: "write", agents: [{ name: "writer", harness: "agy", model: "gemini-4-neon-high" }] }] },
    ],
  }));
  whenSignedIn(AgentService.method.listAgents, () => ({ agents: [] }));
  whenSignedIn(JobService.method.createJob, async () => {
    await heldRun?.promise;
    return { job: { id: "j_new", state: JobState.QUEUED }, created: true };
  });
  whenSignedIn(RunnerService.method.listRunners, () => ({ runners: [], queue: { waiting: 0 } }));
  whenSignedIn(JobService.method.getJob, async ({ jobId }) => {
    if (jobId === "j_old") {
      await oldJob.promise;
      return c.getJob({ job: older });
    }
    if (jobId !== "j_new") throw new Error(`asked for job ${jobId}, which this test never opens`);
    return c.getJob({
      job: done,
      history: [c.historyEntry({ id: 1n, kind: HistoryKind.REQUEST, author: "alice", body: "Center the toasts\n\nThey sit off to the right.", createdAt: now })],
      runs: [run],
      steps: [c.pipelineStep({ name: "checkout" }), c.pipelineStep({ name: "test" }), c.pipelineStep({ name: "publish", agents: [{ name: "publish", harness: "codex", model: "gpt-5-codex" }] })],
    });
  });
  whenSignedIn(RunService.method.listRunEvents, () => c.runEvents({ events }));
  const started = () => api.calls(JobService.method.createJob).map(call => call.wire);

  await openApp("#/jobs");

  await eventually(() => expect(document.querySelector("#token")).toBeTruthy());
  await setValue(query<HTMLInputElement>("#token"), "bad");
  await click(query("form button"));
  await eventually(() => expect(query('[role="alert"]').textContent).toMatch(/not valid/));
  await setValue(query<HTMLInputElement>("#token"), "good");
  await click(query("form button"));

  // Jobs open as a board, and the List button shows the same jobs as rows.
  await eventually(() => expect(document.querySelector("[data-job-card]")).toBeTruthy());
  expect(query("h1").textContent).toBe("Jobs");
  expect(queryAll("a", query('nav[aria-label="Primary"]')).map(link => link.textContent)).toStrictEqual(["Home", "Jobs", "Pipelines", "Agents", "Automations", "Evals", "Runners", "Insights", "Settings"]);
  expect(queryAll(`[aria-label="Show jobs as"] button`).map(btn => btn.textContent)).toStrictEqual(["Board", "List"]);
  expect(queryAll("[data-board-column] h2").map(head => head.textContent)).toStrictEqual(["Queued0", "Running0", "Review0", "Done2"]);
  await click(buttonNamed("List", query('[aria-label="Show jobs as"]')));
  await eventually(() => expect(document.querySelector("[data-job-row]")).toBeTruthy());
  expect(localStorage.getItem("jidoka-jobs-view")).toBe("list");
  expect(queryAll("[data-job-row] [data-job-title]").map(cell => cell.textContent)).toStrictEqual(["Center the toasts", "An older job"]);
  expect(query('nav a[aria-current="page"]').textContent).toBe("Jobs");

  await click(query('a[href="#/jobs/j_new"]'));
  await eventually(() => expect(query("h1").textContent).toBe("Center the toasts"));
  expect(query("[data-job-actions] [data-slot=status-badge]").textContent).toMatch(/Done/);
  expect(document.querySelector('a[href="https://github.com/owner/repo/pull/44"]')).toBeTruthy();
  await eventually(() => expect(document.querySelector("[data-log]")?.textContent || "").toMatch(/FAIL tests\/styles.test.ts/));
  expect(queryAll("[data-step-name]").map(name => name.textContent)).toStrictEqual(["checkout", "test", "publish"]);
  expect(document.querySelectorAll("[data-log]").length, "only the failed step opens by itself").toBe(1);
  await click(query('li[data-step][data-state="succeeded"] > button'));
  await eventually(() => expect(queryAll("[data-log]").some(pane => /Cloning into/.test(pane.textContent))).toBeTruthy());
  expect(query<HTMLButtonElement>('li[data-step][data-state="skipped"] > button').disabled).toBe(true);
  expect(queryAll("[data-pipeline-node]").map(node => node.getAttribute("aria-label"))).toStrictEqual(["checkout: Passed", "test: Failed", "publish: Skipped"]);
  expect(queryAll("[data-pipeline] [data-agent-badge]").map(badge => badge.title)).toStrictEqual(["Agent publish, on Codex, model gpt-5-codex"]);
  await click(query('li[data-step][data-state="succeeded"] > button'));
  await click(query('[data-pipeline] li[data-state="succeeded"] [data-pipeline-node]'));
  await eventually(() => expect(queryAll("[data-log]").some(pane => /Cloning into/.test(pane.textContent))).toBeTruthy());
  await click(buttonNamed("Run again"));
  await eventually(() => expect(api.calls(JobService.method.rerunJob).length).toBe(1));
  expect(api.calls(JobService.method.rerunJob)[0].request.jobId).toBe("j_new");

  await navigate("#/insights");
  await eventually(() => expect(document.querySelectorAll("[data-slot=stat]")[1]?.querySelector("dd")?.textContent).toBe("2h 0m"));
  expect(query("h1").textContent).toBe("Dashboard");
  expect(document.querySelectorAll('[aria-labelledby="runs-chart"]  [data-day]').length).toBe(14);
  expect(query('[aria-labelledby="pipelines-table"]').textContent).toMatch(/coding.*50%.*1m 30s/);
  const merge = query('[aria-labelledby="merge-heading"]');
  expect(queryAll("[data-slot=stat]", merge).map(tile => query("dd", tile).textContent)).toStrictEqual(["30m 0s", "1h 0m", "None yet", "1.3"]);
  expect(merge.textContent).toMatch(/2 of 3 merged PRs reviewed by a person/);
  expect(merge.textContent).toMatch(/2 replies, 1 rerun, 1 review/);
  const exec = query('[aria-labelledby="execution-heading"]');
  expect(exec.textContent).toMatch(/Run success75%/);
  expect(query('[aria-labelledby="prs-chart"]').textContent).toMatch(/Merge rate 50% of 6 opened PRs/);
  expect(document.querySelectorAll('[aria-labelledby="prs-chart"] polyline').length).toBe(2);
  expect(queryAll('[aria-labelledby="steps-chart"] ul li').map(item => item.textContent)).toStrictEqual(["Implement", "Review", "Lint"]);
  await hover(query('[aria-labelledby="steps-chart"] [data-day]'));
  await eventually(() => expect(document.querySelector('[aria-labelledby="steps-chart"] [data-chart-reading]')?.textContent || "").toMatch(/Implement\s*2.*Review\s*1.*Lint\s*0/));
  await click(query('[aria-label="Time range"] button:nth-child(1)'));
  await eventually(() => expect(document.querySelectorAll('[aria-labelledby="runs-chart"]  [data-day]').length).toBe(7));
  await hover(query('[aria-labelledby="runs-chart"] [data-day]'));
  await eventually(() => expect(document.querySelector('[aria-labelledby="runs-chart"] [data-chart-reading]')?.textContent || "").toMatch(/Nov 1.*Succeeded\s*0.*Failed\s*1/));

  // Start a job from the form, and land on its page.
  await navigate("#/jobs");
  await eventually(() => expect(document.querySelector('a[href="#/new"]')).toBeTruthy());
  await click(query('[data-page="jobs"] header a[href="#/new"]'));
  await eventually(() => expect(document.querySelector("#new-job-pipeline")).toBeTruthy());
  expect(query("h1").textContent).toBe("New job");
  expect(query('nav a[aria-current="page"]').textContent).toBe("Jobs");
  expect(query<HTMLSelectElement>("#new-job-pipeline").value, "the default pipeline is chosen").toBe("coding");
  expect(query<HTMLSelectElement>("#new-job-repo").value).toBe("owner/repo");
  expect(query("#new-job-pipeline-about p").textContent).toBe("Implement the prompt and open a pull request.");
  expect(queryAll("[data-pipeline-steps] li").map(item => item.textContent)).toStrictEqual(["checkout", "implement", "publish"]);
  expect(queryAll("[data-pipeline-agents] [data-agent-badge]").map(badge => badge.title)).toStrictEqual(["Agent implement, on Claude Code, model the harness default", "Agent publish, on Claude Code, model the harness default"]);
  const start = () => found(queryAll<HTMLButtonElement>("form button").find(button => /Start job/.test(button.textContent)), "Start job button");
  await click(start());
  expect(query("#new-job-prompt").getAttribute("aria-invalid"), "a job needs a prompt").toBe("true");
  expect(document.activeElement).toBe(document.querySelector("#new-job-prompt"));
  expect(started().length).toBe(0);
  await setValue(query<HTMLSelectElement>("#new-job-pipeline"), "spec");
  expect(query("#new-job-pipeline-about p").textContent).toBe("Write a spec.");
  await setValue(query<HTMLTextAreaElement>("#new-job-prompt"), "  Write a spec for dark mode\n\nCover the settings page.  ");
  expect(query("[data-job-title]").textContent).toMatch(/Write a spec for dark mode/);
  expect(query("#new-job-prompt").hasAttribute("aria-invalid"), "the error clears once there is a prompt").toBe(false);
  await click(start());
  await eventually(() => expect(query("h1").textContent).toBe("Center the toasts"));
  expect(started().length).toBe(1);
  expect(started()[0].key).toMatch(/^ui-/);
  expect({ ...started()[0], key: undefined }).toStrictEqual({ key: undefined, repository: "owner/repo", pipeline: "spec", prompt: "Write a spec for dark mode\n\nCover the settings page." });

  // #/settings/pipelines renders Pipelines and agents.
  await navigate("#/settings/pipelines");
  await eventually(() => expect(document.querySelector("h1")?.textContent).toBe("Pipelines and agents"));
  expect(window.location.hash).toBe("#/settings/pipelines");

  // A job that starts after someone has left the form must not pull them back.
  const held = deferred<void>();
  heldRun = held;
  await navigate("#/new");
  await eventually(() => expect(document.querySelector("#new-job-prompt")).toBeTruthy());
  await setValue(query<HTMLTextAreaElement>("#new-job-prompt"), "Fix the footer");
  await click(start());
  await eventually(() => expect(started().length).toBe(2));
  await navigate("#/runners");
  await eventually(() => expect(query("h1").textContent).toBe("Runners"));
  await act(async () => { held.resolve(); await new Promise(resolve => setTimeout(resolve, 50)); });
  expect(window.location.hash).toBe("#/runners");
  heldRun = undefined;

  // A reply for a job someone has left must not show under the next one.
  await navigate("#/jobs/j_old");
  await eventually(() => expect(api.calls(JobService.method.getJob).some(call => call.request.jobId === "j_old")).toBeTruthy());
  await navigate("#/jobs/j_new");
  await eventually(() => expect(query("h1").textContent).toBe("Center the toasts"));
  await act(async () => { oldJob.resolve(); await new Promise(resolve => setTimeout(resolve, 50)); });
  expect(query("h1").textContent).toBe("Center the toasts");

  signedIn = false;
  await eventually(() => expect(document.querySelector("#token")).toBeTruthy(), 300);
});

test("every page of the nav opens in the panel, lit in the nav, under its trail", async () => {
  const fixtures = loadScenario("factory");
  const api = mockApi();
  const services = [c.AgentService, c.AutomationService, c.IdentityService, c.InsightsService, c.JobService, c.PipelineService, c.RunnerService, c.RunService, c.SetupService, c.TeamService, c.TokenService];
  for (const method of services.flatMap(service => service.methods.filter((method): method is DescMethodUnary => method.methodKind === "unary"))) {
    api.on(method, (_, call) => {
      const { status, body } = respond(fixtures, call.http, call.url);
      return Response.json(body, { status });
    });
  }
  await openApp("#/");
  await eventually(() => expect(query('[data-sidebar] a[aria-current="page"]').textContent).toMatch(/^Home/));
  const trail = () => queryAll('nav[aria-label="Breadcrumb"] li').map(step => step.textContent);

  for (const { page, label } of navigation) {
    await click(query(`[data-sidebar] a[href="${navHref(page)}"]`));
    await eventually(() => expect(query('[data-sidebar] a[aria-current="page"]').textContent, `${label} is lit`).toMatch(new RegExp(`^${label}`)));
    await eventually(() => expect(document.querySelector("main h1"), `${label} has a page`).toBeTruthy());
    expect(trail().at(-1), `${label} ends the trail`).toBe(page === "settings" ? "Overview" : label);
  }
  expect(trail(), "a Settings page sits under Settings").toStrictEqual(["Settings", "Overview"]);
  await click(query(`[data-sidebar] a[href="${navHref("evals")}"]`));
  await eventually(() => expect(query("main h1").textContent).toBe("Evals"));
  expect(trail(), "a factory page sits under its group").toStrictEqual(["Factory", "Evals"]);
  expect(query("main [data-slot=empty-state]").textContent).toMatch(/replays past jobs with a candidate factory/);
});
