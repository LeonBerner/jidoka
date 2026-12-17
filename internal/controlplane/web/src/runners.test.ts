import { expect, test } from "vitest";
import React from "react";
import { harnessWaits, queueLine, removable, runnerConfigSnippet, runnerHarnesses, runnerOnline, runnerStartCommand, stalled } from "@/runners/fleet";
import { RunnersPage } from "@/runners/runners-page";
import { mockApi } from "./test-api";
import { buttonNamed, click, eventually, markup, query, queryAll, render, staticHtml } from "./test-dom";
import { Isolation, job, JobService, JobState, runner, runQueue, UserRole } from "./test-fixtures";

const ago = (seconds: number) => new Date(Date.now() - seconds * 1000).toISOString();

// seen is what an element shows on screen, without what only a screen reader
// hears. The gap around a dot is the layout's, so it is written as a space.
function seen(element: Element) {
  const copy = element.cloneNode(true) as Element;
  for (const hidden of copy.querySelectorAll(".sr-only")) hidden.remove();
  return copy.textContent?.replace(/\s*·\s*/g, " · ").replace(/\s+/g, " ").trim();
}

function heard(element: Element) {
  const copy = element.cloneNode(true) as Element;
  for (const hidden of copy.querySelectorAll('[aria-hidden="true"]')) hidden.remove();
  return copy.textContent?.replace(/\s+/g, " ").trim();
}

const card = (screen: ParentNode, name: string) => query(`[data-runner="${name}"]`, screen);

const slots = (screen: ParentNode, name: string) => queryAll(`[aria-label="Slots on ${name}"] > li`, screen).map(slot => slot.querySelector("a")
  ? { job: slot.querySelector("a")?.textContent, href: slot.querySelector("a")?.getAttribute("href") }
  : slot.textContent);

test("Runners shows each runner and when it last made contact", () => {
  const now = Date.parse("2026-10-15T20:00:00Z");
  expect(runnerOnline(runner({ lastContact: "2026-10-15T19:59:00Z" }), now)).toBe(true);
  expect(runnerOnline(runner({ lastContact: "2026-10-15T19:58:00Z" }), now)).toBe(false);
  expect(runnerConfigSnippet("https://jidoka.example")).toMatch(/^control_plane: https:\/\/jidoka\.example\ntoken_file: \.jidoka\/runner\.token/);
  expect(runnerConfigSnippet("")).toMatch(/^control_plane: http:\/\/localhost:7331\n/);
  expect(runnerStartCommand).toBe("jidoka runner start");
  const screen = markup(React.createElement(RunnersPage, { loaded: true, now, runners: [runner({ name: "mac-mini", lastContact: "2026-10-15T19:59:50Z" }), runner({ name: "lost", lastContact: "2026-10-15T19:46:00Z" })] }));
  expect(query("[data-runners-sub]", screen).textContent).toBe("1 of 2 online, 0 of 1 slot busy");
  expect(card(screen, "lost").textContent, "a runner that stopped answering says when it last did").toMatch(/Last contact 14m ago/);
  expect(card(screen, "mac-mini").textContent, "a runner that answers does not").not.toMatch(/Last contact/);
  const emptyAdmin = staticHtml(React.createElement(RunnersPage, { loaded: true, runners: [], role: UserRole.ADMIN }));
  expect(emptyAdmin).toMatch(/href="#\/settings\/tokens"/);
  expect(emptyAdmin).toMatch(/jidoka runner start/);
  const emptyMember = staticHtml(React.createElement(RunnersPage, { loaded: true, runners: [], role: UserRole.MEMBER }));
  expect(emptyMember).not.toMatch(/#\/settings\/tokens/);
  expect(emptyMember).toMatch(/Ask an admin/);
  expect(emptyMember).toMatch(/jidoka runner start/);
});

test("each slot is a box with the job it holds, linked, or idle; a large runner's idle slots share one box", () => {
  const runners = [
    runner({ name: "cluster", kind: "kubernetes", slots: 4, lastContact: ago(5), jobs: [
      { runId: "r1", jobId: "j_1", title: "Add dark mode", startedAt: ago(120) },
      { runId: "r2", jobId: "j_2", title: "Fix login", startedAt: ago(30) },
    ] }),
    runner({ name: "mac-mini", kind: "local", slots: 1, lastContact: ago(5), jobs: [] }),
    runner({ name: "big", kind: "kubernetes", slots: 32, lastContact: ago(5), jobs: [{ runId: "r3", jobId: "j_3", title: "Bump deps", startedAt: ago(5) }] }),
    runner({ name: "full", kind: "docker", slots: 1, lastContact: ago(5), jobs: [{ runId: "r4", jobId: "j_4" }] }),
    runner({ name: "shared", kind: "docker", slots: 3, lastContact: ago(5), jobs: [], hiddenJobs: 2 }),
  ];
  const screen = markup(React.createElement(RunnersPage, { loaded: true, runners, queue: runQueue({ waiting: 3, oldestQueuedAt: ago(250) }) }));
  expect(slots(screen, "cluster")).toStrictEqual([{ job: "Add dark mode", href: "#/jobs/j_1" }, { job: "Fix login", href: "#/jobs/j_2" }, "idle", "idle"]);
  expect(slots(screen, "mac-mini")).toStrictEqual(["idle"]);
  expect(slots(screen, "big"), "32 slots stay a card, not a column").toStrictEqual([{ job: "Bump deps", href: "#/jobs/j_3" }, "31 idle"]);
  expect(slots(screen, "full"), "a job with no title shows its ID").toStrictEqual([{ job: "j_4", href: "#/jobs/j_4" }]);
  expect(slots(screen, "shared"), "a job the reader may not read still takes its slot").toStrictEqual(["2 jobs you cannot read", "idle"]);
  expect(query('[data-runner-slot="j_1"] time', screen).textContent).toMatch(/^2m [01]s$/);
  expect(query("[data-runners-sub]", screen).textContent).toMatch(/^5 of 5 online, 6 of 41 slots busy\. 3 runs are waiting for a runner, the oldest for 4m 1\ds$/);
  expect(screen.textContent).not.toMatch(/cannot start/);
});

test("kind, isolation and labels sit on one quiet mono line, as runner.yaml spells them, with no badges", () => {
  const runners = [
    runner({ name: "docker-box", kind: "docker", isolation: Isolation.CONTAINER, labels: ["linux", "amd64"], lastContact: ago(5) }),
    runner({ name: "gvisor-box", kind: "docker (runsc)", isolation: Isolation.GVISOR, lastContact: ago(5) }),
    runner({ name: "mac-mini", kind: "local", isolation: Isolation.NONE, labels: ["arm64", "macos"], lastContact: ago(5) }),
    runner({ name: "unsaid", lastContact: ago(5) }),
  ];
  const screen = markup(React.createElement(RunnersPage, { loaded: true, runners }));
  const facts = (name: string) => query("[data-runner-facts]", card(screen, name));
  expect(seen(facts("docker-box"))).toBe("docker · container · linux amd64");
  expect(heard(facts("docker-box")), "a screen reader hears what each part is").toBe("kind docker, isolation container, labels linux amd64");
  expect(seen(facts("gvisor-box"))).toBe("docker (runsc) · gvisor");
  expect(seen(facts("mac-mini"))).toBe("local · none · arm64 macos");
  expect(facts("docker-box").className).toMatch(/font-mono/);
  expect(card(screen, "unsaid").querySelector("[data-runner-facts]"), "a runner that said nothing has no line").toBe(null);
  expect(screen.querySelector('[data-runner] [data-slot="code"], [data-runner] [data-slot="badge"]'), "no grey badges on a card").toBe(null);
});

test("Runners shows the agent harnesses each runner has", () => {
  expect(runnerHarnesses(runner({ harnesses: ["steps", "agy", "claude"] }))).toStrictEqual(["agy", "claude"]);
  expect(runnerHarnesses(runner({ harnesses: ["steps"] }))).toStrictEqual([]);
  const screen = markup(React.createElement(RunnersPage, { loaded: true, runners: [runner({ name: "vm", harnesses: ["steps", "agy", "claude"], lastContact: ago(5) }), runner({ name: "old", harnesses: ["steps"], lastContact: ago(5) })] }));
  expect(query("[data-runner-harnesses]", card(screen, "vm")).textContent).toBe("Antigravity, Claude Code");
  expect(card(screen, "old").querySelector("[data-runner-harnesses]"), "steps alone is no agent harness").toBe(null);
});

test("Runners says which harness queued runs wait for, and offers to remove idle offline runners", () => {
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
  const html = staticHtml(React.createElement(RunnersPage, { loaded: true, runners, queue: runQueue({ waiting: 1, blocked: [{ harnesses: ["codex"], waiting: 1 }] }) }));
  expect(html).toMatch(/1 run is waiting for a runner with Codex\. No online runner has it\./);
  expect(html).toMatch(/Install the harness on a runner/);
  expect((html.match(/aria-label="Remove /g) || []).length).toBe(1);
  expect(html).toMatch(/aria-label="Remove old-laptop"/);
  const two = staticHtml(React.createElement(RunnersPage, { loaded: true, runners, queue: runQueue({ waiting: 1, blocked: [{ harnesses: ["agy", "codex"], waiting: 1 }] }) }));
  expect(two).toMatch(/1 run is waiting for a runner with Antigravity and Codex\. No online runner has them\./);
  const shared = staticHtml(React.createElement(RunnersPage, { loaded: true, runners, queue: runQueue({ waiting: 3, blocked: [{ harnesses: ["codex"], waiting: 2 }, { harnesses: ["codex"], waiting: 1 }] }) }));
  expect(shared).toMatch(/No online runner has it\./);
  const clear = staticHtml(React.createElement(RunnersPage, { loaded: true, runners, queue: runQueue({ waiting: 1 }) }));
  expect(clear).not.toMatch(/waiting for a runner with/);
});

test("Runners says which isolation queued runs wait for", () => {
  expect(harnessWaits(runQueue({ waiting: 1, blocked: [{ harnesses: ["codex"], isolation: Isolation.MICROVM, waiting: 1 }] }))).toStrictEqual([
    "1 run is waiting for a runner with Codex and at least microVM isolation",
  ]);
  const runners = [runner({ name: "docker-box", kind: "docker", isolation: Isolation.CONTAINER, lastContact: ago(5) })];
  const html = staticHtml(React.createElement(RunnersPage, { loaded: true, runners, queue: runQueue({ waiting: 2, blocked: [{ isolation: Isolation.GVISOR, waiting: 2 }] }) }));
  expect(html).toMatch(/2 runs are waiting for a runner with at least gVisor isolation\. No online runner has it\./);
  expect(html).toMatch(/Connect a runner that gives at least that isolation, or lower the pipeline’s isolation\./);
  expect(html).not.toMatch(/Install the harness/);
  const both = staticHtml(React.createElement(RunnersPage, { loaded: true, runners, queue: runQueue({ waiting: 1, blocked: [{ harnesses: ["codex"], isolation: Isolation.MICROVM, waiting: 1 }] }) }));
  expect(both).toMatch(/No online runner has them\./);
  expect(both).toMatch(/Install the harness on a runner and restart the runner, or change the pipelines’ agents\. Connect a runner that gives at least that isolation/);
});

test("a label no online runner has names the label and links the queued jobs that need it", async () => {
  expect(harnessWaits(runQueue({ waiting: 2, blocked: [{ labels: ["gpu"], waiting: 1 }, { harnesses: ["codex"], labels: ["arm64", "macos"], waiting: 1 }] }))).toStrictEqual([
    "1 run is waiting for a runner with label gpu",
    "1 run is waiting for a runner with Codex and labels arm64 and macos",
  ]);
  const api = mockApi().on(JobService.method.listJobs, () => ({ jobs: [
    // Newest first, as ListJobs sorts them.
    job({ id: "j_new", title: "Render the docs", runsOn: ["linux", "gpu"] }),
    job({ id: "j_mid", title: "Fit the curve", runsOn: ["gpu"] }),
    job({ id: "j_mac", title: "Sign the app", runsOn: ["macos"] }),
    job({ id: "j_old", title: "Train the model", runsOn: ["gpu"] }),
    job({ id: "j_any", title: "Fix a typo" }),
  ] }));
  const runners = [runner({ name: "plain-vm", kind: "local", labels: ["linux"], lastContact: new Date().toISOString() })];

  await render(React.createElement(RunnersPage, { loaded: true, runners, queue: runQueue({ waiting: 4, blocked: [{ labels: ["gpu"], waiting: 3 }, { labels: ["macos"], waiting: 1 }] }) }));

  const banner = query("[data-runners-blocked]");
  expect(query("p", banner).textContent).toBe("3 runs are waiting for a runner with label gpu. 1 run is waiting for a runner with label macos. No online runner has them.");
  await eventually(() => expect(query('[data-label-wait="gpu"]', banner).textContent).toBe("Train the model, Fit the curve and 1 more need label gpu."));
  expect(queryAll('[data-label-wait="gpu"] a', banner).map(link => link.getAttribute("href")), "the jobs that waited longest are named").toStrictEqual(["#/jobs/j_old", "#/jobs/j_mid"]);
  expect(query('[data-label-wait="macos"]', banner).textContent).toBe("Sign the app needs label macos.");
  expect(query('[data-label-wait="macos"] a', banner).getAttribute("href")).toBe("#/jobs/j_mac");
  expect(api.calls(JobService.method.listJobs).map(call => call.request.states), "it asks for the queued jobs").toStrictEqual([[JobState.QUEUED]]);
});

test("the queued jobs are only asked for while a label holds runs back", async () => {
  const api = mockApi().on(JobService.method.listJobs, () => ({ jobs: [] }));
  const runners = [runner({ name: "laptop", lastContact: new Date().toISOString() })];
  await render(React.createElement(RunnersPage, { loaded: true, runners, queue: runQueue({ waiting: 1, blocked: [{ harnesses: ["codex"], waiting: 1 }] }) }));
  await render(React.createElement(RunnersPage, { loaded: true, runners, queue: runQueue({ waiting: 0 }) }));
  expect(api.calls(JobService.method.listJobs)).toStrictEqual([]);
});

test("Add a runner shows how to connect one and the command that starts it", async () => {
  await render(React.createElement(RunnersPage, { loaded: true, runners: [runner({ name: "laptop", lastContact: new Date().toISOString() })], role: UserRole.MEMBER }));
  const add = buttonNamed("Add a runner");
  expect(add.getAttribute("aria-expanded")).toBe("false");
  expect(document.querySelector('[aria-label="Add a runner"]')).toBe(null);

  await click(add);
  expect(add.getAttribute("aria-expanded")).toBe("true");
  const steps = query(`#${CSS.escape(add.getAttribute("aria-controls") ?? "")}`);
  expect(steps.getAttribute("aria-label")).toBe("Add a runner");
  expect(steps.textContent).toMatch(/Ask an admin to create a runner token/);
  expect(steps.textContent).toMatch(/jidoka runner start/);
  expect(query('button[aria-label="Copy start command"]', steps)).toBeTruthy();

  await click(add);
  expect(document.querySelector('[aria-label="Add a runner"]'), "pressed again, it folds away").toBe(null);
});
