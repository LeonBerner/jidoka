import assert from "node:assert/strict";
import test from "node:test";
import { act } from "react";
import { JSDOM } from "jsdom";
import { testVite } from "./test-vite.js";
import { connectFailure, connectReply, connectRequest, contract, isAgentsCall, isJobsCall, isListRunners, isPipelinesCall, isRunsCall } from "./test-fixtures.js";

const c = await contract();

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
  const reply = (status, body) => ({ ok: status < 400, status, json: async () => body });
  globalThis.fetch = async (url, options = {}) => {
    if (url === "/api/v1/auth/status") {
      return reply(200, { authenticated: signedIn, methods: [], token_signin_enabled: true });
    }
    if (url === "/api/v1/session" && options.method === "POST") {
      const { token } = JSON.parse(options.body);
      if (token !== "good") return reply(401, { error: "invalid token" });
      signedIn = true;
      return reply(200, { name: "alice" });
    }
    if (!signedIn) return isListRunners(url) ? connectFailure("unauthenticated", "a token is required") : reply(401, { error: "a token is required" });
    if (url === "/api/v1/me") return reply(200, { auth_method: "token", role: "admin", version: "v1.0.0", token_name: "alice" });
    if (url === "/api/v1/repositories") return reply(200, { repositories: ["owner/repo"], name: "alice" });
    if (isJobsCall(url, "ListJobs")) return listJobs(url, options);
    if (isJobsCall(url, "RerunJob") && options.method === "POST") {
      assert.equal(connectRequest(url, options).jobId, "t_new");
      reruns++;
      return c.reply(c.RerunJobResponseSchema, c.create(c.RerunJobResponseSchema, { job: c.job({ ...done, state: JobState.QUEUED }) }));
    }
    if (url.startsWith("/api/v1/stats?days=")) {
      const days = Number(url.split("=")[1]);
      const daily = Array.from({ length: days }, (_, index) => ({ day: `2026-11-${String(index + 1).padStart(2, "0")}`, jobs: 1, succeeded: index % 2, failed: 1, cancelled: 0, opened: 2, merged: index % 2, steps: { implement: 2, review: 1, lint: index % 2 } }));
      const group = { name: "coding", jobs: { total: 3, active: 1, done: 1, failed: 1, cancelled: 0 }, run_millis: 90000 };
      return reply(200, { days, jobs: { total: 3, active: 1, done: 1, failed: 1, cancelled: 0 }, runs: { total: 4, succeeded: 3, failed: 1, cancelled: 0 }, success_rate: 0.75, run_millis: { median: 90000, p90: 300000 }, wait_millis: { median: 2000, p90: 9000 }, tokens: 12345, cost: 1.5, daily, presets: [group], repos: [{ ...group, name: "owner/repo" }],
        prs: { opened: 6, merged: 3, merge_rate: 0.5 }, steps: ["implement", "review", "lint"],
        cycle: { merged: 3, reviewed: 2, to_merge: { median: 7_200_000, p90: 10_800_000 }, to_pr: { median: 1_800_000, p90: 2_400_000 }, to_review: { median: 3_600_000, p90: 3_600_000 }, review_to_merge: { median: null, p90: null } },
        touches: { replies: 2, reruns: 1, reviews: 1, per_pr: 4 / 3 } });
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
  const server = await testVite();
  let root;
  context.after(async () => {
    globalThis.IS_REACT_ACT_ENVIRONMENT = true;
    await act(async () => root?.unmount());
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else delete globalThis[name];
    }
  });
  globalThis.IS_REACT_ACT_ENVIRONMENT = false;
  root = (await server.ssrLoadModule("/src/main.jsx")).appRoot;
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;

  await eventually(() => assert.ok(document.querySelector("#token")));
  await type("#token", "bad");
  await act(async () => document.querySelector("form button").click());
  await eventually(() => assert.match(document.querySelector('[role="alert"]').textContent, /not valid/));
  await type("#token", "good");
  await act(async () => document.querySelector("form button").click());

  // Jobs open as a board, and the List button shows the same jobs as rows.
  await eventually(() => assert.ok(document.querySelector("[data-job-card]")));
  assert.equal(document.querySelector("h1").textContent, "Jobs");
  assert.deepEqual([...document.querySelector('nav[aria-label="Primary"]').querySelectorAll("a")].map(link => link.textContent), ["Inbox", "Dashboard", "Jobs", "Automations", "Runners", "Settings"]);
  assert.deepEqual([...document.querySelectorAll(`[aria-label="Show jobs as"] button`)].map(btn => btn.textContent), ["Board", "List"]);
  assert.deepEqual([...document.querySelectorAll("[data-board-column] h2")].map(head => head.textContent), ["Queued0", "Running0", "Review0", "Done2"]);
  await act(async () => [...document.querySelectorAll(`[aria-label="Show jobs as"] button`)].find(button => button.textContent === "List").click());
  await eventually(() => assert.ok(document.querySelector("[data-job-row]")));
  assert.equal(localStorage.getItem("jidoka-jobs-view"), "list");
  assert.deepEqual([...document.querySelectorAll("[data-job-row] [data-job-title]")].map(cell => cell.textContent), ["Center the toasts", "An older job"]);
  assert.equal(document.querySelector('nav a[aria-current="page"]').textContent, "Jobs");

  await act(async () => document.querySelector('a[href="#/jobs/t_new"]').click());
  await eventually(() => assert.equal(document.querySelector("h1").textContent, "Center the toasts"));
  assert.match(document.querySelector("[data-job-actions] [data-slot=status-badge]").textContent, /Done/);
  assert.ok(document.querySelector('a[href="https://github.com/owner/repo/pull/44"]'));
  await eventually(() => assert.match(document.querySelector("[data-log]")?.textContent || "", /FAIL tests\/styles.test.ts/));
  assert.deepEqual([...document.querySelectorAll("[data-step-name]")].map(name => name.textContent), ["checkout", "test", "publish"]);
  assert.equal(document.querySelectorAll("[data-log]").length, 1, "only the failed step opens by itself");
  await act(async () => document.querySelector('li[data-step][data-state="succeeded"] > button').click());
  await eventually(() => assert.ok([...document.querySelectorAll("[data-log]")].some(pane => /Cloning into/.test(pane.textContent))));
  assert.equal(document.querySelector('li[data-step][data-state="skipped"] > button').disabled, true);
  assert.deepEqual([...document.querySelectorAll("[data-pipeline-node]")].map(node => node.getAttribute("aria-label")), ["checkout: Passed", "test: Failed", "publish: Skipped"]);
  assert.deepEqual([...document.querySelectorAll("[data-pipeline] [data-agent-badge]")].map(badge => badge.title), ["Agent publish, on Codex, model gpt-5-codex"]);
  await act(async () => document.querySelector('li[data-step][data-state="succeeded"] > button').click());
  await act(async () => document.querySelector('[data-pipeline] li[data-state="succeeded"] [data-pipeline-node]').click());
  await eventually(() => assert.ok([...document.querySelectorAll("[data-log]")].some(pane => /Cloning into/.test(pane.textContent))));
  await act(async () => [...document.querySelectorAll("button")].find(button => button.textContent === "Run again").click());
  await eventually(() => assert.equal(reruns, 1));

  await act(async () => { window.location.hash = "#/dashboard"; });
  await eventually(() => assert.equal(document.querySelectorAll("[data-slot=stat]")[1]?.querySelector("dd")?.textContent, "2h 0m"));
  assert.equal(document.querySelector("h1").textContent, "Dashboard");
  assert.equal(document.querySelectorAll('[aria-labelledby="runs-chart"]  [data-day]').length, 14);
  assert.match(document.querySelector('[aria-labelledby="pipelines-table"]').textContent, /coding.*50%.*1m 30s/);
  const merge = document.querySelector('[aria-labelledby="merge-heading"]');
  assert.deepEqual([...merge.querySelectorAll("[data-slot=stat]")].map(tile => tile.querySelector("dd").textContent), ["30m 0s", "1h 0m", "None yet", "1.3"]);
  assert.match(merge.textContent, /2 of 3 merged PRs reviewed by a person/);
  assert.match(merge.textContent, /2 replies, 1 rerun, 1 review/);
  const exec = document.querySelector('[aria-labelledby="execution-heading"]');
  assert.match(exec.textContent, /Run success75%/);
  assert.match(document.querySelector('[aria-labelledby="prs-chart"]').textContent, /Merge rate 50% of 6 opened PRs/);
  assert.equal(document.querySelectorAll('[aria-labelledby="prs-chart"] polyline').length, 2);
  assert.deepEqual([...document.querySelectorAll('[aria-labelledby="steps-chart"] ul li')].map(item => item.textContent), ["Implement", "Review", "Lint"]);
  await act(async () => document.querySelector('[aria-labelledby="steps-chart"] [data-day]').dispatchEvent(new window.MouseEvent("mouseover", { bubbles: true })));
  await eventually(() => assert.match(document.querySelector('[aria-labelledby="steps-chart"] [data-chart-reading]')?.textContent || "", /Implement\s*2.*Review\s*1.*Lint\s*0/));
  await act(async () => document.querySelector('[aria-label="Time range"] button:nth-child(1)').click());
  await eventually(() => assert.equal(document.querySelectorAll('[aria-labelledby="runs-chart"]  [data-day]').length, 7));
  await act(async () => document.querySelector('[aria-labelledby="runs-chart"] [data-day]').dispatchEvent(new window.MouseEvent("mouseover", { bubbles: true })));
  await eventually(() => assert.match(document.querySelector('[aria-labelledby="runs-chart"] [data-chart-reading]')?.textContent || "", /Nov 1.*Succeeded\s*0.*Failed\s*1/));

  // Start a job from the form, and land on its page.
  await act(async () => { window.location.hash = "#/jobs"; });
  await eventually(() => assert.ok(document.querySelector('a[href="#/new"]')));
  await act(async () => document.querySelector('[data-page="jobs"] header a[href="#/new"]').click());
  await eventually(() => assert.ok(document.querySelector("#new-job-pipeline")));
  assert.equal(document.querySelector("h1").textContent, "New job");
  assert.equal(document.querySelector('nav a[aria-current="page"]').textContent, "Jobs");
  assert.equal(document.querySelector("#new-job-pipeline").value, "coding", "the default pipeline is chosen");
  assert.equal(document.querySelector("#new-job-repo").value, "owner/repo");
  assert.equal(document.querySelector("#new-job-pipeline-about p").textContent, "Implement the prompt and open a pull request.");
  assert.deepEqual([...document.querySelectorAll("[data-pipeline-steps] li")].map(item => item.textContent), ["checkout", "implement", "publish"]);
  assert.deepEqual([...document.querySelectorAll("[data-pipeline-agents] [data-agent-badge]")].map(badge => badge.title), ["Agent implement, on Claude Code, model the harness default", "Agent publish, on Claude Code, model the harness default"]);
  const start = () => [...document.querySelectorAll("form button")].find(button => /Start job/.test(button.textContent));
  await act(async () => start().click());
  assert.equal(document.querySelector("#new-job-prompt").getAttribute("aria-invalid"), "true", "a job needs a prompt");
  assert.equal(document.activeElement, document.querySelector("#new-job-prompt"));
  assert.equal(started.length, 0);
  await choose("#new-job-pipeline", "spec");
  assert.equal(document.querySelector("#new-job-pipeline-about p").textContent, "Write a spec.");
  await type("#new-job-prompt", "  Write a spec for dark mode\n\nCover the settings page.  ");
  assert.match(document.querySelector("[data-job-title]").textContent, /Write a spec for dark mode/);
  assert.equal(document.querySelector("#new-job-prompt").hasAttribute("aria-invalid"), false, "the error clears once there is a prompt");
  await act(async () => start().click());
  await eventually(() => assert.equal(document.querySelector("h1").textContent, "Center the toasts"));
  assert.equal(started.length, 1);
  assert.match(started[0].key, /^ui-/);
  assert.deepEqual({ ...started[0], key: undefined }, { key: undefined, repository: "owner/repo", pipeline: "spec", prompt: "Write a spec for dark mode\n\nCover the settings page." });

  // #/settings/presets redirects cleanly to #/settings/pipelines and renders Pipelines and agents.
  await act(async () => { window.location.hash = "#/settings/presets"; });
  await eventually(() => assert.equal(document.querySelector("h1")?.textContent, "Pipelines and agents"));
  assert.equal(window.location.hash, "#/settings/pipelines");

  // A job that starts after someone has left the form must not pull them back.
  holdRun = true;
  await act(async () => { window.location.hash = "#/new"; });
  await eventually(() => assert.ok(document.querySelector("#new-job-prompt")));
  await type("#new-job-prompt", "Fix the footer");
  await act(async () => start().click());
  await eventually(() => assert.ok(releaseRun));
  await act(async () => { window.location.hash = "#/runners"; });
  await eventually(() => assert.equal(document.querySelector("h1").textContent, "Runners"));
  await act(async () => { releaseRun(); await new Promise(resolve => setTimeout(resolve, 50)); });
  assert.equal(window.location.hash, "#/runners");
  holdRun = false;

  // A reply for a job someone has left must not show under the next one.
  await act(async () => { window.location.hash = "#/jobs/t_old"; });
  await eventually(() => assert.ok(releaseOld));
  await act(async () => { window.location.hash = "#/jobs/t_new"; });
  await eventually(() => assert.equal(document.querySelector("h1").textContent, "Center the toasts"));
  await act(async () => { releaseOld(); await new Promise(resolve => setTimeout(resolve, 50)); });
  assert.equal(document.querySelector("h1").textContent, "Center the toasts");

  signedIn = false;
  await eventually(() => assert.ok(document.querySelector("#token")), 300);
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
