import assert from "node:assert/strict";
import test from "node:test";
import React, { act } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { JSDOM } from "jsdom";
import { createServer } from "vite";

const now = new Date().toISOString();
const ticket = { id: "t_1", title: "Fix the toasts", repo: "owner/repo", agent: "default", created_at: now, updated_at: now };

test("a failed job says why at the top, and a result's links can be clicked", { timeout: 30000 }, async context => {
  const server = await createServer({ server: { middlewareMode: true, hmr: false }, appType: "custom", logLevel: "silent" });
  context.after(() => server.close());
  const { JobView } = await server.ssrLoadModule("/src/job/page.jsx");
  const page = detail => renderToStaticMarkup(React.createElement(JobView, { detail }));

  const failed = page({
    ticket: { ...ticket, state: "failed" },
    entries: [{ id: 1, kind: "request", author: "alice", body: "Fix it", created_at: now }, { id: 2, kind: "message", author: "jidoka", body: "Jidoka could not get a GitHub token from the GitHub App: not installed.", created_at: now }],
    runs: [{ id: "run_1", status: "failed", started_at: now, ended_at: now }],
  });
  const panel = /<section data-job-failure[^>]*>(.*?)<\/section>/.exec(failed);
  assert.ok(panel, failed);
  assert.match(panel[1], /could not get a GitHub token from the GitHub App: not installed\.</);
  assert.ok(failed.indexOf("data-job-failure") < failed.indexOf("Attempt 1"), "the reason comes before the attempts");
  assert.doesNotMatch(failed, /data-pipeline/, "a run with no steps draws no empty pipeline");

  const reported = page({
    ticket: { ...ticket, state: "failed" },
    entries: [{ id: 1, kind: "message", author: "jidoka", body: "The tests would not pass.", created_at: now }],
    runs: [
      { id: "run_1", status: "succeeded", started_at: now, ended_at: now, report: { summary: "An older result." } },
      { id: "run_2", status: "failed", started_at: now, ended_at: now, report: { summary: "The tests would not pass." } },
    ],
  });
  assert.match(reported, /data-job-failure/, reported);
  assert.equal(reported.split("The tests would not pass.").length - 1, 2, "the reason shows once in the panel and once in History");
  assert.doesNotMatch(reported, /data-job-result/, "a failed job shows no Result beside its reason");
  assert.doesNotMatch(reported, /An older result\./, "an earlier attempt's result does not show under the reason");

  const done = page({
    ticket: { ...ticket, state: "done" },
    runs: [{ id: "run_1", status: "succeeded", started_at: now, ended_at: now, report: { summary: "Merged: https://github.com/owner/repo/pull/642" } }],
  });
  assert.match(done, /Merged: <a data-slot="text-link" href="https:\/\/github.com\/owner\/repo\/pull\/642" target="_blank" rel="noreferrer"[^>]*>https:\/\/github.com\/owner\/repo\/pull\/642<svg/);
  assert.doesNotMatch(done, /data-job-failure/, "a job that passed shows no failure");
});

test("a run that failed before any step started says no steps ran", { timeout: 30000 }, async context => {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/jobs/t_1" });
  const previous = new Map();
  for (const name of ["window", "document", "navigator", "HTMLElement", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }
  const asked = [];
  globalThis.fetch = async url => {
    asked.push(url);
    return { ok: true, status: 200, json: async () => ({ events: [], cursor: 0 }) };
  };
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;
  const server = await createServer({ server: { middlewareMode: true, hmr: false }, appType: "custom", logLevel: "silent" });
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(document.getElementById("root"));
  context.after(async () => {
    await act(async () => root.unmount());
    await server.close();
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else delete globalThis[name];
    }
  });
  const { JobView } = await server.ssrLoadModule("/src/job/page.jsx");
  const detail = { ticket: { ...ticket, state: "failed" }, runs: [{ id: "run_1", status: "failed", started_at: now, ended_at: now }] };
  await act(async () => root.render(React.createElement(JobView, { detail })));
  for (let i = 0; i < 50 && !document.body.textContent.includes("No steps ran."); i++) {
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }
  assert.deepEqual(asked, ["/api/v1/runs/run_1/events?after=0"]);
  assert.match(document.querySelector("[data-attempt]").textContent, /No steps ran\./);
  assert.doesNotMatch(document.body.textContent, /Loading steps/);
});

test("pr_ready stands out as Needs you, shows Run again and Cancel, and active jobs offer Cancel only", { timeout: 30000 }, async context => {
  const server = await createServer({ server: { middlewareMode: true, hmr: false }, appType: "custom", logLevel: "silent" });
  context.after(() => server.close());
  const { JobView } = await server.ssrLoadModule("/src/job/page.jsx");
  const page = (detail, role = "admin") => renderToStaticMarkup(React.createElement(JobView, { detail, role }));

  const queued = page({ ticket: { ...ticket, state: "working" }, runs: [{ id: "run_1", status: "queued" }] });
  assert.match(queued, />Cancel job<\/button>/);
  assert.doesNotMatch(queued, />Run again<\/button>/);
  assert.doesNotMatch(queued, />Delete job<\/button>/);

  const running = page({ ticket: { ...ticket, state: "working" }, runs: [{ id: "run_1", status: "running", started_at: now }] });
  assert.match(running, />Cancel job<\/button>/);
  assert.doesNotMatch(running, />Run again<\/button>/);
  assert.doesNotMatch(running, />Delete job<\/button>/);

  const needsYouDetail = {
    ticket: { ...ticket, state: "pr_ready", pr_number: 12, pr_url: "https://github.com/owner/repo/pull/12", pr_state: "open", pr_state_at: now },
    steps: [{ name: "merge-gate", agents: [] }, { name: "merge", agents: [] }],
    runs: [{
      id: "run_1",
      status: "succeeded",
      started_at: now,
      ended_at: now,
      report: { summary: "Left open: merge gate requires human review." },
      stages: [
        { name: "merge-gate", state: "succeeded", duration_millis: 12000 },
        { name: "merge", state: "succeeded", duration_millis: 1000 },
      ],
    }],
  };
  const needsYou = page(needsYouDetail, "admin");
  assert.match(needsYou, /data-slot="status-badge"[^>]*data-andon="attention"[^>]*><svg[^>]*lucide-hand[^>]*>.*?<\/svg>Needs you<\/span>/);
  assert.match(needsYou, /data-state="held"[^>]*>.*merge.*Held/);
  assert.match(needsYou, /<dt[^>]*>Pull request<\/dt><dd[^>]*><a data-slot="badge" href="https:\/\/github.com\/owner\/repo\/pull\/12"[^>]*aria-label="Pull request #12, open">.*?<\/a><span[^>]*><time/);
  assert.match(needsYou, />Run again<\/button>/);
  assert.match(needsYou, />Cancel job<\/button>/);
  assert.match(needsYou, />Delete job<\/button>/);

  const needsYouMember = page(needsYouDetail, "member");
  assert.match(needsYouMember, />Run again<\/button>/);
  assert.match(needsYouMember, />Cancel job<\/button>/);
  assert.doesNotMatch(needsYouMember, />Delete job<\/button>/);

  const needsYouViewer = page(needsYouDetail, "viewer");
  assert.doesNotMatch(needsYouViewer, />Run again<\/button>/);
  assert.doesNotMatch(needsYouViewer, />Cancel job<\/button>/);
  assert.doesNotMatch(needsYouViewer, />Delete job<\/button>/);

  const heldShipping = page({
    ticket: { ...ticket, state: "pr_ready", pr_number: 13, pr_url: "https://github.com/owner/repo/pull/13", pr_state: "open", pr_state_at: now, shipping: '{"hold":"merge gate requires human review"}' },
    steps: [{ name: "merge-gate", agents: [] }, { name: "merge", agents: [] }],
    runs: [{
      id: "run_1",
      status: "succeeded",
      started_at: now,
      ended_at: now,
      stages: [
        { name: "merge-gate", state: "succeeded", duration_millis: 12000 },
        { name: "merge", state: "succeeded", duration_millis: 1000 },
      ],
    }],
  });
  assert.match(heldShipping, /data-slot="status-badge"[^>]*data-andon="attention"[^>]*><svg[^>]*lucide-hand[^>]*>.*?<\/svg>Needs you<\/span>/);
  assert.match(heldShipping, /data-state="held"[^>]*>.*merge.*Held/);
  assert.match(heldShipping, />Run again<\/button>/);
  assert.match(heldShipping, />Cancel job<\/button>/);
  assert.match(heldShipping, />Delete job<\/button>/);

  const waitingForCI = page({
    ticket: { ...ticket, state: "pr_ready", pr_number: 14, pr_url: "https://github.com/owner/repo/pull/14", pr_state: "open", pr_state_at: now, shipping: '{"since":"2026-11-27T15:00:00Z","head":"abc"}' },
    steps: [{ name: "merge-gate", agents: [] }, { name: "merge", agents: [] }],
    runs: [{
      id: "run_1",
      status: "succeeded",
      started_at: now,
      ended_at: now,
      stages: [
        { name: "merge-gate", state: "succeeded", duration_millis: 12000 },
        { name: "merge", state: "succeeded", duration_millis: 1000 },
      ],
    }],
  });
  assert.match(waitingForCI, /data-slot="status-badge"[^>]*data-andon="running"[^>]*><svg[^>]*animate-spin-running[^>]*>.*?<\/svg>Waiting for CI<\/span>/);
  assert.doesNotMatch(waitingForCI, /data-state="held"/, "auto-merging PR waiting on CI must not mark merge Held");
  assert.doesNotMatch(waitingForCI, /Needs you/);
  assert.match(waitingForCI, />Cancel job<\/button>/);
  assert.doesNotMatch(waitingForCI, />Run again<\/button>/);
  assert.doesNotMatch(waitingForCI, />Delete job<\/button>/);

  for (const endedState of ["done", "failed", "cancelled"]) {
    const endedDetail = {
      ticket: { ...ticket, state: endedState },
      steps: [{ name: "merge", agents: [] }],
      runs: [{ id: "run_1", status: endedState === "done" ? "succeeded" : endedState, started_at: now, ended_at: now, stages: [{ name: "merge", state: "succeeded", duration_millis: 1000 }] }],
    };
    const asAdmin = page(endedDetail, "admin");
    assert.match(asAdmin, />Run again<\/button>/, `${endedState} admin shows Run again`);
    assert.doesNotMatch(asAdmin, />Cancel job<\/button>/, `${endedState} admin hides Cancel`);
    assert.match(asAdmin, />Delete job<\/button>/, `${endedState} admin shows Delete`);

    const asMember = page(endedDetail, "member");
    assert.match(asMember, />Run again<\/button>/, `${endedState} member shows Run again`);
    assert.doesNotMatch(asMember, />Cancel job<\/button>/, `${endedState} member hides Cancel`);
    assert.doesNotMatch(asMember, />Delete job<\/button>/, `${endedState} member hides Delete`);

    const asViewer = page(endedDetail, "viewer");
    assert.doesNotMatch(asViewer, />Run again<\/button>/, `${endedState} viewer hides Run again`);
    assert.doesNotMatch(asViewer, />Cancel job<\/button>/, `${endedState} viewer hides Cancel`);
    assert.doesNotMatch(asViewer, />Delete job<\/button>/, `${endedState} viewer hides Delete`);
  }

  const done = page({
    ticket: { ...ticket, state: "done" },
    steps: [{ name: "merge", agents: [] }],
    runs: [{ id: "run_1", status: "succeeded", started_at: now, ended_at: now, stages: [{ name: "merge", state: "succeeded", duration_millis: 1000 }] }],
  });
  assert.match(done, /data-slot="status-badge"[^>]*data-andon="done"[^>]*><svg[^>]*lucide-check[^>]*>.*?<\/svg>Done<\/span>/);
  assert.doesNotMatch(done, /data-state="held"/);
});

test("Cancel job asks in place, Escape backs out, and confirming posts to cancel and refreshes, or shows an error", { timeout: 30000 }, async context => {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/jobs/t_1" });
  const previous = new Map();
  for (const name of ["window", "document", "navigator", "HTMLElement", "MouseEvent", "KeyboardEvent", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }
  const calls = [];
  let failCancel = false;
  globalThis.fetch = async (url, init = {}) => {
    calls.push({ url, method: init.method || "GET" });
    if (url.endsWith("/cancel")) {
      if (failCancel) return { ok: false, status: 409, json: async () => ({ error: "ticket has already ended" }) };
      return { ok: true, status: 200, json: async () => ({ ...ticket, state: "cancelled" }) };
    }
    return { ok: true, status: 200, json: async () => ({ events: [], cursor: 0 }) };
  };
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;
  const server = await createServer({ server: { middlewareMode: true, hmr: false }, appType: "custom", logLevel: "silent" });
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(document.getElementById("root"));
  context.after(async () => {
    await act(async () => root.unmount());
    await server.close();
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else delete globalThis[name];
    }
  });
  const { JobView } = await server.ssrLoadModule("/src/job/page.jsx");
  let refreshed = 0;
  const detail = { ticket: { ...ticket, state: "working" }, runs: [{ id: "run_1", status: "running", started_at: now }] };
  await act(async () => root.render(React.createElement(JobView, { detail, onChange: () => { refreshed++; } })));

  const button = (scope, name) => [...document.querySelectorAll(`${scope} button`)].find(element => element.textContent.trim() === name);
  const click = element => act(async () => element.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
  const question = () => document.querySelector('[data-job-actions] [role="group"][aria-label="Cancel this job?"]');

  assert.ok(button("[data-job-actions]", "Cancel job"), "expected a Cancel job button");
  await click(button("[data-job-actions]", "Cancel job"));
  assert.ok(question(), "Cancel job asks in place first");
  assert.match(question().textContent, /Its runner stops the work/);
  assert.equal(document.activeElement?.textContent, "Keep", "focus moves to the way back");
  assert.equal(calls.filter(call => call.url.endsWith("/cancel")).length, 0, "nothing is cancelled before the confirmation");

  await act(async () => question().dispatchEvent(new dom.window.KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
  assert.equal(question(), null, "Escape backs out");
  assert.equal(document.activeElement, button("[data-job-actions]", "Cancel job"), "focus returns to Cancel job");
  assert.equal(calls.filter(call => call.url.endsWith("/cancel")).length, 0);

  await click(button("[data-job-actions]", "Cancel job"));
  await click(button('[role="group"]', "Cancel job"));
  assert.ok(calls.some(call => call.url === "/api/v1/tickets/t_1/cancel" && call.method === "POST"), `calls = ${JSON.stringify(calls)}`);
  assert.equal(refreshed, 1);

  failCancel = true;
  await click(button("[data-job-actions]", "Cancel job"));
  await click(button('[role="group"]', "Cancel job"));
  assert.match(document.querySelector('[data-job-actions] [role="alert"]').textContent, /ticket has already ended/);
  assert.equal(question(), null, "a failed cancel puts the button back");
  assert.equal(document.activeElement, button("[data-job-actions]", "Cancel job"), "and focus with it");
});

test("JobPage stops polling on terminal jobs and restarts polling on Run again", { timeout: 30000 }, async context => {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/jobs/t_1" });
  const previous = new Map();
  for (const name of ["window", "document", "navigator", "HTMLElement", "MouseEvent", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }
  const scheduled = new Map();
  let nextTimerID = 1;
  dom.window.setTimeout = (fn, delay) => {
    const id = nextTimerID++;
    scheduled.set(id, { fn, delay });
    return id;
  };
  dom.window.clearTimeout = id => { scheduled.delete(id); };

  const ticketRequests = [];
  const responses = [
    { ticket: { ...ticket, state: "working" }, entries: [], runs: [{ id: "run_1", status: "running", started_at: now }] },
    { ticket: { ...ticket, state: "done", pr_number: 12, pr_url: "https://github.com/owner/repo/pull/12", pr_state: "merged" }, entries: [], runs: [{ id: "run_1", status: "succeeded", started_at: now, ended_at: now }] },
    { ticket: { ...ticket, state: "working" }, entries: [], runs: [{ id: "run_1", status: "succeeded", started_at: now, ended_at: now }, { id: "run_2", status: "queued" }] },
  ];
  let responseIndex = 0;
  let rerunCalls = 0;
  globalThis.fetch = async (url, init = {}) => {
    if (url === "/api/v1/tickets/t_1" && (!init.method || init.method === "GET")) {
      const payload = responses[Math.min(responseIndex++, responses.length - 1)];
      ticketRequests.push(payload.ticket.state);
      return { ok: true, status: 200, json: async () => payload };
    }
    if (url === "/api/v1/tickets/t_1/rerun" && init.method === "POST") {
      rerunCalls++;
      return { ok: true, status: 200, json: async () => ({ ...ticket, state: "working" }) };
    }
    return { ok: true, status: 200, json: async () => ({ events: [], cursor: 0 }) };
  };
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;
  const server = await createServer({ server: { middlewareMode: true, hmr: false }, appType: "custom", logLevel: "silent" });
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(document.getElementById("root"));
  context.after(async () => {
    await act(async () => root.unmount());
    await server.close();
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else delete globalThis[name];
    }
  });
  const { JobPage } = await server.ssrLoadModule("/src/job/page.jsx");
  await act(async () => root.render(React.createElement(JobPage, { jobID: "t_1" })));

  assert.deepEqual(ticketRequests, ["working"]);
  const pollTimers = () => [...scheduled.entries()].filter(([, entry]) => entry.delay === 2000);
  assert.ok(pollTimers().length >= 1, "active job should schedule a 2s poll timer");

  // Fire scheduled 2s timers; ticket transitions to terminal done+merged state.
  for (const [id, entry] of pollTimers()) {
    scheduled.delete(id);
    await act(async () => { await entry.fn(); });
  }
  assert.deepEqual(ticketRequests, ["working", "done"]);
  assert.equal(pollTimers().length, 0, "terminal job must stop scheduling 2s poll timers");

  // Clicking Run again restarts polling.
  const rerunButton = [...document.querySelectorAll("[data-job-actions] button")].find(button => button.textContent.includes("Run again"));
  assert.ok(rerunButton, "expected Run again button on terminal job");
  await act(async () => rerunButton.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
  assert.equal(rerunCalls, 1);
  assert.deepEqual(ticketRequests, ["working", "done", "working"]);
  assert.ok(pollTimers().length >= 1, "clicking Run again must restart 2s polling");
});

test("pollJob stops only on terminal states with no active run and no open or shipping PR", { timeout: 30000 }, async context => {
  const server = await createServer({ server: { middlewareMode: true, hmr: false }, appType: "custom", logLevel: "silent" });
  context.after(() => server.close());
  const { pollJob } = await server.ssrLoadModule("/src/job/page.jsx");

  assert.equal(pollJob(null), true);
  assert.equal(pollJob({ ticket: { ...ticket, state: "working" }, runs: [] }), true);
  assert.equal(pollJob({ ticket: { ...ticket, state: "waiting", gate: { step: "approve-spec", message: "Build this spec?" } }, runs: [{ id: "run_1", status: "waiting", ended_at: now }] }), true);
  assert.equal(pollJob({ ticket: { ...ticket, state: "pr_ready", pr_number: 1, pr_url: "https://github.com/owner/repo/pull/1", pr_state: "open" }, runs: [] }), true);
  assert.equal(pollJob({ ticket: { ...ticket, state: "pr_ready", pr_number: 1, pr_url: "https://github.com/owner/repo/pull/1", pr_state: "open", shipping: '{"since":"2026-11-27T15:00:00Z","head":"abc"}' }, runs: [] }), true);
  assert.equal(pollJob({ ticket: { ...ticket, state: "done" }, runs: [{ id: "run_1", status: "succeeded", ended_at: now }] }), false);
  assert.equal(pollJob({ ticket: { ...ticket, state: "done", pr_number: 1, pr_url: "https://github.com/owner/repo/pull/1", pr_state: "merged" }, runs: [{ id: "run_1", status: "succeeded", ended_at: now }] }), false);
  assert.equal(pollJob({ ticket: { ...ticket, state: "failed" }, runs: [{ id: "run_1", status: "failed", ended_at: now }] }), false);
  assert.equal(pollJob({ ticket: { ...ticket, state: "cancelled" }, runs: [{ id: "run_1", status: "cancelled", ended_at: now }] }), false);
  assert.equal(pollJob({ ticket: { ...ticket, state: "cancelled" }, runs: [{ id: "run_1", status: "cancelled" }] }), true);
  assert.equal(pollJob({ ticket: { ...ticket, state: "cancelled" }, runs: [{ id: "run_1", status: "running" }] }), true);
  assert.equal(pollJob({ ticket: { ...ticket, state: "failed", pr_number: 1, pr_url: "https://github.com/owner/repo/pull/1", pr_state: "open" }, runs: [{ id: "run_1", status: "failed", ended_at: now }] }), true);
  assert.equal(pollJob({ ticket: { ...ticket, state: "done", shipping: '{"hold":""}' }, runs: [{ id: "run_1", status: "succeeded", ended_at: now }] }), true);
});

test("JobView shows the Merge gate panel for low, medium, and high verdicts and omits it when absent", { timeout: 30000 }, async context => {
  const server = await createServer({ server: { middlewareMode: true, hmr: false }, appType: "custom", logLevel: "silent" });
  context.after(() => server.close());
  const { JobView } = await server.ssrLoadModule("/src/job/page.jsx");
  const page = overrides => renderToStaticMarkup(React.createElement(JobView, {
    detail: {
      ticket: { ...ticket, state: "pr_ready", pr_number: 42, pr_url: "https://github.com/owner/repo/pull/42", pr_state: "open", ...overrides },
      runs: [{ id: "run_1", status: "succeeded", started_at: now, ended_at: now }],
    },
  }));

  const approvedLow = page({
    state: "done",
    pr_state: "merged",
    merge_gate_decision: "approve",
    merge_gate_risk: "low",
    merge_gate_reason: "Low-risk UI copy fix covered by unit tests.",
  });
  assert.match(approvedLow, /<section data-slot="panel" aria-labelledby="[^"]+" class="[^"]*" data-merge-gate="true" data-decision="approve" data-risk="low">/);
  assert.match(approvedLow, /<h2 id="[^"]+" class="[^"]*">Merge gate<\/h2>/);
  assert.match(approvedLow, /data-andon="done" data-merge-decision="true"><svg[^>]*lucide-shield-check[^>]*>.*?<\/svg>Approved<\/span>/);
  assert.match(approvedLow, /data-slot="badge" class="[^"]*\brisk-badge" data-risk="low"[^>]*>Low<\/span>/);
  assert.match(approvedLow, /Low-risk UI copy fix covered by unit tests\./);
  assert.ok(approvedLow.indexOf("data-merge-gate") < approvedLow.indexOf("Attempt 1"), "merge gate panel sits before attempts");

  const mediumRisk = page({
    merge_gate_decision: "approve",
    merge_gate_risk: "medium",
    merge_gate_reason: "Changes API response schema.",
  });
  assert.match(mediumRisk, /data-merge-gate="true" data-decision="approve" data-risk="medium"/);
  assert.match(mediumRisk, /<\/svg>Approved<\/span>/);
  assert.match(mediumRisk, /data-slot="badge" class="[^"]*\brisk-badge" data-risk="medium"[^>]*>Medium<\/span>/);
  assert.match(mediumRisk, /Changes API response schema\./);

  const highRisk = page({
    merge_gate_decision: "human_review",
    merge_gate_risk: "high",
    merge_gate_reason: "Alters authentication token handling and session cookies.",
  });
  assert.match(highRisk, /data-merge-gate="true" data-decision="human_review" data-risk="high"/);
  assert.match(highRisk, /data-andon="attention" data-merge-decision="true"><svg[^>]*lucide-shield-alert[^>]*>.*?<\/svg>Human review<\/span>/);
  assert.match(highRisk, /<span data-slot="status-badge"[^>]*\brisk-badge" data-andon="attention" data-risk="high"[^>]*><svg[^>]*lucide-hand[^>]*>.*?<\/svg>High<\/span>/);
  assert.match(highRisk, /Alters authentication token handling and session cookies\./);

  const reasonOnly = page({ merge_gate_reason: "Held for manual verification." });
  assert.match(reasonOnly, /data-merge-gate="true"/);
  assert.match(reasonOnly, /Held for manual verification\./);
  assert.doesNotMatch(reasonOnly, /\brisk-badge\b/);
  assert.doesNotMatch(reasonOnly, /data-merge-decision/);

  const absent = page({});
  assert.doesNotMatch(absent, /data-merge-gate/, "panel is omitted when no merge-gate fields exist");
  assert.doesNotMatch(absent, /\brisk-badge\b/);
});

test("failed jobs past checkout with a checkpoint show Retry from <step> alongside Run again", { timeout: 30000 }, async context => {
  const server = await createServer({ server: { middlewareMode: true, hmr: false }, appType: "custom", logLevel: "silent" });
  context.after(() => server.close());
  const { JobView, resumableStep } = await server.ssrLoadModule("/src/job/page.jsx");
  const page = detail => renderToStaticMarkup(React.createElement(JobView, { detail }));
  const presetSteps = [{ name: "checkout", agents: [] }, { name: "implement", agents: [] }, { name: "review", agents: [] }, { name: "publish", agents: [] }];

  const failedAtReview = page({
    ticket: { ...ticket, state: "failed" },
    steps: presetSteps,
    runs: [{
      id: "run_1",
      status: "failed",
      failed_step: "review",
      checkpoint: true,
      started_at: now,
      ended_at: now,
      stages: [
        { name: "checkout", state: "succeeded" },
        { name: "implement", state: "succeeded" },
        { name: "review", state: "failed", error: "exit 1" },
        { name: "publish", state: "skipped" },
      ],
    }],
  });
  assert.match(failedAtReview, />Retry from review<\/button>/);
  assert.match(failedAtReview, />Run again<\/button>/);

  // Checkout failure or missing checkpoint must not show Retry from <step>.
  const failedAtCheckout = page({
    ticket: { ...ticket, state: "failed" },
    steps: presetSteps,
    runs: [{ id: "run_1", status: "failed", failed_step: "checkout", checkpoint: true, started_at: now, ended_at: now }],
  });
  assert.doesNotMatch(failedAtCheckout, /Retry from/);
  assert.match(failedAtCheckout, />Run again<\/button>/);

  const noCheckpoint = page({
    ticket: { ...ticket, state: "failed" },
    steps: presetSteps,
    runs: [{ id: "run_1", status: "failed", failed_step: "review", checkpoint: false, started_at: now, ended_at: now }],
  });
  assert.doesNotMatch(noCheckpoint, /Retry from/);
  assert.match(noCheckpoint, />Run again<\/button>/);

  // Non-failed jobs never offer Retry from <step>.
  assert.equal(resumableStep("done", { failed_step: "review", checkpoint: true }, presetSteps), "");
  assert.equal(resumableStep("failed", { failed_step: "publish", checkpoint: true }, presetSteps), "publish");
});

test("clicking Retry from <step> posts from_step to /rerun and refreshes", { timeout: 30000 }, async context => {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/jobs/t_1" });
  const previous = new Map();
  for (const name of ["window", "document", "navigator", "HTMLElement", "MouseEvent", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }
  const calls = [];
  globalThis.fetch = async (url, init = {}) => {
    calls.push({ url, method: init.method || "GET", body: init.body });
    if (url.endsWith("/rerun")) {
      return { ok: true, status: 200, json: async () => ({ ...ticket, state: "working" }) };
    }
    return { ok: true, status: 200, json: async () => ({ events: [], cursor: 0 }) };
  };
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;
  const server = await createServer({ server: { middlewareMode: true, hmr: false }, appType: "custom", logLevel: "silent" });
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(document.getElementById("root"));
  context.after(async () => {
    await act(async () => root.unmount());
    await server.close();
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else delete globalThis[name];
    }
  });
  const { JobView } = await server.ssrLoadModule("/src/job/page.jsx");
  let refreshed = 0;
  const detail = {
    ticket: { ...ticket, state: "failed" },
    steps: [{ name: "checkout", agents: [] }, { name: "implement", agents: [] }, { name: "review", agents: [] }],
    runs: [{ id: "run_1", status: "failed", failed_step: "review", checkpoint: true, started_at: now, ended_at: now }],
  };
  await act(async () => root.render(React.createElement(JobView, { detail, onChange: () => { refreshed++; } })));

  const retryButton = [...document.querySelectorAll("[data-job-actions] button")].find(button => button.textContent.includes("Retry from review"));
  assert.ok(retryButton, "expected Retry from review button");
  await act(async () => retryButton.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
  const rerunCall = calls.find(call => call.url === "/api/v1/tickets/t_1/rerun" && call.method === "POST");
  assert.ok(rerunCall, `calls = ${JSON.stringify(calls)}`);
  assert.deepEqual(JSON.parse(rerunCall.body), { from_step: "review" });
  assert.equal(refreshed, 1);

  const fullButton = [...document.querySelectorAll("[data-job-actions] button")].find(button => button.textContent.includes("Run again"));
  assert.ok(fullButton, "expected Run again button");
  await act(async () => fullButton.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
  const fullCall = calls.filter(call => call.url === "/api/v1/tickets/t_1/rerun" && call.method === "POST")[1];
  assert.equal(fullCall.body, undefined, "Run again must send no body");
});

test("JobView displays non-empty job inputs under job facts and omits empty ones", { timeout: 30000 }, async context => {
  const server = await createServer({ server: { middlewareMode: true, hmr: false }, appType: "custom", logLevel: "silent" });
  context.after(() => server.close());
  const { JobView } = await server.ssrLoadModule("/src/job/page.jsx");
  const page = vars => renderToStaticMarkup(React.createElement(JobView, {
    detail: {
      ticket: { ...ticket, state: "done", vars },
      runs: [{ id: "run_1", status: "succeeded", started_at: now, ended_at: now }],
    },
  }));

  const withInputs = page({ region: "us-east-1", environment: "staging", notes: "", repo: "owner/repo" });
  assert.match(withInputs, /<dt[^>]*>Inputs<\/dt>/);
  assert.match(withInputs, /<code[^>]*>environment<\/code><span>staging<\/span>/);
  assert.match(withInputs, /<code[^>]*>region<\/code><span>us-east-1<\/span>/);
  assert.doesNotMatch(withInputs, /<code[^>]*>notes<\/code>/, "empty input value is omitted");
  assert.doesNotMatch(withInputs, /<code[^>]*>repo<\/code>/, "built-in repo is omitted from Inputs");

  const onlyEmpty = page({ notes: "" });
  assert.doesNotMatch(onlyEmpty, /<dt[^>]*>Inputs<\/dt>/);

  const absent = page(undefined);
  assert.doesNotMatch(absent, /<dt[^>]*>Inputs<\/dt>/);
});

test("admin Delete job asks in place, then calls DELETE /api/v1/tickets/{id} and navigates to #/jobs, or shows an error", { timeout: 30000 }, async context => {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/jobs/t_1" });
  const previous = new Map();
  for (const name of ["window", "document", "navigator", "HTMLElement", "MouseEvent", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }
  const calls = [];
  let failDelete = false;
  globalThis.fetch = async (url, init = {}) => {
    calls.push({ url, method: init.method || "GET" });
    if (url === "/api/v1/tickets/t_1" && init.method === "DELETE") {
      if (failDelete) return { ok: false, status: 409, json: async () => ({ error: "the job is still running" }) };
      return { ok: true, status: 204, json: async () => null };
    }
    return { ok: true, status: 200, json: async () => ({ events: [], cursor: 0 }) };
  };
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;
  const server = await createServer({ server: { middlewareMode: true, hmr: false }, appType: "custom", logLevel: "silent" });
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(document.getElementById("root"));
  context.after(async () => {
    await act(async () => root.unmount());
    await server.close();
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else delete globalThis[name];
    }
  });
  const { JobView } = await server.ssrLoadModule("/src/job/page.jsx");
  const detail = {
    ticket: { ...ticket, state: "pr_ready", pr_number: 12, pr_url: "https://github.com/owner/repo/pull/12", pr_state: "open", pr_state_at: now },
    runs: [{ id: "run_1", status: "succeeded", started_at: now, ended_at: now }],
  };
  await act(async () => root.render(React.createElement(JobView, { detail, role: "admin" })));

  const question = '[data-job-actions] [role="group"][aria-label="Delete this job?"]';
  const deleteButton = () => [...document.querySelectorAll("[data-job-actions] > button")].find(button => button.textContent.trim() === "Delete job");
  const confirmButton = () => [...document.querySelectorAll(`${question} button`)].find(button => button.textContent.trim() === "Delete job");
  const cancelConfirmButton = () => [...document.querySelectorAll(`${question} button`)].find(button => button.textContent.trim() === "Keep");

  assert.ok(deleteButton(), "expected Delete button for admin on needs_you job");
  assert.equal(confirmButton(), undefined, "confirmation is hidden until Delete is clicked");

  // Step 1: clicking Delete opens inline confirmation without sending DELETE yet.
  await act(async () => deleteButton().dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
  assert.ok(confirmButton(), "expected the Delete job confirmation");
  assert.ok(cancelConfirmButton(), "expected Keep to back out");
  assert.match(document.querySelector(question).textContent, /Its attempts, logs and history go for good/);
  assert.equal(calls.filter(call => call.method === "DELETE").length, 0);

  // Dismissing confirmation hides Confirm delete without sending DELETE.
  await act(async () => cancelConfirmButton().dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
  assert.ok(deleteButton(), "expected Delete button back after Cancel");
  assert.equal(confirmButton(), undefined);
  assert.equal(calls.filter(call => call.method === "DELETE").length, 0);

  // Failed DELETE shows alert and keeps the user on the job page.
  failDelete = true;
  await act(async () => deleteButton().dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
  await act(async () => confirmButton().dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
  assert.match(document.querySelector('[data-job-actions] [role="alert"]').textContent, /the job is still running/);
  assert.equal(window.location.hash, "#/jobs/t_1");

  // Confirmed DELETE succeeds and navigates back to #/jobs.
  failDelete = false;
  await act(async () => deleteButton().dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
  await act(async () => confirmButton().dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
  assert.equal(calls.filter(call => call.url === "/api/v1/tickets/t_1" && call.method === "DELETE").length, 2);
  assert.equal(window.location.hash, "#/jobs");
});

test("waiting job renders Gate panel with escaped <pre> details, timing, waiting pipeline step, totals, and viewer hiding", { timeout: 30000 }, async context => {
  const server = await createServer({ server: { middlewareMode: true, hmr: false }, appType: "custom", logLevel: "silent" });
  context.after(() => server.close());
  const { JobView, formatCountdown } = await server.ssrLoadModule("/src/job/page.jsx");
  const page = (detail, role = "admin") => renderToStaticMarkup(React.createElement(JobView, { detail, role }));

  const baseNow = Date.parse("2026-11-28T12:00:00Z");
  assert.equal(formatCountdown("2026-11-28T12:00:45Z", baseNow), "45s");
  assert.equal(formatCountdown("2026-11-28T12:05:30Z", baseNow), "5m 30s");
  assert.equal(formatCountdown("2026-11-28T14:15:00Z", baseNow), "2h 15m");
  assert.equal(formatCountdown("2026-11-30T15:00:00Z", baseNow), "2d 3h");
  assert.equal(formatCountdown("2026-11-28T11:59:59Z", baseNow), "Timed out");
  assert.equal(formatCountdown("", baseNow), "");

  const future = new Date(Date.now() + 2 * 60 * 60 * 1000).toISOString();
  const detail = {
    ticket: {
      ...ticket,
      state: "waiting",
      gate: {
        step: "approve-spec",
        message: "Build this spec?",
        details: "# Spec\n<script>alert('xss')</script><img src=x onerror=alert(1)>",
        waiting_since: now,
        timeout_at: future,
      },
    },
    figures: {
      ticket_id: "t_1",
      elapsed: 125_000_000_000, // 2m 5s in nanoseconds (excluding wait time)
      tokens: 42_000,
      cost: 0.35,
    },
    steps: [
      { name: "checkout", agents: [] },
      { name: "spec", agents: [] },
      { name: "approve-spec", agents: [] },
      { name: "implement", agents: [] },
    ],
    runs: [{
      id: "run_1",
      status: "waiting",
      runner: "runner-1",
      started_at: now,
      ended_at: now,
      stages: [
        { name: "checkout", kind: "script", state: "succeeded", duration_millis: 5000 },
        { name: "spec", kind: "agent", state: "succeeded", duration_millis: 120000, tokens: 42000, cost: 0.35 },
        { name: "approve-spec", kind: "gate", state: "waiting", duration_millis: 0 },
        { name: "implement", kind: "agent", state: "skipped" },
      ],
    }],
  };

  const asAdmin = page(detail, "admin");
  assert.match(asAdmin, /data-slot="status-badge"[^>]*data-andon="attention"><svg[^>]*lucide-hand[^>]*>.*?<\/svg>Needs approval<\/span>/);
  assert.match(asAdmin, /<section data-gate="true" aria-labelledby="job-gate" class="[^"]*border-\(--status-attention\)/, "the gate is edged in the attention colour");
  assert.match(asAdmin, /<h2 id="job-gate"[^>]*>Gate<\/h2>/);
  assert.match(asAdmin, /<code data-slot="code" class="[^"]*" data-gate-step="true">approve-spec<\/code>/);
  assert.match(asAdmin, /Build this spec\?/);
  assert.match(asAdmin, /<pre data-slot="code-block" class="[^"]*" data-gate-details="true" tabindex="0" aria-label="Gate details"># Spec\n&lt;script&gt;alert\(&#x27;xss&#x27;\)&lt;\/script&gt;&lt;img src=x onerror=alert\(1\)&gt;<\/pre>/);
  assert.doesNotMatch(asAdmin, /<script>/, "gate details must never render raw HTML");
  assert.match(asAdmin, /Paused <time dateTime=/);
  assert.match(asAdmin, /Times out in <time dateTime=/);
  assert.match(asAdmin, />Approve<\/button>/);
  assert.match(asAdmin, />Deny<\/button>/);
  assert.match(asAdmin, /aria-label="Reason"/);
  assert.match(asAdmin, />Cancel job<\/button>/);
  assert.doesNotMatch(asAdmin, />Run again<\/button>/);
  assert.doesNotMatch(asAdmin, />Delete job<\/button>/);
  assert.ok(asAdmin.indexOf("data-gate=") < asAdmin.indexOf("Attempt 1"), "Gate panel appears before attempts");
  assert.ok(asAdmin.indexOf("data-gate=") < asAdmin.indexOf("data-job-facts"), "the gate comes straight under the title, before the facts");
  assert.ok(asAdmin.indexOf("data-job-head") < asAdmin.indexOf("data-gate="));

  // Waiting step shows cleanly in both Pipeline and Step list with "Waiting" (not "0s").
  assert.match(asAdmin, /<li data-state="waiting"[^>]*>.*?data-pipeline-name="true"[^>]*>approve-spec<\/span><\/span><span data-pipeline-meta="true"[^>]*>Waiting<\/span>/);
  assert.match(asAdmin, /<li data-step="approve-spec" data-state="waiting"[^>]*>.*?data-step-time="true"[^>]*>Waiting<\/span>/);

  // Combined elapsed time and spend from detail.figures appear in job facts.
  assert.match(asAdmin, /<dt[^>]*>Run time<\/dt><dd[^>]*><span[^>]*>2m 5s<\/span><\/dd>/);
  assert.match(asAdmin, /<dt[^>]*>Spend<\/dt><dd[^>]*><span>42k tokens · \$0\.35<\/span><\/dd>/);

  // Member sees Approve/Deny controls; viewer hides Approve/Deny controls and reason input.
  const asMember = page(detail, "member");
  assert.match(asMember, />Approve<\/button>/);
  assert.match(asMember, />Deny<\/button>/);

  const asViewer = page(detail, "viewer");
  assert.match(asViewer, /<section data-gate="true"/, "viewer still sees gate message and details");
  assert.match(asViewer, /Build this spec\?/);
  assert.doesNotMatch(asViewer, />Approve<\/button>/, "viewer must not see Approve");
  assert.doesNotMatch(asViewer, />Deny<\/button>/, "viewer must not see Deny");
  assert.doesNotMatch(asViewer, /aria-label="Reason"/, "viewer must not see reason input");
  assert.doesNotMatch(asViewer, />Cancel job<\/button>/, "viewer must not see Cancel");
});

test("GatePanel submits Approve and Deny with optional reason and refreshes, or shows error", { timeout: 30000 }, async context => {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/jobs/t_1" });
  const previous = new Map();
  for (const name of ["window", "document", "navigator", "HTMLElement", "MouseEvent", "Event", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }
  const calls = [];
  let failNext = false;
  globalThis.fetch = async (url, init = {}) => {
    calls.push({ url, method: init.method || "GET", body: init.body });
    if (url.endsWith("/approve") || url.endsWith("/deny")) {
      if (failNext) return { ok: false, status: 409, json: async () => ({ error: "ticket is not waiting at a gate" }) };
      return { ok: true, status: 200, json: async () => ({ ...ticket, state: url.endsWith("/approve") ? "working" : "cancelled" }) };
    }
    return { ok: true, status: 200, json: async () => ({ events: [], cursor: 0 }) };
  };
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;
  const server = await createServer({ server: { middlewareMode: true, hmr: false }, appType: "custom", logLevel: "silent" });
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(document.getElementById("root"));
  context.after(async () => {
    await act(async () => root.unmount());
    await server.close();
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else delete globalThis[name];
    }
  });
  const { JobView } = await server.ssrLoadModule("/src/job/page.jsx");
  let refreshed = 0;
  const detail = {
    ticket: {
      ...ticket,
      state: "waiting",
      gate: { step: "approve-prod", message: "Promote to production?", details: "All smoke tests passed.", waiting_since: now },
    },
    runs: [{ id: "run_1", status: "waiting", started_at: now, ended_at: now, stages: [{ name: "approve-prod", kind: "gate", state: "waiting" }] }],
  };
  await act(async () => root.render(React.createElement(JobView, { detail, role: "member", onChange: () => { refreshed++; } })));

  const reasonInput = () => document.querySelector('[data-gate] input[aria-label="Reason"]');
  const approveButton = () => [...document.querySelectorAll("[data-gate] button")].find(b => b.textContent.trim() === "Approve");
  const denyButton = () => [...document.querySelectorAll("[data-gate] button")].find(b => b.textContent.trim() === "Deny");
  const setReason = async value => {
    const input = reasonInput();
    const setter = Object.getOwnPropertyDescriptor(dom.window.HTMLInputElement.prototype, "value").set;
    await act(async () => {
      setter.call(input, value);
      input.dispatchEvent(new dom.window.Event("input", { bubbles: true }));
    });
  };

  // Approve with a reason sends JSON body and refreshes.
  await setReason("Looks good, ship it");
  await act(async () => approveButton().dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
  const approveCall = calls.find(call => call.url === "/api/v1/tickets/t_1/approve" && call.method === "POST");
  assert.ok(approveCall, `calls = ${JSON.stringify(calls)}`);
  assert.deepEqual(JSON.parse(approveCall.body), { reason: "Looks good, ship it" });
  assert.equal(refreshed, 1);
  assert.equal(reasonInput().value, "", "reason clears after successful decision");

  // Deny with a reason sends JSON body and refreshes.
  await setReason("Hold until after freeze");
  await act(async () => denyButton().dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
  const denyCall = calls.find(call => call.url === "/api/v1/tickets/t_1/deny" && call.method === "POST");
  assert.ok(denyCall, `calls = ${JSON.stringify(calls)}`);
  assert.deepEqual(JSON.parse(denyCall.body), { reason: "Hold until after freeze" });
  assert.equal(refreshed, 2);

  // Approve without a reason sends empty POST body.
  await act(async () => approveButton().dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
  const bareApproveCall = calls.filter(call => call.url === "/api/v1/tickets/t_1/approve")[1];
  assert.equal(bareApproveCall.body, undefined);
  assert.equal(refreshed, 3);

  // Conflict error renders alert inside Gate panel.
  failNext = true;
  await act(async () => denyButton().dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
  assert.match(document.querySelector('[data-gate] [role="alert"]').textContent, /ticket is not waiting at a gate/);
});

test("JobView renders parent job link and inline chained pipeline cards below the parent pipeline with child-aware polling", { timeout: 30000 }, async context => {
  const server = await createServer({ server: { middlewareMode: true, hmr: false }, appType: "custom", logLevel: "silent" });
  context.after(() => server.close());
  const { JobView, pollJob } = await server.ssrLoadModule("/src/job/page.jsx");
  const stamp = new Date().toISOString();

  const parentDetail = {
    ticket: {
      id: "t_parent",
      title: "Ship billing v2",
      repo: "owner/repo",
      agent: "feature",
      state: "done",
      source: "linear",
      created_by: "alice",
      created_at: stamp,
      updated_at: stamp,
    },
    steps: [{ name: "checkout", agents: [] }, { name: "build", agents: [] }],
    runs: [{
      id: "run_parent",
      status: "succeeded",
      runner: "vm-main",
      started_at: stamp,
      ended_at: stamp,
      stages: [
        { name: "checkout", state: "succeeded", duration_millis: 2000 },
        { name: "build", state: "succeeded", duration_millis: 10000 },
      ],
    }],
    children: [
      {
        id: "t_child_1",
        pipeline: "gpu-tests",
        state: "running",
        title: "Ship billing v2",
        runner: "vm-gpu-1",
        trigger_origin: "run-gpu",
        steps: [
          { name: "checkout", state: "succeeded", duration_millis: 3000 },
          { name: "benchmark", state: "running" },
        ],
      },
      {
        id: "t_child_2",
        preset: "deploy",
        state: "waiting",
        title: "Ship billing v2",
        runner: "vm-deploy",
        trigger_origin: "on_merge",
        gate_step: "approve-prod",
        gate_message: "Promote to production?",
        steps: [
          { name: "stage", state: "succeeded", duration_millis: 5000 },
          { name: "approve-prod", state: "waiting" },
          { name: "prod", state: "pending" },
        ],
      },
      {
        id: "t_child_3",
        preset: "smoke",
        state: "done",
        title: "Ship billing v2",
        runner: "vm-smoke",
        trigger_origin: "start-smoke",
        summary: "All 42 smoke checks passed.",
        steps: [{ name: "smoke", state: "succeeded", duration_millis: 8000 }],
      },
    ],
  };
  const parentHTML = renderToStaticMarkup(React.createElement(JobView, { detail: parentDetail }));
  assert.match(parentHTML, /<dt[^>]*>Pipeline<\/dt><dd[^>]*><code[^>]*>feature<\/code><\/dd>/);
  assert.doesNotMatch(parentHTML, /Parent job/);
  assert.match(parentHTML, /<section data-slot="panel" aria-labelledby="[^"]+" class="[^"]*" data-chained="true">[\s\S]*?<h2 id="[^"]+"[^>]*>Chained pipelines<\/h2>/);
  assert.ok(parentHTML.indexOf("Attempt 1") < parentHTML.indexOf("data-chained="), "chained pipelines appear connected below the parent pipeline");
  assert.match(parentHTML, /href="#\/jobs\/t_child_1"/);
  assert.match(parentHTML, /data-chained-pipeline="true">gpu-tests<\/span>/);
  assert.match(parentHTML, /data-chained-job="t_child_1".*?data-andon="running"><svg[^>]*animate-spin-running[^>]*>.*?<\/svg>Running<\/span>/);
  assert.match(parentHTML, /From <code[^>]*>run-gpu<\/code>/);
  assert.match(parentHTML, /On vm-gpu-1/);
  assert.match(parentHTML, /aria-label="gpu-tests pipeline"/);
  assert.match(parentHTML, /data-pipeline-name="true"[^>]*>benchmark<\/span><\/span><span data-pipeline-meta="true"[^>]*>Running<\/span>/);

  assert.match(parentHTML, /href="#\/jobs\/t_child_2"/);
  assert.match(parentHTML, /data-chained-pipeline="true">deploy<\/span>/);
  assert.match(parentHTML, /On merge/);
  assert.match(parentHTML, /data-chained-job="t_child_2".*?data-andon="attention"><svg[^>]*lucide-hand[^>]*>.*?<\/svg>Needs approval<\/span>/);
  assert.match(parentHTML, /Waiting at <code[^>]*>approve-prod<\/code>: Promote to production\?/);
  assert.match(parentHTML, />Review gate<\/a>/);
  assert.doesNotMatch(parentHTML, /[—–]/, "no em or en dashes in copy");

  assert.match(parentHTML, /href="#\/jobs\/t_child_3"/);
  assert.match(parentHTML, /All 42 smoke checks passed\./);

  // pollJob keeps polling while any direct child is active (queued, running, waiting, waiting_for_ci)
  // and stops once all direct children finish (done, failed, cancelled, needs_you).
  for (const activeState of ["queued", "running", "waiting", "waiting_for_ci"]) {
    assert.equal(pollJob({
      ...parentDetail,
      children: [{ id: "t_c", preset: "deploy", state: activeState, title: "Child" }],
    }), true, `pollJob must keep polling while child is ${activeState}`);
  }
  for (const endedState of ["done", "failed", "cancelled", "needs_you"]) {
    assert.equal(pollJob({
      ...parentDetail,
      children: [{ id: "t_c", preset: "deploy", state: endedState, title: "Child" }],
    }), false, `pollJob must stop when parent and child are finished (${endedState})`);
  }

  // Child job shows Parent job link and Trigger source, and omits chained pipelines when it has no children.
  const childDetail = {
    ticket: {
      id: "t_child_1",
      title: "Ship billing v2",
      repo: "owner/repo",
      agent: "deploy",
      state: "working",
      source: "trigger",
      parent_ticket_id: "t_parent",
      created_by: "trigger",
      created_at: stamp,
      updated_at: stamp,
    },
    parent_id: "t_parent",
    runs: [],
  };
  const childHTML = renderToStaticMarkup(React.createElement(JobView, { detail: childDetail }));
  assert.match(childHTML, /<dt[^>]*>Parent job<\/dt><dd[^>]*><a data-slot="text-link" href="#\/jobs\/t_parent"[^>]*>t_parent<\/a><\/dd>/);
  assert.match(childHTML, /data-source="trigger".*?<span>Trigger<\/span>/);
  assert.doesNotMatch(childHTML, /data-chained=/);
});

test("gate-resumed runs render as one unified pipeline with pre-gate logs, resolved gate, and collapsed restore", { timeout: 30000 }, async context => {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/jobs/t_1" });
  const previous = new Map();
  for (const name of ["window", "document", "navigator", "HTMLElement", "MouseEvent", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }
  const b64 = text => Buffer.from(text).toString("base64");
  const runEvents = {
    run_1: [
      { type: "step.started", message: "name=checkout", time: "2026-11-29T10:00:00Z" },
      { type: "process.output", stream: "stdout", encoding: "base64", data: b64("Cloned origin/main\n") },
      { type: "step.started", message: "name=spec", time: "2026-11-29T10:00:04Z" },
      { type: "process.output", stream: "stdout", encoding: "base64", data: b64("Wrote design spec\n") },
    ],
    run_2: [
      { type: "step.started", message: "name=checkout", time: "2026-11-29T10:20:00Z" },
      { type: "process.output", stream: "stderr", encoding: "base64", data: b64("Switched to a new branch 'jidoka/t_1'\n") },
      { type: "step.started", message: "name=implement", time: "2026-11-29T10:20:02Z" },
      { type: "process.output", stream: "stdout", encoding: "base64", data: b64("Implemented feature\n") },
    ],
  };
  globalThis.fetch = async url => {
    const match = /\/api\/v1\/runs\/([^/]+)\/events/.exec(url);
    const events = match ? runEvents[match[1]] || [] : [];
    return { ok: true, status: 200, json: async () => ({ events, cursor: events.length }) };
  };
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;
  const server = await createServer({ server: { middlewareMode: true, hmr: false }, appType: "custom", logLevel: "silent" });
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(document.getElementById("root"));
  context.after(async () => {
    await act(async () => root.unmount());
    await server.close();
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else delete globalThis[name];
    }
  });
  const { JobView } = await server.ssrLoadModule("/src/job/page.jsx");

  const detail = {
    ticket: {
      ...ticket,
      state: "done",
      gate: { decision: "approved", decided_by: "alice", reason: "Looks solid" },
    },
    entries: [
      { id: 1, kind: "comment", author: "alice", body: 'Approved gate "approve-spec": Looks solid', created_at: "2026-11-29T10:19:55Z" },
    ],
    steps: [
      { name: "checkout", agents: [] },
      { name: "spec", agents: [] },
      { name: "approve-spec", agents: [] },
      { name: "implement", agents: [] },
    ],
    runs: [
      {
        id: "run_1",
        status: "waiting",
        runner: "vm-1",
        started_at: "2026-11-29T10:00:00Z",
        ended_at: "2026-11-29T10:00:34Z",
        stages: [
          { name: "checkout", kind: "step", state: "succeeded", duration_millis: 4000 },
          { name: "spec", kind: "step", state: "succeeded", duration_millis: 30000 },
          { name: "approve-spec", kind: "gate", state: "waiting", duration_millis: 0 },
          { name: "implement", kind: "step", state: "skipped" },
        ],
      },
      {
        id: "run_2",
        status: "succeeded",
        runner: "vm-2",
        resume_from_step: "implement",
        started_at: "2026-11-29T10:20:00Z",
        ended_at: "2026-11-29T10:20:42Z",
        stages: [
          { name: "checkout", kind: "step", state: "succeeded", duration_millis: 2000 },
          { name: "spec", kind: "step", state: "skipped", outcome: "resumed" },
          { name: "approve-spec", kind: "gate", state: "skipped", outcome: "resumed" },
          { name: "implement", kind: "step", state: "succeeded", duration_millis: 40000 },
        ],
      },
    ],
  };

  await act(async () => root.render(React.createElement(JobView, { detail })));
  for (let i = 0; i < 40 && !document.querySelector("[data-restore] summary"); i++) {
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }

  // Only one Attempt 1 section exists; no Attempt 2 and no stale Waiting status.
  const runSections = [...document.querySelectorAll("section[data-attempt]")];
  assert.equal(runSections.length, 1, "gate-resumed runs must stitch into one logical execution");
  assert.equal(runSections[0].querySelector("header h2").textContent, "Attempt 1");
  assert.match(runSections[0].querySelector("header").textContent, /Succeeded on vm-2/);
  assert.doesNotMatch(runSections[0].textContent, /Attempt 2|waiting on vm-1|Resumed/);

  // Pipeline and step rows show green pre-gate steps, Approved gate with approver/reason, and post-gate step.
  const stepRows = [...document.querySelectorAll("ol[data-steps] > li[data-step]")];
  assert.deepEqual(
    stepRows.map(li => [li.querySelector("[data-step-name]").textContent, li.getAttribute("data-state"), li.querySelector("[data-step-time]").textContent]),
    [
      ["checkout", "succeeded", "4s"],
      ["spec", "succeeded", "30s"],
      ["approve-spec", "approved", "Approved"],
      ["implement", "succeeded", "40s"],
    ],
  );
  assert.equal(stepRows[2].querySelector("[data-step-note]").textContent, "by alice: Looks solid");

  // Pre-gate checkout and spec are collapsed initially and expand to show pre-gate logs (never resumed checkout).
  const checkoutBtn = stepRows[0].querySelector("button[aria-expanded]");
  assert.equal(checkoutBtn.getAttribute("aria-expanded"), "false");
  await act(async () => checkoutBtn.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
  assert.match(stepRows[0].querySelector("[data-log]").textContent, /Cloned origin\/main/);

  const specBtn = stepRows[1].querySelector("button[aria-expanded]");
  await act(async () => specBtn.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
  assert.match(stepRows[1].querySelector("[data-log]").textContent, /Wrote design spec/);

  // Behind-the-scenes workspace restore is tucked into a collapsed <details> under the approved gate.
  const restore = stepRows[2].querySelector("details[data-restore]");
  assert.ok(restore, "expected collapsed workspace-restore detail under approved gate");
  assert.equal(restore.open, false, "successful workspace restore must stay collapsed by default");
  assert.match(restore.querySelector("summary").textContent, /Workspace restored on vm-2/);
  await act(async () => restore.querySelector("summary").dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
  assert.equal(restore.open, true);
  assert.match(restore.querySelector("[data-log]").textContent, /Switched to a new branch/);
});

test("failed workspace restore auto-expands, denied/timed-out gates resolve cleanly, and genuine retries stay separate", { timeout: 30000 }, async context => {
  const server = await createServer({ server: { middlewareMode: true, hmr: false }, appType: "custom", logLevel: "silent" });
  context.after(() => server.close());
  const { JobView } = await server.ssrLoadModule("/src/job/page.jsx");
  const page = detail => renderToStaticMarkup(React.createElement(JobView, { detail }));
  const presetSteps = [
    { name: "checkout", agents: [] },
    { name: "spec", agents: [] },
    { name: "approve-spec", agents: [] },
    { name: "implement", agents: [] },
  ];

  // 1. Failed workspace restore auto-expands <details class="step-restore" open>.
  const restoreFailed = page({
    ticket: { ...ticket, state: "failed", gate: { decision: "approved", decided_by: "alice" } },
    steps: presetSteps,
    runs: [
      {
        id: "run_1",
        status: "waiting",
        runner: "vm-1",
        started_at: now,
        ended_at: now,
        stages: [
          { name: "checkout", kind: "step", state: "succeeded", duration_millis: 4000 },
          { name: "spec", kind: "step", state: "succeeded", duration_millis: 15000 },
          { name: "approve-spec", kind: "gate", state: "waiting" },
          { name: "implement", kind: "step", state: "skipped" },
        ],
      },
      {
        id: "run_2",
        status: "failed",
        runner: "vm-2",
        resume_from_step: "implement",
        started_at: now,
        ended_at: now,
        stages: [
          { name: "checkout", kind: "step", state: "failed", duration_millis: 1000, error: "git fetch exited 128" },
          { name: "spec", kind: "step", state: "skipped", outcome: "resumed" },
          { name: "approve-spec", kind: "gate", state: "skipped", outcome: "resumed" },
          { name: "implement", kind: "step", state: "skipped" },
        ],
      },
    ],
  });
  assert.doesNotMatch(restoreFailed, /Attempt 2/);
  assert.match(restoreFailed, /<details data-slot="disclosure" open="" class="[^"]*" data-restore="true" data-state="failed">/);
  assert.match(restoreFailed, /Workspace restore failed on vm-2/);
  assert.match(restoreFailed, /git fetch exited 128/);

  // 2. Denied gate renders Denied (not stale Waiting).
  const denied = page({
    ticket: { ...ticket, state: "cancelled", gate: { decision: "denied", decided_by: "carol", reason: "Hold off" } },
    steps: presetSteps,
    runs: [{
      id: "run_1",
      status: "waiting",
      runner: "vm-1",
      started_at: now,
      ended_at: now,
      stages: [
        { name: "checkout", kind: "step", state: "succeeded", duration_millis: 3000 },
        { name: "spec", kind: "step", state: "succeeded", duration_millis: 12000 },
        { name: "approve-spec", kind: "gate", state: "waiting" },
        { name: "implement", kind: "step", state: "skipped" },
      ],
    }],
  });
  assert.match(denied, /<li data-step="approve-spec" data-state="denied"[^>]*>.*by carol: Hold off.*Denied/);
  assert.doesNotMatch(denied, /waiting on vm-1/);

  // 3. Timed-out gate renders Timed out (not stale Waiting).
  const timedOut = page({
    ticket: { ...ticket, state: "cancelled", gate: { decision: "timed_out" } },
    steps: presetSteps,
    runs: [{
      id: "run_1",
      status: "waiting",
      runner: "vm-1",
      started_at: now,
      ended_at: now,
      stages: [
        { name: "checkout", kind: "step", state: "succeeded", duration_millis: 3000 },
        { name: "approve-spec", kind: "gate", state: "waiting" },
      ],
    }],
  });
  assert.match(timedOut, /<li data-step="approve-spec" data-state="timed_out"[^>]*>.*Timed out/);
  assert.doesNotMatch(timedOut, /waiting on vm-1/);

  // 4. Genuine retry after failure (checkpoint retry) keeps Attempt 2 and Attempt 1 separate.
  const retryAfterFail = page({
    ticket: { ...ticket, state: "done" },
    steps: presetSteps,
    runs: [
      { id: "run_1", status: "failed", runner: "vm-1", failed_step: "implement", started_at: now, ended_at: now },
      { id: "run_2", status: "succeeded", runner: "vm-2", resume_from_step: "implement", started_at: now, ended_at: now },
    ],
  });
  assert.match(retryAfterFail, /<h2 id="attempt-2"[^>]*>Attempt 2<\/h2>/);
  assert.match(retryAfterFail, /Resumed from <code[^>]*>implement<\/code>/);
  assert.match(retryAfterFail, /<h2 id="attempt-1"[^>]*>Attempt 1<\/h2>/);

  // 5. Manual rerun / PR Steward requeue keeps Attempt 2 and Attempt 1 separate.
  const manualRerun = page({
    ticket: { ...ticket, state: "working" },
    steps: presetSteps,
    runs: [
      { id: "run_1", status: "succeeded", runner: "vm-1", started_at: now, ended_at: now },
      { id: "run_2", status: "running", runner: "vm-2", started_at: now },
    ],
  });
  assert.match(manualRerun, /<h2 id="attempt-2"[^>]*>Attempt 2<\/h2>/);
  assert.match(manualRerun, /<h2 id="attempt-1"[^>]*>Attempt 1<\/h2>/);
});

test("JobPage handles SignedOutError in useRunsEvents, RunAgain, and CancelJob and drops unused useRunEvents", { timeout: 30000 }, async context => {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/jobs/t_1" });
  const previous = new Map();
  for (const name of ["window", "document", "navigator", "HTMLElement", "MouseEvent", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }
  const unauthorized = () => ({ ok: false, status: 401, json: async () => ({ error: "unauthorized" }) });
  const ok = body => ({ ok: true, status: 200, json: async () => body });

  let mode = "events-401";
  let eventFetches = 0;
  globalThis.fetch = async (url, options = {}) => {
    if (/\/api\/v1\/runs\/[^/]+\/events/.test(url)) {
      eventFetches += 1;
      if (mode === "events-401") return unauthorized();
      return ok({ events: [], cursor: 0 });
    }
    if (url === "/api/v1/tickets/t_1/rerun" && options.method === "POST") return unauthorized();
    if (url === "/api/v1/tickets/t_1/cancel" && options.method === "POST") return unauthorized();
    throw new Error(`unexpected ${url}`);
  };
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;
  const server = await createServer({ server: { middlewareMode: true, hmr: false }, appType: "custom", logLevel: "silent" });
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(document.getElementById("root"));
  context.after(async () => {
    await act(async () => root.unmount());
    await server.close();
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else delete globalThis[name];
    }
  });

  const mod = await server.ssrLoadModule("/src/job/page.jsx");
  assert.equal("useRunEvents" in mod, false, "unused useRunEvents helper should be removed");
  const { JobView } = mod;

  // 1. 401 while polling run events calls onSignedOut and does not render a stale error banner.
  let signedOutCalls = 0;
  const onSignedOut = () => { signedOutCalls += 1; };
  const activeDetail = {
    ticket: { ...ticket, state: "working" },
    entries: [],
    runs: [{ id: "run_live", status: "running", runner: "vm-1", started_at: now }],
  };
  await act(async () => root.render(React.createElement(JobView, { detail: activeDetail, onSignedOut })));
  for (let i = 0; i < 40 && signedOutCalls < 1; i++) {
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }
  assert.equal(signedOutCalls, 1, "useRunsEvents must invoke onSignedOut on 401");
  assert.equal(document.querySelector("[data-attempt] [data-slot=error-banner]"), null, "401 should sign out cleanly instead of showing a run error banner");
  assert.equal(eventFetches, 1);

  // 2. 401 on CancelJob calls onSignedOut.
  mode = "ok-events";
  await act(async () => root.render(React.createElement(JobView, { key: "cancel-401", detail: activeDetail, onSignedOut })));
  const cancelBtn = [...document.querySelectorAll("button")].find(btn => btn.textContent.trim() === "Cancel job");
  assert.ok(cancelBtn);
  await act(async () => cancelBtn.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
  const confirmCancel = [...document.querySelectorAll('[role="group"] button')].find(btn => btn.textContent.trim() === "Cancel job");
  await act(async () => confirmCancel.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
  for (let i = 0; i < 40 && signedOutCalls < 2; i++) {
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }
  assert.equal(signedOutCalls, 2, "CancelJob must invoke onSignedOut on 401");

  // 3. 401 on RunAgain calls onSignedOut.
  const finishedDetail = {
    ticket: { ...ticket, state: "failed" },
    entries: [],
    runs: [{ id: "run_done", status: "failed", runner: "vm-1", started_at: now, ended_at: now }],
  };
  await act(async () => root.render(React.createElement(JobView, { key: "rerun-401", detail: finishedDetail, onSignedOut })));
  const rerunBtn = [...document.querySelectorAll("button")].find(btn => btn.textContent.trim() === "Run again");
  assert.ok(rerunBtn);
  await act(async () => rerunBtn.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
  for (let i = 0; i < 40 && signedOutCalls < 3; i++) {
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }
  assert.equal(signedOutCalls, 3, "RunAgain must invoke onSignedOut on 401");
});

test("JobView displays copyable job ID with Copied feedback, execCommand fallback, and unavailable clipboard handling", { timeout: 30000 }, async context => {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/jobs/t_copy123" });
  const previous = new Map();
  for (const name of ["window", "document", "navigator", "HTMLElement", "MouseEvent", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }
  globalThis.fetch = async () => ({ ok: true, status: 200, json: async () => ({ events: [], cursor: 0 }) });
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;

  const copied = [];
  Object.defineProperty(dom.window.navigator, "clipboard", {
    configurable: true,
    value: { writeText: async text => { copied.push(text); } },
  });

  const server = await createServer({ server: { middlewareMode: true, hmr: false }, appType: "custom", logLevel: "silent" });
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(document.getElementById("root"));
  context.after(async () => {
    await act(async () => root.unmount());
    await server.close();
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else delete globalThis[name];
    }
  });

  const { JobView } = await server.ssrLoadModule("/src/job/page.jsx");
  const detail = {
    ticket: { ...ticket, id: "t_copy123", title: "Ship copy button", state: "done" },
    entries: [],
    runs: [],
  };

  // Render as viewer too to verify read-only users still get the copy control.
  await act(async () => root.render(React.createElement(JobView, { detail, role: "viewer" })));

  const idValue = document.querySelector("[data-job-head] [data-job-id] code");
  assert.equal(idValue?.textContent, "t_copy123");
  const copyBtn = document.querySelector('[data-job-head] button[aria-label="Copy job ID t_copy123"]');
  assert.ok(copyBtn, "expected accessible copy job ID button in job header");
  const status = () => document.querySelector('[data-job-head] [data-slot="copy-status"][role="status"]').textContent;
  assert.equal(status(), "");

  const origSetTimeout = dom.window.setTimeout;
  const scheduled = [];
  dom.window.setTimeout = (fn, delay) => {
    if (delay === 1500) { scheduled.push(fn); return 999; }
    return origSetTimeout(fn, delay);
  };
  try {
    // 1. Primary Clipboard API path copies raw ID, shows Copied feedback, and resets after timeout.
    await act(async () => copyBtn.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
    assert.deepEqual(copied, ["t_copy123"]);
    assert.equal(copyBtn.getAttribute("aria-label"), "Copied");
    assert.equal(status(), "Copied", "a screen reader hears that it copied");
    assert.equal(scheduled.length, 1, "copied state must schedule a reset timer");
    await act(async () => scheduled[0]());
    assert.equal(copyBtn.getAttribute("aria-label"), "Copy job ID t_copy123");
    assert.equal(status(), "");

    // 2. Fallback to document.execCommand("copy") when navigator.clipboard is unavailable.
    Object.defineProperty(dom.window.navigator, "clipboard", { configurable: true, value: undefined });
    let execCount = 0;
    let execCopiedText = "";
    dom.window.document.execCommand = cmd => {
      if (cmd === "copy") {
        execCount += 1;
        execCopiedText = dom.window.document.querySelector("textarea[readonly]")?.value || "";
        return true;
      }
      return false;
    };
    await act(async () => root.render(React.createElement(JobView, { detail: { ...detail, ticket: { ...detail.ticket, id: "t_fallback9" } }, role: "admin" })));
    const fallbackBtn = document.querySelector('[data-job-head] button[aria-label="Copy job ID t_fallback9"]');
    assert.ok(fallbackBtn, "switching job ID resets copy button state");
    await act(async () => fallbackBtn.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
    assert.equal(execCount, 1, "should fall back to document.execCommand('copy')");
    assert.equal(execCopiedText, "t_fallback9");
    assert.equal(fallbackBtn.getAttribute("aria-label"), "Copied");

    // 3. When clipboard is completely unavailable, fails gracefully with an alert and no crash.
    dom.window.document.execCommand = () => false;
    await act(async () => root.render(React.createElement(JobView, { detail: { ...detail, ticket: { ...detail.ticket, id: "t_nocopy" } }, role: "admin" })));
    const failBtn = document.querySelector('[data-job-head] button[aria-label="Copy job ID t_nocopy"]');
    assert.ok(failBtn);
    await act(async () => failBtn.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
    assert.equal(failBtn.getAttribute("aria-label"), "Couldn’t copy");
    assert.equal(status(), "Couldn’t copy");
  } finally {
    dom.window.setTimeout = origSetTimeout;
  }
});

test("JobView displays Base branch only when base_branch is set", { timeout: 30000 }, async context => {
  const server = await createServer({ server: { middlewareMode: true, hmr: false }, appType: "custom", logLevel: "silent" });
  context.after(() => server.close());
  const { JobView } = await server.ssrLoadModule("/src/job/page.jsx");
  const page = detail => renderToStaticMarkup(React.createElement(JobView, { detail }));

  const withoutBase = page({ ticket: { ...ticket, state: "done" }, runs: [] });
  assert.doesNotMatch(withoutBase, /<dt[^>]*>Base branch<\/dt>/);

  const withBase = page({ ticket: { ...ticket, state: "done", base_branch: "release/1.2" }, runs: [] });
  assert.match(withBase, /<dt[^>]*>Base branch<\/dt><dd[^>]*><code[^>]*>release\/1\.2<\/code><\/dd>/);
});

test("a failed attempt opens its failing step on its last lines, and a 200 kB log says it was trimmed", { timeout: 30000 }, async context => {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/jobs/t_1" });
  const previous = new Map();
  for (const name of ["window", "document", "navigator", "HTMLElement", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }
  const line = `${"x".repeat(1023)}\n`;
  const output = text => ({ type: "process.output", encoding: "base64", data: Buffer.from(text).toString("base64") });
  const events = [
    { type: "step.started", message: "name=checkout", time: now }, output("Cloned owner/repo\n"),
    { type: "step.started", message: "name=test", time: now }, ...Array.from({ length: 200 }, () => output(line)), output("--- FAIL: TestRetry\n"),
  ];
  globalThis.fetch = async () => ({ ok: true, status: 200, json: async () => ({ events, cursor: events.length }) });
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;
  const server = await createServer({ server: { middlewareMode: true, hmr: false }, appType: "custom", logLevel: "silent" });
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(document.getElementById("root"));
  context.after(async () => {
    await act(async () => root.unmount());
    await server.close();
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else delete globalThis[name];
    }
  });
  const { JobView } = await server.ssrLoadModule("/src/job/page.jsx");
  const detail = {
    ticket: { ...ticket, state: "failed" },
    steps: [{ name: "checkout", agents: [] }, { name: "test", agents: [] }, { name: "publish", agents: [] }],
    runs: [{ id: "run_1", status: "failed", runner: "vm-1", started_at: now, ended_at: now, stages: [
      { name: "checkout", state: "succeeded", duration_millis: 2000 },
      { name: "test", state: "failed", duration_millis: 9000, error: "exit status 1" },
      { name: "publish", state: "skipped" },
    ] }],
  };
  await act(async () => root.render(React.createElement(JobView, { detail })));
  for (let i = 0; i < 50 && !document.querySelector("[data-log]"); i++) await act(() => new Promise(resolve => setTimeout(resolve, 20)));

  const failing = document.querySelector('li[data-step="test"]');
  assert.equal(failing.getAttribute("data-state"), "failed");
  assert.equal(failing.querySelector("button").getAttribute("aria-expanded"), "true", "the failing step is open without a click");
  assert.match(failing.querySelector("[data-step-note]").textContent, /exit status 1/);
  const log = failing.querySelector("[data-log]");
  assert.ok(log.textContent.endsWith("--- FAIL: TestRetry\n"), "its last lines are in the log");
  assert.equal(log.textContent.length, 64 * 1024);
  assert.match(log.className, /font-mono/, "logs set in the mono token");
  assert.match(failing.querySelector("[data-log-trimmed]").textContent, /Showing the last 64 kB of output/);
  assert.equal(document.querySelectorAll("[data-log]").length, 1, "the steps that passed stay closed");
  assert.equal(document.querySelector('li[data-step="checkout"] button').getAttribute("aria-expanded"), "false");
  assert.equal(document.querySelector('li[data-step="publish"] button').disabled, true, "a skipped step has nothing to open");
  assert.match(document.querySelector('[data-pipeline] li[data-state="failed"] [data-pipeline-node]').className, /border-\(--status-stopped\)/, "the pipeline marks where the line stopped");
});

test("every job and step state reads as its andon state, word and icon", { timeout: 30000 }, async context => {
  const server = await createServer({ server: { middlewareMode: true, hmr: false }, appType: "custom", logLevel: "silent" });
  context.after(() => server.close());
  const { jobAndon, stepAndon } = await server.ssrLoadModule("/src/job/states.js");
  const jobs = Object.fromEntries(["failed", "needs_you", "waiting", "running", "waiting_for_ci", "queued", "done", "cancelled"].map(state => [state, (({ state: andon, label }) => [andon, label])(jobAndon(state))]));
  assert.deepEqual(jobs, {
    failed: ["stopped", "Failed"],
    needs_you: ["attention", "Needs you"],
    waiting: ["attention", "Needs approval"],
    running: ["running", "Running"],
    waiting_for_ci: ["running", "Waiting for CI"],
    queued: ["queued", "Queued"],
    done: ["done", "Done"],
    cancelled: ["cancelled", "Cancelled"],
  });
  const merged = jobAndon("done", { pr_state: "merged" });
  assert.equal(merged.label, "Merged");
  assert.equal(merged.icon.displayName || merged.icon.render?.displayName, "GitMerge");
  const steps = Object.fromEntries(["failed", "timed_out", "denied", "waiting", "held", "running", "pending", "succeeded", "approved", "skipped", "cancelled", "unknown"].map(state => [state, stepAndon(state).state]));
  assert.deepEqual(steps, { failed: "stopped", timed_out: "stopped", denied: "stopped", waiting: "attention", held: "attention", running: "running", pending: "queued", succeeded: "done", approved: "done", skipped: "cancelled", cancelled: "cancelled", unknown: "cancelled" });
});

test("a job with no attempt yet says so, and shows the pipeline it will run", { timeout: 30000 }, async context => {
  const server = await createServer({ server: { middlewareMode: true, hmr: false }, appType: "custom", logLevel: "silent" });
  context.after(() => server.close());
  const { JobView } = await server.ssrLoadModule("/src/job/page.jsx");
  const html = renderToStaticMarkup(React.createElement(JobView, { detail: { ticket: { ...ticket, state: "working" }, runs: [], steps: [{ name: "checkout", agents: [] }, { name: "implement", agents: [] }] } }));
  assert.match(html, /data-slot="empty-state"/);
  assert.match(html, />No attempt yet<\/h2>/);
  assert.match(html, /Waiting for a runner/);
  assert.match(html, /aria-label="Planned pipeline"/);
  assert.doesNotMatch(html, /data-slot="figure"/, "a screen with data shows no figure");
  assert.match(html, /<button[^>]*data-pipeline-node="true"[^>]*disabled=""[^>]*aria-label="checkout: Pending"/, "a planned step has nothing to open");
});

// The token layer is styles.css. A job screen that writes its own colour or
// length has stepped outside it, as the primitives may not either.
test("the job screen draws from the tokens: no colour literal, no px or rem, nothing off the grid", async () => {
  const { readdir, readFile } = await import("node:fs/promises");
  const folder = new URL("./job/", import.meta.url);
  const banned = [
    [/#[0-9a-f]{3,8}\b/i, "a hex colour"],
    [/\b(?:rgba?|hsla?|oklch|oklab|lab|lch|color-mix)\(/, "a colour function"],
    [/\d(?:px|rem|em)\b/, "a px, rem or em length"],
    [/[\w:]-\d+\.5\b/, "a half step off the 4px grid"],
    [/\bstyle=\{/, "an inline style"],
    [/className="(?:[^"]*\s)?(?:text-(?:success|warning|danger|info|muted-foreground|faint)|pill|panel|label|prose|page|back-link|page-note|page-warning)(?=[\s"])/, "a legacy class"],
  ];
  for (const name of (await readdir(folder)).filter(file => /\.jsx?$/.test(file))) {
    const code = (await readFile(new URL(name, folder), "utf8")).replace(/\/\/.*$/gm, "").replace(/\/\*[\s\S]*?\*\//g, "");
    for (const [pattern, what] of banned) assert.doesNotMatch(code, pattern, `job/${name} has ${what}`);
    assert.doesNotMatch(code, /components\/legacy\//, `job/${name} imports a legacy component`);
  }
});
