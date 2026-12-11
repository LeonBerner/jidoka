// The Runners screen on the design system: a card per runner that leads with
// what it is doing as an andon badge, the warning when no runner can start
// queued runs, and removal by keyboard alone.
import { expect, test } from "vitest";
import React, { type ComponentProps } from "react";
import { RunnersPage } from "@/runners/runners-page";
import { runner, runQueue, UserRole } from "./test-fixtures";
import { active, click, markup, press, query, queryAll, render } from "./test-dom";
import { scanned } from "./test-files";

const now = Date.UTC(2026, 10, 24, 12, 0, 0);
const ago = (seconds: number) => new Date(now - seconds * 1000).toISOString();

const fleet = [
  runner({ name: "busy-box", kind: "docker", slots: 2, lastContact: ago(5), jobs: [{ runId: "r1", jobId: "j_1", title: "Add dark mode", step: "implement", startedAt: ago(120) }] }),
  runner({ name: "idle-box", kind: "local", slots: 1, lastContact: ago(5), jobs: [] }),
  runner({ name: "lost-box", kind: "local", slots: 1, lastContact: ago(3600), jobs: [] }),
];

const page = (props: Partial<ComponentProps<typeof RunnersPage>>) => markup(React.createElement(RunnersPage, { loaded: true, now, ...props }));

test("each runner leads with its state as an andon badge: busy is running, online is done, not responding is stopped", () => {
  const screen = page({ runners: fleet });
  const badge = (name: string) => query(`[data-runner="${name}"] [data-slot="status-badge"]`, screen);
  expect([badge("busy-box"), badge("idle-box"), badge("lost-box")].map(element => [element.dataset.andon, element.textContent])).toStrictEqual([
    ["running", "Busy"],
    ["done", "Online"],
    ["stopped", "Not responding"],
  ]);
  const held = query('[data-runner="busy-box"] [data-runner-slot="j_1"]', screen);
  expect(query("a", held).getAttribute("href")).toBe("#/jobs/j_1");
  expect(query("a", held).textContent).toBe("Add dark mode");
  expect(query("time", held).textContent).toBe("2m 0s");
  expect(queryAll('[data-runner="busy-box"] [data-runner-slot]', screen).map(slot => slot.dataset.runnerSlot), "a box per slot").toStrictEqual(["j_1", "idle"]);
  expect(query('[data-runner="lost-box"]', screen).textContent).toMatch(/Last contact 1h ago/);
});

test("queued runs with no runner online put a warning above everything else on the screen", () => {
  const queue = runQueue({ waiting: 2, oldestQueuedAt: ago(300) });
  const offline = fleet.filter(runner => runner.name === "lost-box");

  const stalled = page({ runners: offline, queue });
  const banner = query("[data-runners-stalled]", stalled);
  expect(banner.dataset.slot).toBe("banner");
  expect(banner.dataset.andon).toBe("attention");
  expect(banner.getAttribute("role")).toBe("status");
  expect(query("p", banner).textContent).toBe("No runner is online, so waiting runs cannot start");
  expect(banner.textContent).toMatch(/2 runs are waiting for a runner, the oldest for 5m 0s\./);
  expect(banner.textContent).toMatch(/start one with jidoka runner start/);
  expect(banner.compareDocumentPosition(query('ul[aria-label="Runners"]', stalled)) & 4, "the warning comes before the runners").toBeTruthy();
  expect(query("[data-runners-sub]", stalled).textContent, "the summary leaves the wait to the warning").not.toMatch(/waiting/);

  const none = page({ runners: [], queue });
  expect(query("[data-runners-stalled]", none).textContent).toMatch(/Connect a runner below/);
  expect(query("[data-runners-stalled]", none).compareDocumentPosition(query('[data-slot="empty-state"]', none)) & 4, "the warning comes before the empty state").toBeTruthy();

  expect(page({ runners: fleet, queue }).querySelector("[data-runners-stalled]"), "an online runner will take them").toBe(null);
  expect(query("[data-runners-sub]", page({ runners: fleet, queue })).textContent).toMatch(/2 runs are waiting for a runner/);
  expect(page({ runners: offline, queue: runQueue({ waiting: 0 }) }).querySelector("[data-runners-stalled]"), "nothing waits, so nothing is stopped").toBe(null);
});

test("runs no online runner can take are an attention banner with the way to fix them", () => {
  const screen = page({ runners: fleet, queue: runQueue({ waiting: 1, blocked: [{ harnesses: ["codex"], waiting: 1 }] }) });
  const banner = query("[data-runners-blocked]", screen);
  expect(banner.dataset.andon).toBe("attention");
  expect(query("p", banner).textContent).toBe("1 run is waiting for a runner with Codex. No online runner has it.");
  expect(banner.textContent).toMatch(/Install the harness on a runner and restart the runner, or change the pipelines’ agents\./);
});

test("the loading screen is the fleet's cards in their final shape", () => {
  const screen = page({ runners: [], loaded: false });
  const skeleton = query("[data-runners-skeleton]", screen);
  expect(skeleton.getAttribute("aria-busy")).toBe("true");
  const grid = query('ul[aria-label="Runners"]', page({ runners: fleet })).className;
  expect(query("[aria-hidden]", skeleton).className, "the skeleton lays out its cards as the runners will").toBe(grid);
  for (const card of skeleton.querySelectorAll("[data-skeleton-card]")) expect(card.children.length, "a skeleton card has a card's name, slots, facts and last line").toBe(4);
  expect(screen.querySelector('[data-slot="empty-state"]')).toBe(null);
});

test("Remove asks in place; Escape keeps the runner and puts focus back on Remove", async () => {
  await render(React.createElement(RunnersPage, { runners: fleet, queue: runQueue({ waiting: 0 }), loaded: true, role: UserRole.ADMIN, now }));

  expect(queryAll('[aria-label^="Remove "]').map(button => button.getAttribute("aria-label")), "only a runner that stopped answering with nothing to hand back").toStrictEqual(["Remove lost-box"]);
  await click(query('[aria-label="Remove lost-box"]'));
  const group = query('[role="group"][aria-label="Remove lost-box?"]');
  expect(active().textContent, "focus moves to the way back").toBe("Keep");
  await press(group, "Escape");
  expect(document.querySelector('[aria-label="Remove lost-box?"]')).toBe(null);
  expect(active().getAttribute("aria-label")).toBe("Remove lost-box");
});

// The screen is drawn from components/ui and the tokens alone, so none of the
// class names its old styles.css block defined may come back, and no colour
// or length may be written into it by hand.
test("the runners screen uses none of its old classes and no raw colour or size", () => {
  const sources = scanned(import.meta.glob<string>("./runners/*", { query: "?raw", import: "default", eager: true }), "./runners/", "./runners/runners-page.tsx", "./runners/runner-card.tsx");
  const retired = ["runner-row", "runner-actions", "runner-slots", "slot-meter", "slot-meter-bar", "live-dot", "runner-name", "runner-harnesses", "runner-labels", "runner-label", "runner-jobs", "runner-job-step", "runners-head", "runners-skeleton", "skeleton-runner-row", "page", "page-head", "page-head-main", "page-sub", "page-warning", "page-skeleton", "skeleton", "skeleton-sub", "settings-sub-spacer", "list", "pill", "pill-success", "pill-warning", "token-confirm", "form-error", "state-working", "text-danger"];
  const banned = [
    [/#[0-9a-f]{3,8}\b/i, "a hex colour"],
    [/\b(?:rgba?|hsla?|oklch|oklab|color-mix)\(/, "a colour function"],
    [/\d(?:px|rem)\b/, "a px or rem length"],
    [/\bstyle=\{/, "an inline style"],
    [/components\/legacy\//, "a legacy component"],
  ];
  for (const [name, source] of sources) {
    const code = source.replace(/\/\/.*$/gm, "");
    // Every string may hold classes (runner-card.tsx keeps some in constants), save an ARIA role.
    const classes = [...code.replace(/role="\w+"/g, "").matchAll(/"([^"]*)"/g)].flatMap(match => match[1].split(/\s+/));
    for (const retiredClass of retired) expect(!classes.includes(retiredClass), `${name} uses the retired class ${retiredClass}`).toBeTruthy();
    for (const [pattern, what] of banned) expect(code, `${name} has ${what}`).not.toMatch(pattern);
  }
});
