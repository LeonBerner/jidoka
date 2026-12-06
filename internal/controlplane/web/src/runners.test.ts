import { expect, test } from "vitest";
import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { runner, runQueue, UserRole } from "./test-fixtures";


async function load() {
  const [fleet, page, row] = await Promise.all([import("@/runners/fleet"), import("@/runners/runners-page"), import("@/runners/runner-row")]);
  return { ...fleet, ...page, ...row };
}

const ago = (seconds: number) => new Date(Date.now() - seconds * 1000).toISOString();

test("Runners shows each runner and when it last made contact", async context => {
  const { RunnersPage, runnerConfigSnippet, runnerOnline, runnerStartCommand } = await load();
  const now = Date.parse("2026-10-15T20:00:00Z");
  expect(runnerOnline(runner({ lastContact: "2026-10-15T19:59:00Z" }), now)).toBe(true);
  expect(runnerOnline(runner({ lastContact: "2026-10-15T19:58:00Z" }), now)).toBe(false);
  expect(runnerConfigSnippet("https://jidoka.example")).toMatch(/^control_plane: https:\/\/jidoka\.example\ntoken_file: \.jidoka\/runner\.token/);
  expect(runnerConfigSnippet("")).toMatch(/^control_plane: http:\/\/localhost:7331\n/);
  expect(runnerStartCommand).toBe("jidoka runner start");
  const html = renderToStaticMarkup(React.createElement(RunnersPage, { loaded: true, runners: [runner({ name: "mac-mini", lastContact: new Date().toISOString() }), runner({ name: "lost", lastContact: "2026-01-01T00:00:00Z" })] }));
  for (const want of [/mac-mini/, /Online/, /Not responding/, /Last contact/, /1 of 2 online, 0 of 1 slot busy/]) expect(html).toMatch(want);
  const emptyAdmin = renderToStaticMarkup(React.createElement(RunnersPage, { loaded: true, runners: [], role: UserRole.ADMIN }));
  expect(emptyAdmin).toMatch(/href="#\/settings\/tokens"/);
  expect(emptyAdmin).toMatch(/jidoka runner start/);
  const emptyMember = renderToStaticMarkup(React.createElement(RunnersPage, { loaded: true, runners: [], role: UserRole.MEMBER }));
  expect(emptyMember).not.toMatch(/#\/settings\/tokens/);
  expect(emptyMember).toMatch(/Ask an admin/);
  expect(emptyMember).toMatch(/jidoka runner start/);
});

test("Runners shows where each runner runs, its slots and what it is doing", async context => {
  const { RunnersPage, runnerKindLabel } = await load();
  expect(runnerKindLabel("local")).toBe("Local");
  expect(runnerKindLabel("kubernetes")).toBe("Kubernetes");
  expect(runnerKindLabel("docker")).toBe("Docker");
  expect(runnerKindLabel("docker (runsc)")).toBe("Docker (runsc)");
  expect(runnerKindLabel("local (seatbelt)")).toBe("Local (seatbelt)");
  expect(runnerKindLabel("vm (seatbelt)")).toBe("");
  const runners = [
    runner({ name: "cluster", kind: "kubernetes", slots: 4, lastContact: ago(5), jobs: [
      { runId: "r1", jobId: "t_1", title: "Add dark mode", startedAt: ago(120) },
      { runId: "r2", jobId: "t_2", title: "Fix login", startedAt: ago(30) },
    ] }),
    runner({ name: "mac-mini", kind: "local", slots: 1, lastContact: ago(5), jobs: [] }),
    runner({ name: "docker-box", kind: "docker", slots: 2, lastContact: ago(5), jobs: [] }),
    runner({ name: "gvisor-box", kind: "docker (runsc)", slots: 2, lastContact: ago(5), jobs: [] }),
    runner({ name: "sandboxed-mac", kind: "local (seatbelt)", slots: 1, lastContact: ago(5), jobs: [] }),
  ];
  const html = renderToStaticMarkup(React.createElement(RunnersPage, { loaded: true, runners, queue: runQueue({ waiting: 3, oldestQueuedAt: ago(250) }) }));
  for (const want of [/Kubernetes/, /Local/, /Docker<\/span>/, /Docker \(runsc\)/, /Local \(seatbelt\)/, /2 of 4 slots busy/, /0 of 1 slot busy/, /5 of 5 online, 2 of 10 slots busy/, /href="#\/jobs\/t_1"/, /Add dark mode/, /Fix login/, /3 runs are waiting for a runner, the oldest for 4m 1\ds/]) expect(html).toMatch(want);
  expect(html).not.toMatch(/cannot start/);
});

test("the queue line says how many runs wait and for how long", async context => {
  const { queueLine, stalled } = await load();
  const now = Date.parse("2026-11-10T09:01:00Z");
  expect(queueLine(undefined, now)).toBe("");
  expect(queueLine(runQueue({ waiting: 0 }), now)).toBe("");
  expect(queueLine(runQueue({ waiting: 1, oldestQueuedAt: "2026-11-10T09:00:20Z" }), now)).toBe("1 run has waited 40s for a runner");
  expect(queueLine(runQueue({ waiting: 2, oldestQueuedAt: "2026-11-10T09:02:00Z" }), now)).toBe("2 runs are waiting for a runner, the oldest for 0s");
  expect(queueLine(runQueue({ waiting: 1 }), now)).toBe("1 run is waiting for a runner");
  expect(stalled([runner({ lastContact: "2026-11-10T08:00:00Z" })], runQueue({ waiting: 1 }), now)).toBe(true);
  expect(stalled([runner({ lastContact: "2026-11-10T09:00:30Z" })], runQueue({ waiting: 1 }), now)).toBe(false);
  expect(stalled([], runQueue({ waiting: 0 }), now)).toBe(false);
});

test("the slot meter is one compact bar and the count in words, at any size", async context => {
  const { SlotMeter } = await load();
  const meter = renderToStaticMarkup(React.createElement(SlotMeter, { busy: 2, slots: 4 }));
  expect(meter).toMatch(/data-slot="meter"/);
  expect(meter).toMatch(/>2 of 4 slots busy</);
  expect(meter).toMatch(/width:50%/);
  const large = renderToStaticMarkup(React.createElement(SlotMeter, { busy: 8, slots: 32 }));
  expect((large.match(/<span/g) || []).length, "a large runner gets one bar, not 32 segments").toBe(3);
  expect(large).toMatch(/width:25%/);
});

test("Runners shows the agent harnesses each runner has", async context => {
  const { RunnersPage, runnerHarnesses } = await load();
  expect(runnerHarnesses(runner({ harnesses: ["steps", "agy", "claude"] }))).toStrictEqual(["agy", "claude"]);
  expect(runnerHarnesses(runner({ harnesses: ["steps"] }))).toStrictEqual([]);
  const html = renderToStaticMarkup(React.createElement(RunnersPage, { loaded: true, runners: [runner({ name: "vm", harnesses: ["steps", "agy", "claude"], lastContact: new Date().toISOString() }), runner({ name: "old", harnesses: ["steps"], lastContact: new Date().toISOString() })] }));
  expect(html).toMatch(/<span>Antigravity<\/span>.*<span>Claude Code<\/span>/);
  expect((html.match(/data-runner-harnesses/g) || []).length).toBe(1);
});

test("Runners says which harness queued runs wait for, and offers to remove idle offline runners", async context => {
  const { RunnersPage, harnessWaits, removable } = await load();
  expect(harnessWaits(undefined)).toStrictEqual([]);
  expect(harnessWaits(runQueue({ waiting: 3, blocked: [{ harnesses: ["codex"], waiting: 2 }, { harnesses: ["agy", "claude"], waiting: 1 }] }))).toStrictEqual([
    "2 runs are waiting for a runner with Codex",
    "1 run is waiting for a runner with Antigravity and Claude Code",
  ]);
  const now = Date.parse("2026-11-10T09:01:00Z");
  expect(removable(runner({ lastContact: "2026-11-01T09:00:00Z", jobs: [] }), now)).toBe(true);
  expect(removable(runner({ lastContact: "2026-11-01T09:00:00Z", jobs: [{ runId: "r1" }] }), now), "a runner holding a job stays").toBe(false);
  expect(removable(runner({ lastContact: "2026-11-10T09:00:30Z", jobs: [] }), now), "an online runner stays").toBe(false);

  const runners = [
    runner({ name: "laptop", harnesses: ["steps", "claude"], probed: true, lastContact: ago(5), jobs: [] }),
    runner({ name: "old-laptop", lastContact: "2026-01-01T00:00:00Z", jobs: [] }),
  ];
  const html = renderToStaticMarkup(React.createElement(RunnersPage, { loaded: true, runners, queue: runQueue({ waiting: 1, blocked: [{ harnesses: ["codex"], waiting: 1 }] }) }));
  expect(html).toMatch(/1 run is waiting for a runner with Codex\. No online runner has it\./);
  expect(html).toMatch(/Install the harness on a runner/);
  expect((html.match(/aria-label="Remove /g) || []).length).toBe(1);
  expect(html).toMatch(/aria-label="Remove old-laptop"/);
  const two = renderToStaticMarkup(React.createElement(RunnersPage, { loaded: true, runners, queue: runQueue({ waiting: 1, blocked: [{ harnesses: ["agy", "codex"], waiting: 1 }] }) }));
  expect(two).toMatch(/1 run is waiting for a runner with Antigravity and Codex\. No online runner has them\./);
  const shared = renderToStaticMarkup(React.createElement(RunnersPage, { loaded: true, runners, queue: runQueue({ waiting: 3, blocked: [{ harnesses: ["codex"], waiting: 2 }, { harnesses: ["codex"], waiting: 1 }] }) }));
  expect(shared).toMatch(/No online runner has it\./);
  const clear = renderToStaticMarkup(React.createElement(RunnersPage, { loaded: true, runners, queue: runQueue({ waiting: 1 }) }));
  expect(clear).not.toMatch(/waiting for a runner with/);
});

test("Runners shows each runner's label pills and missing label warnings", async context => {
  const { RunnersPage, runnerLabels, harnessWaits } = await load();
  expect(runnerLabels(runner({ labels: ["arm64", "macos"] }))).toStrictEqual(["arm64", "macos"]);
  expect(runnerLabels(runner({}))).toStrictEqual([]);
  expect(harnessWaits(runQueue({ waiting: 2, blocked: [{ labels: ["gpu"], waiting: 1 }, { harnesses: ["codex"], labels: ["arm64", "macos"], waiting: 1 }] }))).toStrictEqual([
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
  expect((html.match(/data-runner-labels/g) || []).length).toBe(1);
  expect(html).toMatch(/<code[^>]*role="listitem"[^>]*>arm64<\/code><code[^>]*role="listitem"[^>]*>macos<\/code>/);
  expect(html).toMatch(/1 run is waiting for a runner with label gpu\. No online runner has it\./);
  expect(html).toMatch(/Add the label to a runner in runner\.yaml/);
});
