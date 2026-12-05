import assert from "node:assert/strict";
import test from "node:test";
import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { testVite } from "./test-vite.js";
import { contract, runner, runQueue } from "./test-fixtures.js";

const { UserRole } = await contract();

async function load(context) {
  const server = await testVite();
  const [fleet, page, row] = await Promise.all(["/src/runners/fleet.ts", "/src/runners/runners-page.tsx", "/src/runners/runner-row.tsx"].map(file => server.ssrLoadModule(file)));
  return { ...fleet, ...page, ...row };
}

const ago = seconds => new Date(Date.now() - seconds * 1000).toISOString();

test("Runners shows each runner and when it last made contact", async context => {
  const { RunnersPage, runnerConfigSnippet, runnerOnline, runnerStartCommand } = await load(context);
  const now = Date.parse("2026-10-15T20:00:00Z");
  assert.equal(runnerOnline(runner({ lastContact: "2026-10-15T19:59:00Z" }), now), true);
  assert.equal(runnerOnline(runner({ lastContact: "2026-10-15T19:58:00Z" }), now), false);
  assert.match(runnerConfigSnippet("https://jidoka.example"), /^control_plane: https:\/\/jidoka\.example\ntoken_file: \.jidoka\/runner\.token/);
  assert.match(runnerConfigSnippet(""), /^control_plane: http:\/\/localhost:7331\n/);
  assert.equal(runnerStartCommand, "jidoka runner start");
  const html = renderToStaticMarkup(React.createElement(RunnersPage, { loaded: true, runners: [runner({ name: "mac-mini", lastContact: new Date().toISOString() }), runner({ name: "lost", lastContact: "2026-01-01T00:00:00Z" })] }));
  for (const want of [/mac-mini/, /Online/, /Not responding/, /Last contact/, /1 of 2 online, 0 of 1 slot busy/]) assert.match(html, want);
  const emptyAdmin = renderToStaticMarkup(React.createElement(RunnersPage, { loaded: true, runners: [], role: UserRole.ADMIN }));
  assert.match(emptyAdmin, /href="#\/settings\/tokens"/);
  assert.match(emptyAdmin, /jidoka runner start/);
  const emptyMember = renderToStaticMarkup(React.createElement(RunnersPage, { loaded: true, runners: [], role: UserRole.MEMBER }));
  assert.doesNotMatch(emptyMember, /#\/settings\/tokens/);
  assert.match(emptyMember, /Ask an admin/);
  assert.match(emptyMember, /jidoka runner start/);
});

test("Runners shows where each runner runs, its slots and what it is doing", async context => {
  const { RunnersPage, runnerKindLabel } = await load(context);
  assert.equal(runnerKindLabel("local"), "Local");
  assert.equal(runnerKindLabel("kubernetes"), "Kubernetes");
  assert.equal(runnerKindLabel("docker"), "Docker");
  assert.equal(runnerKindLabel("docker (runsc)"), "Docker (runsc)");
  assert.equal(runnerKindLabel("local (seatbelt)"), "Local (seatbelt)");
  assert.equal(runnerKindLabel("vm (seatbelt)"), "");
  const runners = [
    runner({ name: "cluster", kind: "kubernetes", slots: 4, lastContact: ago(5), jobs: [
      { runId: "r1", jobId: "t_1", title: "Add dark mode", kind: "agent", startedAt: ago(120) },
      { runId: "r2", jobId: "t_2", title: "Fix login", kind: "agent", startedAt: ago(30) },
    ] }),
    runner({ name: "mac-mini", kind: "local", slots: 1, lastContact: ago(5), jobs: [] }),
    runner({ name: "docker-box", kind: "docker", slots: 2, lastContact: ago(5), jobs: [] }),
    runner({ name: "gvisor-box", kind: "docker (runsc)", slots: 2, lastContact: ago(5), jobs: [] }),
    runner({ name: "sandboxed-mac", kind: "local (seatbelt)", slots: 1, lastContact: ago(5), jobs: [] }),
  ];
  const html = renderToStaticMarkup(React.createElement(RunnersPage, { loaded: true, runners, queue: runQueue({ waiting: 3, oldestQueuedAt: ago(250) }) }));
  for (const want of [/Kubernetes/, /Local/, /Docker<\/span>/, /Docker \(runsc\)/, /Local \(seatbelt\)/, /2 of 4 slots busy/, /0 of 1 slot busy/, /5 of 5 online, 2 of 10 slots busy/, /href="#\/jobs\/t_1"/, /Add dark mode/, /Fix login/, /3 runs are waiting for a runner, the oldest for 4m 1\ds/]) assert.match(html, want);
  assert.doesNotMatch(html, /cannot start/);
});

test("the queue line says how many runs wait and for how long", async context => {
  const { queueLine, stalled } = await load(context);
  const now = Date.parse("2026-11-10T09:01:00Z");
  assert.equal(queueLine(undefined, now), "");
  assert.equal(queueLine(runQueue({ waiting: 0 }), now), "");
  assert.equal(queueLine(runQueue({ waiting: 1, oldestQueuedAt: "2026-11-10T09:00:20Z" }), now), "1 run has waited 40s for a runner");
  assert.equal(queueLine(runQueue({ waiting: 2, oldestQueuedAt: "2026-11-10T09:02:00Z" }), now), "2 runs are waiting for a runner, the oldest for 0s");
  assert.equal(queueLine(runQueue({ waiting: 1 }), now), "1 run is waiting for a runner");
  assert.equal(stalled([runner({ lastContact: "2026-11-10T08:00:00Z" })], runQueue({ waiting: 1 }), now), true);
  assert.equal(stalled([runner({ lastContact: "2026-11-10T09:00:30Z" })], runQueue({ waiting: 1 }), now), false);
  assert.equal(stalled([], runQueue({ waiting: 0 }), now), false);
});

test("the slot meter is one compact bar and the count in words, at any size", async context => {
  const { SlotMeter } = await load(context);
  const meter = renderToStaticMarkup(React.createElement(SlotMeter, { busy: 2, slots: 4 }));
  assert.match(meter, /data-slot="meter"/);
  assert.match(meter, />2 of 4 slots busy</);
  assert.match(meter, /width:50%/);
  const large = renderToStaticMarkup(React.createElement(SlotMeter, { busy: 8, slots: 32 }));
  assert.equal((large.match(/<span/g) || []).length, 3, "a large runner gets one bar, not 32 segments");
  assert.match(large, /width:25%/);
});

test("Runners shows the agent harnesses each runner has", async context => {
  const { RunnersPage, runnerHarnesses } = await load(context);
  assert.deepEqual(runnerHarnesses({ harnesses: ["steps", "agy", "claude"] }), ["agy", "claude"]);
  assert.deepEqual(runnerHarnesses({ harnesses: ["steps"] }), []);
  const html = renderToStaticMarkup(React.createElement(RunnersPage, { loaded: true, runners: [runner({ name: "vm", harnesses: ["steps", "agy", "claude"], lastContact: new Date().toISOString() }), runner({ name: "old", harnesses: ["steps"], lastContact: new Date().toISOString() })] }));
  assert.match(html, /<span>Antigravity<\/span>.*<span>Claude Code<\/span>/);
  assert.equal((html.match(/data-runner-harnesses/g) || []).length, 1);
});

test("Runners says which harness queued runs wait for, and offers to remove idle offline runners", async context => {
  const { RunnersPage, harnessWaits, removable } = await load(context);
  assert.deepEqual(harnessWaits(undefined), []);
  assert.deepEqual(harnessWaits(runQueue({ waiting: 3, blocked: [{ harnesses: ["codex"], waiting: 2 }, { harnesses: ["agy", "claude"], waiting: 1 }] })), [
    "2 runs are waiting for a runner with Codex",
    "1 run is waiting for a runner with Antigravity and Claude Code",
  ]);
  const now = Date.parse("2026-11-10T09:01:00Z");
  assert.equal(removable(runner({ lastContact: "2026-11-01T09:00:00Z", jobs: [] }), now), true);
  assert.equal(removable(runner({ lastContact: "2026-11-01T09:00:00Z", jobs: [{ runId: "r1" }] }), now), false, "a runner holding a job stays");
  assert.equal(removable(runner({ lastContact: "2026-11-10T09:00:30Z", jobs: [] }), now), false, "an online runner stays");

  const runners = [
    runner({ name: "laptop", harnesses: ["steps", "claude"], probed: true, lastContact: ago(5), jobs: [] }),
    runner({ name: "old-laptop", lastContact: "2026-01-01T00:00:00Z", jobs: [] }),
  ];
  const html = renderToStaticMarkup(React.createElement(RunnersPage, { loaded: true, runners, queue: runQueue({ waiting: 1, blocked: [{ harnesses: ["codex"], waiting: 1 }] }) }));
  assert.match(html, /1 run is waiting for a runner with Codex\. No online runner has it\./);
  assert.match(html, /Install the harness on a runner/);
  assert.equal((html.match(/aria-label="Remove /g) || []).length, 1);
  assert.match(html, /aria-label="Remove old-laptop"/);
  const two = renderToStaticMarkup(React.createElement(RunnersPage, { loaded: true, runners, queue: runQueue({ waiting: 1, blocked: [{ harnesses: ["agy", "codex"], waiting: 1 }] }) }));
  assert.match(two, /1 run is waiting for a runner with Antigravity and Codex\. No online runner has them\./);
  const shared = renderToStaticMarkup(React.createElement(RunnersPage, { loaded: true, runners, queue: runQueue({ waiting: 3, blocked: [{ harnesses: ["codex"], waiting: 2 }, { harnesses: ["codex"], waiting: 1 }] }) }));
  assert.match(shared, /No online runner has it\./);
  const clear = renderToStaticMarkup(React.createElement(RunnersPage, { loaded: true, runners, queue: runQueue({ waiting: 1 }) }));
  assert.doesNotMatch(clear, /waiting for a runner with/);
});

test("Runners shows each runner's label pills and missing label warnings", async context => {
  const { RunnersPage, runnerLabels, harnessWaits } = await load(context);
  assert.deepEqual(runnerLabels({ labels: ["arm64", "macos"] }), ["arm64", "macos"]);
  assert.deepEqual(runnerLabels(runner({})), []);
  assert.deepEqual(harnessWaits(runQueue({ waiting: 2, blocked: [{ labels: ["gpu"], waiting: 1 }, { harnesses: ["codex"], labels: ["arm64", "macos"], waiting: 1 }] })), [
    "1 run is waiting for a runner with label gpu",
    "1 run is waiting for a runner with Codex and labels arm64 and macos",
  ]);
  const runners = [
    runner({ name: "mac-mini", kind: "local", harnesses: ["steps", "claude"], labels: ["arm64", "macos"], probed: true, lastContact: ago(5), jobs: [] }),
    runner({ name: "plain-vm", kind: "local", harnesses: ["steps", "claude"], labels: [], probed: true, lastContact: ago(5), jobs: [] }),
  ];
  const html = renderToStaticMarkup(React.createElement(RunnersPage, {
    loaded: true,
    runners,
    queue: runQueue({ waiting: 1, blocked: [{ labels: ["gpu"], waiting: 1 }] }),
  }));
  assert.equal((html.match(/data-runner-labels/g) || []).length, 1);
  assert.match(html, /<code[^>]*role="listitem"[^>]*>arm64<\/code><code[^>]*role="listitem"[^>]*>macos<\/code>/);
  assert.match(html, /1 run is waiting for a runner with label gpu\. No online runner has it\./);
  assert.match(html, /Add the label to a runner in runner\.yaml/);
});
