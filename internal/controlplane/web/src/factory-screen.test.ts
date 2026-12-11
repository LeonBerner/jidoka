// The Factory's pipelines and agents (#281): every pipeline with its steps as
// unlit lamps and how its jobs went, a pipeline's own page, and every agent in
// a table, each read from ListPipelines, ListAgents and GetStats.
import { expect, test, vi } from "vitest";
import React, { act, type ReactElement } from "react";
import { loadScenario, respond } from "../e2e/fixtures.js";
import { AgentsPage } from "@/factory/agents-page";
import type { StepKind } from "@/factory/factory";
import { PipelinePage } from "@/factory/pipeline-page";
import { PipelinesPage } from "@/factory/pipelines-page";
import { kindOf, stepKinds } from "@/factory/step-kinds";
import { create, InsightsService, PipelineService, StepDefinitionSchema, UserRole, type StepDefinition } from "./test-fixtures";
import { connectReply } from "./test-api";
import { scanned } from "./test-files";
import { active, buttonNamed, click, deferred, eventually, focus, found, press, query, queryAll, render } from "./test-dom";

const listPipelines = `/api/${PipelineService.typeName}/${PipelineService.method.listPipelines.name}`;
const getStats = `/api/${InsightsService.typeName}/${InsightsService.method.getStats.name}`;

// mount shows a Factory page, its API answered from an e2e fixture scenario.
// A call to a path in held waits until its promise settles.
async function mount(page: ReactElement, scenario: string, held: Record<string, Promise<Response>> = {}) {
  let fixtures = loadScenario(scenario);
  vi.stubGlobal("fetch", async (url: RequestInfo | URL, options: RequestInit = {}) => {
    const waiting = Object.entries(held).find(([path]) => String(url).startsWith(path));
    if (waiting) return waiting[1];
    const { status, body } = respond(fixtures, options.method || "GET", String(url));
    return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
  });
  await render(page);
  return { switchTo: (next: string) => { fixtures = loadScenario(next); } };
}

// respondWith is the fixture scenario's answer to a GET of href.
function respondWith(scenario: string, href: string): Response {
  const { status, body } = respond(loadScenario(scenario), "GET", href);
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}

const pipelines = () => React.createElement(PipelinesPage);
const pipeline = (name: string, role = UserRole.ADMIN) => React.createElement(PipelinePage, { name, role });
const agents = () => React.createElement(AgentsPage);

const row = (attribute: string, name: string) => query(`[${attribute}="${name}"]`);
const cells = (element: Element) => queryAll("th, td", element).map(cell => cell.textContent);
const dialog = () => document.querySelector('[role="dialog"]');
const openDialog = () => query('[role="dialog"]');
const namedBy = (attribute: string) => found(document.getElementById(found(openDialog().getAttribute(attribute), attribute)), `element the dialog's ${attribute} names`);
const step = (name: string) => query<HTMLButtonElement>(`[data-step="${name}"] button`);

test("every kind of step is named and drawn from one table, and none takes a hue", () => {
  const steps: Record<StepKind, StepDefinition> = {
    agent: create(StepDefinitionSchema, { name: "implement", run: "jidoka agent implement", scripts: [], agents: [{ name: "implement", harness: "claude" }] }),
    script_agent: create(StepDefinitionSchema, { name: "review", run: "review.sh", scripts: [{ path: "scripts/review.sh", content: "" }], agents: [{ name: "review", harness: "claude" }] }),
    shell: create(StepDefinitionSchema, { name: "checkout", run: "checkout.sh", scripts: [], agents: [] }),
    gate: create(StepDefinitionSchema, { name: "approve", run: "", gate: { message: "Ship it?" }, scripts: [], agents: [] }),
    trigger: create(StepDefinitionSchema, { name: "notify", run: "", trigger: { pipeline: "web" }, scripts: [], agents: [] }),
  };
  expect(Object.keys(stepKinds).sort()).toStrictEqual(Object.keys(steps).sort());
  // Object.keys is string[]; steps is keyed by exactly StepKind.
  for (const kind of Object.keys(steps) as StepKind[]) expect(kindOf(steps[kind]), `${kind} reads its own row`).toBe(stepKinds[kind]);
  expect(Object.values(stepKinds).map(kind => kind.label)).toStrictEqual(["Agent", "Script and agent", "Shell", "Gate", "Trigger"]);
  expect(new Set(Object.values(stepKinds).map(kind => kind.icon)).size, "each kind has an icon of its own").toBe(5);
  for (const kind of Object.values(stepKinds)) expect(Object.keys(kind).sort(), "a kind is a word and an icon, never a colour").toStrictEqual(["icon", "label"]);
});

test("Pipelines lists every pipeline with its steps as unlit lamps, a gate's outlined, and how its jobs went in 30 days", async () => {
  await mount(pipelines(), "pipelines-detail");
  await eventually(() => expect(document.querySelector("[data-pipeline-row] [data-figure]")?.textContent).toBeTruthy());
  const table = query("table[data-pipelines]");
  expect(table.getAttribute("aria-label")).toBe("Pipelines");
  expect(queryAll("thead th", table).map(head => head.textContent)).toStrictEqual(["Pipeline", "Steps", "Jobs, 30 days", "Success rate", "Cost per job"]);
  expect(queryAll("[data-pipeline-row]").map(item => [query("th", item).textContent, ...queryAll("[data-figure]", item).map(cell => cell.textContent)])).toStrictEqual([
    ["defaultDefault", "101", "88%", "$3.34+"],
    ["reviewed", "11", "90%", "$3.47"],
    ["schema-change", "7", "83%", "$3.11"],
    ["web", "44", "88%", "$3.34+"],
    ["neon", "0", "None yet", "None yet"],
  ]);
  expect(query("th a", row("data-pipeline-row", "schema-change")).getAttribute("href"), "a pipeline's name opens its page").toBe("#/pipelines/schema-change");

  const lamps = query('ol[aria-label="Steps of schema-change"]');
  expect(queryAll("[data-slot=unlit-lamp]", lamps).map(lamp => [lamp.textContent, lamp.dataset.gate ?? ""])).toStrictEqual([
    ["checkout", ""], ["implement", ""], ["dry-run", ""], ["approve-migration, gate", "true"], ["publish", ""], ["merge", ""], ["notify-web", ""],
  ]);
  expect(lamps.querySelector("[data-slot=step-lamp]"), "a pipeline's steps have no state, so no lamp is lit").toBe(null);
  expect(document.querySelector("[data-pipelines] [data-andon]"), "nothing in the list takes a state's colours").toBe(null);
});

test("the figures wait for GetStats in their own cells, so the pipelines show first", async () => {
  const stats = deferred<Response>();
  await mount(pipelines(), "factory", { [getStats]: stats.promise });
  await eventually(() => expect(document.querySelectorAll("[data-pipeline-row]").length).toBe(4));
  const waiting = queryAll("[data-pipeline-row] [data-figure]");
  expect(waiting.every(cell => cell.getAttribute("aria-busy") === "true" && cell.querySelector("[data-slot=skeleton]")), "each figure holds its place").toBe(true);
  expect(query('ol[aria-label="Steps of default"]').textContent).toMatch(/checkout/);
  await act(async () => stats.resolve(respondWith("factory", `${getStats}?message=${encodeURIComponent(JSON.stringify({ days: 30 }))}`)));
  await eventually(() => expect(query("[data-pipeline-row=default] [data-figure]").textContent).toBe("101"));
  expect(document.querySelector("[data-figure][aria-busy]")).toBe(null);
});

test("factory files that are out of date are a notice above the pipelines that says which and what to run", async () => {
  await mount(pipelines(), "pipelines-detail");
  await eventually(() => expect(document.querySelector("[data-factory-warning]")).toBeTruthy());
  const notice = query("[data-factory-warning]");
  expect(notice.dataset.slot).toBe("notice");
  expect(notice.dataset.andon).toBe("attention");
  expect(notice.textContent).toMatch(/2 factory files are out of date\. Run jidoka factory upgrade, then jidoka reload\./);
  expect(notice.textContent).toMatch(/agents\/publish\.md \(edited locally\)/);
  expect(notice.textContent).toMatch(/scripts\/checkout\.sh/);
  expect(notice.textContent).not.toMatch(/\(outdated\)/);
});

test("a pipeline's page shows its file, figures, steps with their kind and agent or command, and what else its file says", async () => {
  await mount(pipeline("default"), "pipelines-detail");
  await eventually(() => expect(document.querySelector("[data-step]")).toBeTruthy());
  expect(query("h1").textContent).toBe("default");
  expect(query("[data-pipeline-file]").textContent).toBe("factory/pipelines/default.yaml");
  expect(queryAll("[data-pipeline-badges] [data-slot=badge]").map(badge => badge.textContent)).toStrictEqual(["Default", "1h timeout"]);
  const start = query<HTMLAnchorElement>('[data-page="pipeline"] header a');
  expect([start.textContent, start.getAttribute("href")]).toStrictEqual(["Start a job with it", "#/new?pipeline=default"]);

  await eventually(() => expect(query("[data-slot=stat-grid]").textContent).toMatch(/101/));
  expect(queryAll("[data-slot=stat]").map(stat => [query("dt", stat).textContent, query("dd", stat).textContent])).toStrictEqual([
    ["Jobs, 30 days", "101"], ["Success rate", "88%"], ["Cost per job", "$3.34+"], ["Median run", "12m 24s"],
  ]);

  const steps = queryAll("[data-step]");
  expect(steps.map(item => [item.dataset.step, item.dataset.kind, query("[data-step-kind]", item).textContent, query("[data-step-timeout]", item).textContent])).toStrictEqual([
    ["checkout", "shell", "Shell", "5m"],
    ["implement", "agent", "Agent", ""],
    ["publish", "script_agent", "Script and agent", "10m"],
    ["merge-gate", "script_agent", "Script and agent", "10m"],
    ["merge", "shell", "Shell", "5m"],
  ]);
  expect(query("[data-step=checkout] [data-step-does]").textContent, "a shell step shows its command").toBe("checkout.sh");
  expect(queryAll("[data-step=implement] [data-agent-badge]").map(badge => badge.title), "an agent step shows the agent it runs").toStrictEqual(["Agent implement, on Claude Code, model opus"]);

  const facts = queryAll("[data-slot=description-list] > div").map(item => [query("dt", item).textContent, query("dd", item).textContent]);
  expect(facts).toStrictEqual([
    ["Inputs", "base_branchDefault mainThe branch the pull request targetsissueRequiredThe issue this change answers"],
    ["On merge", "webchannel=releasesenv=staging"],
  ]);
});

test("a gate shows its question and a trigger its pipeline; a pipeline that extends another says so", async () => {
  await mount(pipeline("schema-change"), "pipelines-detail");
  await eventually(() => expect(document.querySelector("[data-step]")).toBeTruthy());
  expect(query("[data-step=approve-migration] [data-step-does]").textContent, "a gate shows its question").toMatch(/^Apply this backfill to production\?/);
  expect(query("[data-step=approve-migration] [data-step-timeout]").textContent).toBe("24h");
  expect(query("[data-step=notify-web] [data-step-does]").textContent).toBe("→ web");
  await mount(pipeline("neon"), "pipelines-detail");
  await eventually(() => expect(query("h1").textContent).toBe("neon"));
  await eventually(() => expect(document.querySelector("[data-pipeline-badges]")).toBeTruthy());
  expect(queryAll("[data-pipeline-badges] [data-slot=badge]").map(badge => badge.textContent)).toStrictEqual(["Extends reviewed", "Antigravitygemini-4-neon-high", "1h 30m timeout"]);
  await eventually(() => expect(query("[data-slot=stat-grid]").textContent).toMatch(/None yet/));
});

test("a step opens in a dialog that holds focus, shows the step as selected, closes on Escape and gives focus back", async () => {
  await mount(pipeline("neon"), "pipelines-detail");
  await eventually(() => expect(document.querySelector("[data-step]")).toBeTruthy());
  const checkout = step("checkout");
  expect(checkout.getAttribute("aria-label")).toBe("Inspect step 1, checkout (Shell)");
  expect(checkout.getAttribute("aria-haspopup")).toBe("dialog");
  expect(checkout.getAttribute("aria-expanded")).toBe("false");
  expect(dialog(), "nothing is open until a step is chosen").toBe(null);

  await focus(checkout);
  await click(checkout);
  await eventually(() => expect(dialog()).toBeTruthy());
  await eventually(() => expect(openDialog().contains(document.activeElement), "focus moves into the dialog").toBeTruthy());
  expect(namedBy("aria-labelledby").textContent).toBe("Step 1, checkout");
  expect(namedBy("aria-describedby").textContent).toMatch(/Shell step in neon/);
  expect(checkout.getAttribute("aria-expanded")).toBe("true");
  expect(checkout.dataset.selected, "the step whose dialog is open is selected").toBe("true");
  expect(openDialog().textContent).toMatch(/factory\/scripts\/checkout\.sh/);
  expect(openDialog().textContent).toMatch(/Timeout5m/);
  expect(openDialog().querySelector("input, textarea"), "nothing here edits the factory").toBe(null);

  await press(active(), "Escape");
  await eventually(() => expect(dialog(), "Escape closes it").toBe(null));
  await eventually(() => expect(document.activeElement === checkout, "focus returns to the step").toBeTruthy());
  expect(checkout.dataset.selected).toBe(undefined);
});

test("the dialog of an agent step shows its overridden harness, front matter and prompt; a gate and a trigger show theirs", async () => {
  await mount(pipeline("neon"), "pipelines-detail");
  await eventually(() => expect(document.querySelector("[data-step]")).toBeTruthy());
  await click(step("implement"));
  await eventually(() => expect(dialog()).toBeTruthy());
  const agent = query("[data-step-agent=implement]", openDialog());
  expect(agent.textContent).toMatch(/factory\/agents\/implement\.md/);
  expect(agent.textContent).toMatch(/Overridden/);
  expect(agent.textContent).toMatch(/File default: Claude Code opus/);
  expect(agent.textContent).toMatch(/harness: claude\s*model: opus/);
  await press(active(), "Escape");
  await eventually(() => expect(dialog()).toBe(null));

  await mount(pipeline("schema-change"), "pipelines-detail");
  await eventually(() => expect(document.querySelector("[data-step]")).toBeTruthy());
  await click(step("approve-migration"));
  await eventually(() => expect(dialog()).toBeTruthy());
  expect(openDialog().textContent).toMatch(/Gate messageApply this backfill to production\?/);
  expect(openDialog().textContent).toMatch(/Details fileplan\.md/);
  await press(active(), "Escape");
  await eventually(() => expect(dialog()).toBe(null));
  await click(step("notify-web"));
  await eventually(() => expect(dialog()).toBeTruthy());
  expect(openDialog().textContent).toMatch(/Target pipelineweb/);
  expect(openDialog().textContent, "inputs read in alphabetical order").toMatch(/Inputsenv\s*stagingregion\s*eu-west/);
});

test("a viewer reads a pipeline but has no way to start a job with it", async () => {
  await mount(pipeline("default", UserRole.VIEWER), "pipelines-detail");
  await eventually(() => expect(document.querySelector("[data-step]")).toBeTruthy());
  expect(document.querySelector('a[href^="#/new"]')).toBe(null);
});

test("a pipeline the factory does not have says so, and leads back to every pipeline", async () => {
  await mount(pipeline("gone"), "pipelines-detail");
  await eventually(() => expect(document.querySelector("[data-slot=empty-state]")).toBeTruthy());
  const empty = query("[data-slot=empty-state]");
  expect(query("h2", empty).textContent).toBe("No pipeline is called gone");
  expect(query("a", empty).getAttribute("href")).toBe("#/pipelines");
  expect(document.querySelector('a[href^="#/new"]'), "nothing to start a job with").toBe(null);
});

test("Agents is a table of each agent's harness, model, the steps that use it, and how those steps went", async () => {
  await mount(agents(), "pipelines-detail");
  await eventually(() => expect(document.querySelector("[data-agent-row] [data-figure]")?.textContent).toBeTruthy());
  expect(queryAll("[data-agents] thead th").map(head => head.textContent)).toStrictEqual(["Agent", "Harness", "Model", "Used by steps", "Step success", "Cost per step"]);
  expect(queryAll("[data-agent-row]").map(cells)).toStrictEqual([
    ["implement", "Claude Code", "opus", "implement in default, reviewed, schema-change, web, neon", "89%", "$2.78"],
    ["merge-gate", "Claude Code", "haiku", "merge-gate in default, reviewed, web", "89%", "$0.12"],
    ["publish", "Claude Code", "sonnet", "publish in default, reviewed, schema-change, web", "89%", "$0.15"],
    ["review", "Codex", "gpt-5-codex", "review in reviewedrevise in reviewed", "100%", "Not reported"],
    ["revise", "Claude Code", "opus", "revise in reviewed", "None yet", "None yet"],
    ["implement-neon", "Antigravity", "gemini-4-neon-high", "implement in neon", "None yet", "None yet"],
    ["triage", "Codex", "Harness default", "No step", "None yet", "None yet"],
  ]);
  expect(queryAll("[data-agent-row=review] [data-used-by=revise] a").map(link => link.getAttribute("href")), "a pipeline that uses it opens its page").toStrictEqual(["#/pipelines/reviewed"]);
  expect(query("[data-agent-row=implement] th").getAttribute("title")).toBe("factory/agents/implement.md");
});

test("with nothing in the factory each page says what belongs there, and offers no figure", async () => {
  await mount(pipelines(), "no-factory");
  await eventually(() => expect(document.querySelector("[data-slot=empty-state]")).toBeTruthy());
  expect(query("[data-slot=empty-state] h2").textContent).toBe("No pipelines yet");
  expect(query("[data-slot=empty-state]").textContent).toMatch(/factory\/pipelines\/.*jidoka reload/);
  await mount(agents(), "no-factory");
  await eventually(() => expect(query("[data-slot=empty-state] h2").textContent).toBe("No agents yet"));
  expect(document.querySelector("[data-hairline]")).toBe(null);
});

test("a failed load is an ErrorBanner with Retry, and Retry loads the page", async () => {
  const { switchTo } = await mount(pipelines(), "error");
  await eventually(() => expect(document.querySelector("[data-slot=error-banner]")).toBeTruthy());
  const banner = query("[data-slot=error-banner]");
  expect(banner.textContent).toMatch(/Couldn’t load the pipelines/);
  expect(document.querySelector("[data-factory-skeleton]")).toBe(null);
  expect(document.querySelector("[data-pipeline-row]")).toBe(null);
  switchTo("factory");
  await click(buttonNamed("Retry", banner));
  await eventually(() => expect(document.querySelectorAll("[data-pipeline-row]").length).toBe(4));
  await eventually(() => expect(document.querySelector("[data-slot=error-banner]")).toBe(null));
});

test("while the pipelines load the page holds their place, and says so to a screen reader", async () => {
  const held = deferred<Response>();
  await mount(pipelines(), "factory", { [listPipelines]: held.promise });
  const loading = query("[data-factory-skeleton]");
  expect(loading.getAttribute("role")).toBe("status");
  expect(loading.getAttribute("aria-busy")).toBe("true");
  expect(loading.textContent).toBe("Loading pipelines");
  await act(async () => held.resolve(connectReply()));
});

test("the Factory draws on the tokens alone: no colour literal, length or inline style in its JSX", () => {
  const sources = scanned(import.meta.glob<string>(["./factory/*"], { query: "?raw", import: "default", eager: true }), "./factory/");
  for (const [file, source] of sources) {
    const code = source.replace(/\/\/.*$/gm, "").replace(/\{\/\*[\s\S]*?\*\/\}/g, "");
    expect(code, `${file} has a colour literal`).not.toMatch(/#[0-9a-f]{3,8}\b|\b(?:rgba?|hsla?|oklch)\(/i);
    expect(code, `${file} has a raw length or an inline style`).not.toMatch(/\d(?:px|rem)\b|style=\{/);
  }
  expect(Object.keys(import.meta.glob("./settings/pipelines/*")), "Settings no longer has a pipelines page").toStrictEqual([]);
});
