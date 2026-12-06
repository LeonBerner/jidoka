import { expect, test } from "vitest";
import { act } from "react";
import { JSDOM } from "jsdom";
import { connectFailure, connectReply, connectRequest, isAgentsCall, isIdentityCall, isInsightsCall, isJobsCall, isListRunners, isSetupCall, isPipelinesCall, isRunsCall } from "./test-fixtures.js";

import * as c from "./test-fixtures.js";

test("sign in, find a job, then read what its steps printed", { timeout: 30000 }, async context => {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/jobs", pretendToBeVisual: true });
  const previous = new Map();
  for (const name of ["window", "document", "navigator", "localStorage", "Event", "MouseEvent", "HTMLElement", "getComputedStyle", "requestAnimationFrame", "cancelAnimationFrame", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }
  let signedIn = false;
  const now = new Date().toISOString();
  const { JobState, RunState, StepState, HistoryKind, PullRequestState } = c;
  const done = c.job({ id: "t_new", state: JobState.DONE, repository: "owner/repo", pipeline: "coding", pullRequest: { number: 44, url: "https://github.com/owner/repo/pull/44", state: PullRequestState.OPEN }, title: "Center the toasts", createdBy: "alice", createdAt: now, updatedAt: now });
  const older = c.job({ ...done, id: "t_old", title: "An older job", pullRequest: undefined, createdAt: "2026-11-01T00:00:00Z" });
  const run = c.run({
    id: "run_1", runner: "runner-1", state: RunState.FAILED, startedAt: now, endedAt: now,
    steps: [{ name: "checkout", state: StepState.SUCCEEDED, duration: 5088 }, { name: "test", state: StepState.FAILED, duration: 900, error: "command exited with status 1" }, { name: "publish", state: StepState.SKIPPED }],
  });
  const events = [c.stepStarted("checkout", now), c.processOutput("Cloning into 'repo'\n"), c.stepStarted("test", now), c.processOutput("FAIL tests/styles.test.ts\n")];
  const listJobs = c.listJobsServer([older, done]);
  let releaseOld, releaseRun, holdRun = false;
  let reruns = 0;
  const started = [];
  globalThis.fetch = async (url, options = {}) => {
    if (isIdentityCall(url, "GetAuthStatus")) return c.reply(c.GetAuthStatusResponseSchema, c.authStatus({ authenticated: signedIn }));
    if (isIdentityCall(url, "SignIn")) {
      if (connectRequest(url, options).token !== "good") return connectFailure("unauthenticated", "invalid token");
      signedIn = true;
      return c.reply(c.SignInResponseSchema, c.create(c.SignInResponseSchema, { tokenName: "alice" }));
    }
    if (!signedIn) return connectFailure("unauthenticated", "a token is required");
    if (isIdentityCall(url, "GetMe")) return c.reply(c.GetMeResponseSchema, c.me());
    if (isSetupCall(url, "GetSetup")) return c.reply(c.GetSetupResponseSchema, c.getSetup());
    if (isSetupCall(url, "ListRepositories")) return c.reply(c.ListRepositoriesResponseSchema, c.listRepositories(["owner/repo"]));
    if (isJobsCall(url, "ListJobs")) return listJobs(url, options);
    if (isJobsCall(url, "RerunJob") && options.method === "POST") {
      expect(connectRequest(url, options).jobId).toBe("t_new");
      reruns++;
      return c.reply(c.RerunJobResponseSchema, c.create(c.RerunJobResponseSchema, { job: c.job({ ...done, state: JobState.QUEUED }) }));
    }
    if (isInsightsCall(url, "GetStats")) {
      const { days } = connectRequest(url, options);
      const daily = Array.from({ length: days }, (_, index) => ({ day: `2026-11-${String(index + 1).padStart(2, "0")}`, jobs: 1, succeeded: index % 2, failed: 1, cancelled: 0, opened: 2, merged: index % 2, steps: { implement: 2, review: 1, lint: index % 2 } }));
      const jobs = { total: 3, active: 1, done: 1, failed: 1, cancelled: 0 };
      const group = { name: "coding", jobs, runTime: 90000 };
      return c.reply(c.GetStatsResponseSchema, c.stats({ days, jobs, runs: { total: 4, succeeded: 3, failed: 1, cancelled: 0 }, successRate: 0.75, runTime: { median: 90000, p90: 300000 }, waitTime: { median: 2000, p90: 9000 }, tokens: 12345, costUsd: 1.5, daily, byPipeline: [group], byRepository: [{ ...group, name: "owner/repo" }],
        pullRequests: { opened: 6, merged: 3, mergeRate: 0.5 }, steps: ["implement", "review", "lint"],
        cycle: { merged: 3, reviewed: 2, toMerge: { median: 7_200_000, p90: 10_800_000 }, toPullRequest: { median: 1_800_000, p90: 2_400_000 }, toReview: { median: 3_600_000, p90: 3_600_000 } },
        touches: { replies: 2, reruns: 1, reviews: 1, perPullRequest: 4 / 3 } }));
    }
    if (isPipelinesCall(url, "ListPipelines")) return connectReply({ defaultPipeline: "coding", pipelines: [{ name: "coding", description: "Implement the prompt and open a pull request.", steps: [{ name: "checkout", agents: [] }, { name: "implement", agents: [{ name: "implement", harness: "claude" }] }, { name: "publish", agents: [{ name: "publish", harness: "claude" }] }] }, { name: "spec", description: "Write a spec.", steps: [{ name: "checkout", agents: [] }, { name: "write", agents: [{ name: "writer", harness: "agy", model: "gemini-4-neon-high" }] }] }] });
    if (isAgentsCall(url, "ListAgents")) return connectReply({ agents: [] });
    if (isJobsCall(url, "CreateJob") && options.method === "POST") {
      started.push(connectRequest(url, options));
      const created = connectReply({ job: { id: "t_new", state: "JOB_STATE_QUEUED" }, created: true });
      if (holdRun) return new Promise(resolve => { releaseRun = () => resolve(created); });
      return created;
    }
    if (isListRunners(url)) return connectReply({ runners: [], queue: { waiting: 0 } });
    if (isJobsCall(url, "GetJob")) {
      const { jobId } = connectRequest(url, options);
      if (jobId === "t_old") return new Promise(resolve => { releaseOld = () => resolve(c.reply(c.GetJobResponseSchema, c.getJob({ job: older }))); });
      if (jobId === "t_new") {
        return c.reply(c.GetJobResponseSchema, c.getJob({
          job: done,
          history: [c.historyEntry({ id: 1n, kind: HistoryKind.REQUEST, author: "alice", body: "Center the toasts\n\nThey sit off to the right.", createdAt: now })],
          runs: [run],
          steps: [c.pipelineStep({ name: "checkout" }), c.pipelineStep({ name: "test" }), c.pipelineStep({ name: "publish", agents: [{ name: "publish", harness: "codex", model: "gpt-5-codex" }] })],
        }));
      }
    }
    if (isRunsCall(url, "ListRunEvents")) return c.reply(c.ListRunEventsResponseSchema, c.runEvents({ events }));
    throw new Error(`unexpected ${url}`);
  };
  let root;
  context.onTestFinished(async () => {
    globalThis.IS_REACT_ACT_ENVIRONMENT = true;
    await act(async () => root?.unmount());
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else delete globalThis[name];
    }
  });
  globalThis.IS_REACT_ACT_ENVIRONMENT = false;
  root = (await (await import("@/main"))).appRoot;
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;

  await eventually(() => expect(document.querySelector("#token")).toBeTruthy());
  await type("#token", "bad");
  await act(async () => document.querySelector("form button").click());
  await eventually(() => expect(document.querySelector('[role="alert"]').textContent).toMatch(/not valid/));
  await type("#token", "good");
  await act(async () => document.querySelector("form button").click());

  // Jobs open as a board, and the List button shows the same jobs as rows.
  await eventually(() => expect(document.querySelector("[data-job-card]")).toBeTruthy());
  expect(document.querySelector("h1").textContent).toBe("Jobs");
  expect([...document.querySelector('nav[aria-label="Primary"]').querySelectorAll("a")].map(link => link.textContent)).toStrictEqual(["Inbox", "Dashboard", "Jobs", "Automations", "Runners", "Settings"]);
  expect([...document.querySelectorAll(`[aria-label="Show jobs as"] button`)].map(btn => btn.textContent)).toStrictEqual(["Board", "List"]);
  expect([...document.querySelectorAll("[data-board-column] h2")].map(head => head.textContent)).toStrictEqual(["Queued0", "Running0", "Review0", "Done2"]);
  await act(async () => [...document.querySelectorAll(`[aria-label="Show jobs as"] button`)].find(button => button.textContent === "List").click());
  await eventually(() => expect(document.querySelector("[data-job-row]")).toBeTruthy());
  expect(localStorage.getItem("jidoka-jobs-view")).toBe("list");
  expect([...document.querySelectorAll("[data-job-row] [data-job-title]")].map(cell => cell.textContent)).toStrictEqual(["Center the toasts", "An older job"]);
  expect(document.querySelector('nav a[aria-current="page"]').textContent).toBe("Jobs");

  await act(async () => document.querySelector('a[href="#/jobs/t_new"]').click());
  await eventually(() => expect(document.querySelector("h1").textContent).toBe("Center the toasts"));
  expect(document.querySelector("[data-job-actions] [data-slot=status-badge]").textContent).toMatch(/Done/);
  expect(document.querySelector('a[href="https://github.com/owner/repo/pull/44"]')).toBeTruthy();
  await eventually(() => expect(document.querySelector("[data-log]")?.textContent || "").toMatch(/FAIL tests\/styles.test.ts/));
  expect([...document.querySelectorAll("[data-step-name]")].map(name => name.textContent)).toStrictEqual(["checkout", "test", "publish"]);
  expect(document.querySelectorAll("[data-log]").length, "only the failed step opens by itself").toBe(1);
  await act(async () => document.querySelector('li[data-step][data-state="succeeded"] > button').click());
  await eventually(() => expect([...document.querySelectorAll("[data-log]")].some(pane => /Cloning into/.test(pane.textContent))).toBeTruthy());
  expect(document.querySelector('li[data-step][data-state="skipped"] > button').disabled).toBe(true);
  expect([...document.querySelectorAll("[data-pipeline-node]")].map(node => node.getAttribute("aria-label"))).toStrictEqual(["checkout: Passed", "test: Failed", "publish: Skipped"]);
  expect([...document.querySelectorAll("[data-pipeline] [data-agent-badge]")].map(badge => badge.title)).toStrictEqual(["Agent publish, on Codex, model gpt-5-codex"]);
  await act(async () => document.querySelector('li[data-step][data-state="succeeded"] > button').click());
  await act(async () => document.querySelector('[data-pipeline] li[data-state="succeeded"] [data-pipeline-node]').click());
  await eventually(() => expect([...document.querySelectorAll("[data-log]")].some(pane => /Cloning into/.test(pane.textContent))).toBeTruthy());
  await act(async () => [...document.querySelectorAll("button")].find(button => button.textContent === "Run again").click());
  await eventually(() => expect(reruns).toBe(1));

  await act(async () => { window.location.hash = "#/dashboard"; });
  await eventually(() => expect(document.querySelectorAll("[data-slot=stat]")[1]?.querySelector("dd")?.textContent).toBe("2h 0m"));
  expect(document.querySelector("h1").textContent).toBe("Dashboard");
  expect(document.querySelectorAll('[aria-labelledby="runs-chart"]  [data-day]').length).toBe(14);
  expect(document.querySelector('[aria-labelledby="pipelines-table"]').textContent).toMatch(/coding.*50%.*1m 30s/);
  const merge = document.querySelector('[aria-labelledby="merge-heading"]');
  expect([...merge.querySelectorAll("[data-slot=stat]")].map(tile => tile.querySelector("dd").textContent)).toStrictEqual(["30m 0s", "1h 0m", "None yet", "1.3"]);
  expect(merge.textContent).toMatch(/2 of 3 merged PRs reviewed by a person/);
  expect(merge.textContent).toMatch(/2 replies, 1 rerun, 1 review/);
  const exec = document.querySelector('[aria-labelledby="execution-heading"]');
  expect(exec.textContent).toMatch(/Run success75%/);
  expect(document.querySelector('[aria-labelledby="prs-chart"]').textContent).toMatch(/Merge rate 50% of 6 opened PRs/);
  expect(document.querySelectorAll('[aria-labelledby="prs-chart"] polyline').length).toBe(2);
  expect([...document.querySelectorAll('[aria-labelledby="steps-chart"] ul li')].map(item => item.textContent)).toStrictEqual(["Implement", "Review", "Lint"]);
  await act(async () => document.querySelector('[aria-labelledby="steps-chart"] [data-day]').dispatchEvent(new window.MouseEvent("mouseover", { bubbles: true })));
  await eventually(() => expect(document.querySelector('[aria-labelledby="steps-chart"] [data-chart-reading]')?.textContent || "").toMatch(/Implement\s*2.*Review\s*1.*Lint\s*0/));
  await act(async () => document.querySelector('[aria-label="Time range"] button:nth-child(1)').click());
  await eventually(() => expect(document.querySelectorAll('[aria-labelledby="runs-chart"]  [data-day]').length).toBe(7));
  await act(async () => document.querySelector('[aria-labelledby="runs-chart"] [data-day]').dispatchEvent(new window.MouseEvent("mouseover", { bubbles: true })));
  await eventually(() => expect(document.querySelector('[aria-labelledby="runs-chart"] [data-chart-reading]')?.textContent || "").toMatch(/Nov 1.*Succeeded\s*0.*Failed\s*1/));

  // Start a job from the form, and land on its page.
  await act(async () => { window.location.hash = "#/jobs"; });
  await eventually(() => expect(document.querySelector('a[href="#/new"]')).toBeTruthy());
  await act(async () => document.querySelector('[data-page="jobs"] header a[href="#/new"]').click());
  await eventually(() => expect(document.querySelector("#new-job-pipeline")).toBeTruthy());
  expect(document.querySelector("h1").textContent).toBe("New job");
  expect(document.querySelector('nav a[aria-current="page"]').textContent).toBe("Jobs");
  expect(document.querySelector("#new-job-pipeline").value, "the default pipeline is chosen").toBe("coding");
  expect(document.querySelector("#new-job-repo").value).toBe("owner/repo");
  expect(document.querySelector("#new-job-pipeline-about p").textContent).toBe("Implement the prompt and open a pull request.");
  expect([...document.querySelectorAll("[data-pipeline-steps] li")].map(item => item.textContent)).toStrictEqual(["checkout", "implement", "publish"]);
  expect([...document.querySelectorAll("[data-pipeline-agents] [data-agent-badge]")].map(badge => badge.title)).toStrictEqual(["Agent implement, on Claude Code, model the harness default", "Agent publish, on Claude Code, model the harness default"]);
  const start = () => [...document.querySelectorAll("form button")].find(button => /Start job/.test(button.textContent));
  await act(async () => start().click());
  expect(document.querySelector("#new-job-prompt").getAttribute("aria-invalid"), "a job needs a prompt").toBe("true");
  expect(document.activeElement).toBe(document.querySelector("#new-job-prompt"));
  expect(started.length).toBe(0);
  await choose("#new-job-pipeline", "spec");
  expect(document.querySelector("#new-job-pipeline-about p").textContent).toBe("Write a spec.");
  await type("#new-job-prompt", "  Write a spec for dark mode\n\nCover the settings page.  ");
  expect(document.querySelector("[data-job-title]").textContent).toMatch(/Write a spec for dark mode/);
  expect(document.querySelector("#new-job-prompt").hasAttribute("aria-invalid"), "the error clears once there is a prompt").toBe(false);
  await act(async () => start().click());
  await eventually(() => expect(document.querySelector("h1").textContent).toBe("Center the toasts"));
  expect(started.length).toBe(1);
  expect(started[0].key).toMatch(/^ui-/);
  expect({ ...started[0], key: undefined }).toStrictEqual({ key: undefined, repository: "owner/repo", pipeline: "spec", prompt: "Write a spec for dark mode\n\nCover the settings page." });

  // #/settings/presets redirects cleanly to #/settings/pipelines and renders Pipelines and agents.
  await act(async () => { window.location.hash = "#/settings/presets"; });
  await eventually(() => expect(document.querySelector("h1")?.textContent).toBe("Pipelines and agents"));
  expect(window.location.hash).toBe("#/settings/pipelines");

  // A job that starts after someone has left the form must not pull them back.
  holdRun = true;
  await act(async () => { window.location.hash = "#/new"; });
  await eventually(() => expect(document.querySelector("#new-job-prompt")).toBeTruthy());
  await type("#new-job-prompt", "Fix the footer");
  await act(async () => start().click());
  await eventually(() => expect(releaseRun).toBeTruthy());
  await act(async () => { window.location.hash = "#/runners"; });
  await eventually(() => expect(document.querySelector("h1").textContent).toBe("Runners"));
  await act(async () => { releaseRun(); await new Promise(resolve => setTimeout(resolve, 50)); });
  expect(window.location.hash).toBe("#/runners");
  holdRun = false;

  // A reply for a job someone has left must not show under the next one.
  await act(async () => { window.location.hash = "#/jobs/t_old"; });
  await eventually(() => expect(releaseOld).toBeTruthy());
  await act(async () => { window.location.hash = "#/jobs/t_new"; });
  await eventually(() => expect(document.querySelector("h1").textContent).toBe("Center the toasts"));
  await act(async () => { releaseOld(); await new Promise(resolve => setTimeout(resolve, 50)); });
  expect(document.querySelector("h1").textContent).toBe("Center the toasts");

  signedIn = false;
  await eventually(() => expect(document.querySelector("#token")).toBeTruthy(), 300);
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
