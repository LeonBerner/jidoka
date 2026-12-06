import { readdir, readFile } from "node:fs/promises";
import { expect, test, type TestContext } from "vitest";
import React, { act } from "react";
import { JSDOM } from "jsdom";
import { loadScenario, respond } from "../e2e/fixtures.js";
import type { StepKind } from "@/settings/pipelines/pipelines";
import { agent, connectReply, create, isPipelinesCall, StepDefinitionSchema, type FetchInput, type StepDefinition } from "./test-fixtures";
import { srcDir } from "./test-files";
import { query, queryAll } from "./test-dom";

function required<T>(value: T | undefined, what: string): T {
  if (value === undefined) throw new Error(`no ${what}`);
  return value;
}

function parent(element: Element): HTMLElement {
  if (!element.parentElement) throw new Error("no parent element");
  return element.parentElement;
}

function byId(id: string | null): HTMLElement {
  const found = id && document.getElementById(id);
  if (!found) throw new Error(`no element with id ${id}`);
  return found;
}

function active(): Element {
  if (!document.activeElement) throw new Error("nothing has focus");
  return document.activeElement;
}

async function eventually(check: () => void, attempts = 80) {
  for (let i = 0; i < attempts; i++) {
    try { check(); return; } catch (error) { if (i === attempts - 1) throw error; }
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }
}

async function mount(context: TestContext, scenario: string, { answer }: { answer?: (method: string, url: FetchInput) => Promise<Response> | undefined } = {}) {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/settings/pipelines", pretendToBeVisual: true });
  const previous = new Map<string, PropertyDescriptor | undefined>();
  for (const name of ["window", "document", "navigator", "HTMLElement", "Element", "Node", "NodeFilter", "ShadowRoot", "Event", "CustomEvent", "KeyboardEvent", "MouseEvent", "FocusEvent", "MutationObserver", "getComputedStyle", "requestAnimationFrame", "cancelAnimationFrame", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: Reflect.get(dom.window, name) });
  }
  let fixtures = loadScenario(scenario);
  globalThis.fetch = async (url, options = {}) => {
    const held = answer?.(options.method || "GET", url);
    if (held) return held;
    const { status, body } = respond(fixtures, options.method || "GET", String(url));
    return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
  };
  Reflect.set(globalThis, "IS_REACT_ACT_ENVIRONMENT", true);
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(query("#root"));
  context.onTestFinished(async () => {
    await act(async () => root.unmount());
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else Reflect.deleteProperty(globalThis, name);
    }
  });
  (await (await import("@/settings/use-resource"))).clearSettingsCache();
  const { PipelinesPage } = await (await import("@/settings/pipelines/pipelines-page"));
  await act(async () => root.render(React.createElement(PipelinesPage, { onSignedOut() {} })));
  return { dom, switchTo: (next: string) => { fixtures = loadScenario(next); } };
}

const click = (dom: JSDOM, element: Element) => act(async () => { element.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true, cancelable: true })); });
const press = (dom: JSDOM, element: Element, key: string) => act(async () => { element.dispatchEvent(new dom.window.KeyboardEvent("keydown", { key, bubbles: true, cancelable: true })); });
const focus = (element: HTMLElement) => act(async () => { element.focus(); });
const card = (name: string) => query(`[data-pipeline-card="${name}"]`);
const node = (pipeline: string, step: string) => query<HTMLButtonElement>(`[data-step="${step}"] button`, card(pipeline));
const dialog = () => document.querySelector('[role="dialog"]');
const openDialog = () => query('[role="dialog"]');
const ready = () => eventually(() => expect(document.querySelector("[data-pipeline-card]")).toBeTruthy());

test("every kind of step is named and drawn from one table, and none takes a hue", async () => {
  const { stepKinds, kindOf } = await (await import("@/settings/pipelines/step-kinds"));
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

test("agents lay out as reusable roles first, with pipeline-specific and unused agents folded behind them", async () => {
  const { agentSections } = await (await import("@/settings/pipelines/agent-sections"));
  const used = (...pipelines: string[]) => pipelines.map(pipeline => ({ pipeline, step: "work", harness: "claude", model: "" }));
  const agents = [
    agent({ name: "implement", harness: "claude", prompt: "Implement.", uses: used("default", "web") }),
    agent({ name: "writer", harness: "agy", prompt: "Write.", uses: used("spec") }),
    agent({ name: "scratch", harness: "pi", prompt: "Old.", uses: [] }),
  ];
  const shown = agentSections(agents).map(section => [section.key, section.fold || null, section.blocks.map(block => [block.heading, block.label, block.groups.map(group => group.key)])]);
  expect(shown).toStrictEqual([
    ["primary", null, [["Reusable roles", "Reusable agents", ["implement"]]]],
    ["pipelines", "Pipeline-specific agents (1)", [["Only in spec", "Agents only in spec", ["writer"]]]],
    ["unused", "Unused agents (1)", [["", "Unused agents", ["scratch"]]]],
  ]);
  const alone = agentSections([agent({ name: "scratch", harness: "pi", prompt: "Old.", uses: [] })]);
  expect(alone.map(section => [section.key, section.fold || null, section.blocks[0].heading]), "with nothing else in use, unused agents are the page").toStrictEqual([["unused", null, "Unused agents"]]);
  expect(agentSections([])).toStrictEqual([]);
});

test("a pipeline is a Panel, a strip of numbered steps, and its facts in a description list", { timeout: 30000 }, async context => {
  await mount(context, "pipelines-detail");
  await ready();
  expect(query("[data-settings-sub]").textContent).toBe("5 pipelines and 7 agents.");
  expect(queryAll("[data-pipeline-card]").map(panel => panel.dataset.pipelineCard)).toStrictEqual(["default", "reviewed", "schema-change", "web", "neon"]);
  expect(document.querySelectorAll("[data-pipeline-card] h2").length, "each pipeline's panel is named by its title").toBe(5);
  expect(document.querySelector('[data-pipeline-card="default"] [data-slot="panel"], [data-slot="panel"][data-pipeline-card="default"]')).toBeTruthy();

  const badges = (name: string) => queryAll("[data-slot=badge]", query("header", card(name))).map(badge => badge.textContent);
  expect(badges("default")).toStrictEqual(["Default", "1h timeout"]);
  expect(badges("neon")).toStrictEqual(["Extends reviewed", "Antigravitygemini-4-neon-high", "1h 30m timeout"]);
  expect(document.querySelector("[data-pipeline-card] [data-andon]"), "a pipeline's badges are neutral: a hue is only ever a state").toBe(null);

  const strip = query("[data-pipeline]", card("default"));
  expect(strip.getAttribute("aria-label")).toBe("Steps of default");
  expect(queryAll("[data-pipeline-name]", strip).map(name => name.textContent)).toStrictEqual(["checkout", "implement", "publish", "merge-gate", "merge"]);
  expect(queryAll("li", strip).map(item => query("button span[aria-hidden]", item).textContent), "the glyph is the step's number").toStrictEqual(["1", "2", "3", "4", "5"]);
  const checkout = query('[data-step="checkout"]', strip);
  expect(checkout.dataset.kind).toBe("shell");
  expect(query("[data-pipeline-meta]", checkout).textContent, "its kind and timeout, each its own fact").toMatch(/^Shell5m$/);
  expect(query("code", checkout).textContent, "a shell step shows its command").toBe("checkout.sh");
  expect(queryAll('[data-step="implement"] [data-agent-badge]', strip).map(badge => badge.title)).toStrictEqual(["Agent implement, on Claude Code, model opus"]);

  const gate = query('[data-kind="gate"]', card("schema-change"));
  expect(query("[data-pipeline-meta]", gate).textContent).toMatch(/Gate24h/);
  expect(gate.textContent).toMatch(/Apply this backfill to production\?/);
  expect(query('[data-kind="trigger"] code', card("schema-change")).textContent).toBe("→ web");
  expect(parent(node("neon", "implement")).textContent, "a step that runs an agent on another harness than its file says so").toMatch(/Overridden/);
  expect(parent(node("default", "implement")).textContent).not.toMatch(/Overridden/);

  const facts = (name: string) => queryAll("[data-slot=description-list] > div", card(name)).map(row => [query("dt", row).textContent, query("dd", row).textContent]);
  expect(facts("default")).toStrictEqual([
    ["Inputs", "base_branchDefault mainThe branch the pull request targetsticketRequiredThe issue this change answers"],
    ["On merge", "webchannel=releasesenv=staging"],
  ]);
  expect(facts("web")).toStrictEqual([["Runs on", "linux"]]);
  expect(card("reviewed").querySelector("[data-slot=description-list]"), "a pipeline with nothing to say draws no list").toBe(null);
});

test("a step opens in a dialog that holds focus, shows the step as selected, closes on Escape and gives focus back", { timeout: 30000 }, async context => {
  const { dom } = await mount(context, "pipelines-detail");
  await ready();
  const checkout = node("neon", "checkout");
  expect(checkout.getAttribute("aria-label")).toBe("Inspect step 1, checkout (Shell)");
  expect(checkout.getAttribute("aria-haspopup")).toBe("dialog");
  expect(checkout.getAttribute("aria-expanded")).toBe("false");
  expect(dialog(), "nothing is open until a step is chosen").toBe(null);

  await focus(checkout);
  await click(dom, checkout);
  await eventually(() => expect(dialog()).toBeTruthy());
  await eventually(() => expect(openDialog().contains(document.activeElement), "focus moves into the dialog").toBeTruthy());
  expect(byId(openDialog().getAttribute("aria-labelledby")).textContent).toBe("Step 1, checkout");
  expect(byId(openDialog().getAttribute("aria-describedby")).textContent).toMatch(/Shell step in neon/);
  expect(checkout.getAttribute("aria-expanded")).toBe("true");
  expect(checkout.dataset.selected, "the step whose dialog is open is selected").toBe("true");
  expect(openDialog().textContent).toMatch(/factory\/scripts\/checkout\.sh/);
  expect(openDialog().textContent).toMatch(/jidoka checkout/);
  expect(openDialog().textContent).toMatch(/Timeout5m/);
  expect(openDialog().querySelector("input, textarea"), "nothing here edits the factory").toBe(null);

  await press(dom, active(), "Escape");
  await eventually(() => expect(dialog(), "Escape closes it").toBe(null));
  await eventually(() => expect(document.activeElement === checkout, "focus returns to the step").toBeTruthy());
  expect(checkout.getAttribute("aria-expanded")).toBe("false");
  expect(checkout.dataset.selected).toBe(undefined);
});

test("the dialog of an agent step shows its overridden harness, front matter and prompt; a gate and a trigger show theirs", { timeout: 30000 }, async context => {
  const { dom } = await mount(context, "pipelines-detail");
  await ready();

  await click(dom, node("neon", "implement"));
  await eventually(() => expect(dialog()).toBeTruthy());
  const step = query("[data-step-agent=implement]", openDialog());
  expect(step.textContent).toMatch(/factory\/agents\/implement\.md/);
  expect(step.textContent).toMatch(/Overridden/);
  expect(step.textContent).toMatch(/File default: Claude Code opus/);
  expect(step.textContent).toMatch(/harness: claude\s*model: opus/);
  expect(step.textContent).toMatch(/Prompt/);
  expect(openDialog().querySelector("[data-slot=badge] [data-slot=badge]")).toBe(null);
  await press(dom, active(), "Escape");
  await eventually(() => expect(dialog()).toBe(null));

  await click(dom, node("schema-change", "approve-migration"));
  await eventually(() => expect(dialog()).toBeTruthy());
  expect(openDialog().textContent).toMatch(/Timeout1d|Timeout24h/);
  expect(openDialog().textContent).toMatch(/Gate messageApply this backfill to production\?/);
  expect(openDialog().textContent).toMatch(/Details fileplan\.md/);
  await press(dom, active(), "Escape");
  await eventually(() => expect(dialog()).toBe(null));

  await click(dom, node("schema-change", "notify-web"));
  await eventually(() => expect(dialog()).toBeTruthy());
  expect(openDialog().textContent).toMatch(/Target pipelineweb/);
  expect(openDialog().textContent, "inputs read in alphabetical order").toMatch(/Inputsenv\s*stagingregion\s*eu-west/);
});

test("an agent is a disclosure that opens to its file, where it runs and its prompt; what is folded away stays out of the page until opened", { timeout: 30000 }, async context => {
  const { dom } = await mount(context, "pipelines-detail");
  await ready();
  const rows = queryAll("[data-agent-group]");
  expect(rows.map(row => row.dataset.agentGroup), "the reusable roles lead").toStrictEqual(["implement", "merge-gate", "publish"]);
  const implement = query<HTMLDetailsElement>("details", rows[0]);
  expect(implement.open, "every agent starts closed").toBe(false);
  expect(query("summary", implement).textContent).toMatch(/implement2 variantsimplement, implement-neon/);
  expect(implement.querySelector("[data-variant]"), "closed, it holds nothing").toBe(null);

  await click(dom, query("summary", implement));
  expect(implement.open).toBe(true);
  const variants = queryAll("[data-variant]", implement);
  expect(variants.map(variant => variant.dataset.variant)).toStrictEqual(["implement", "implement-neon"]);
  expect(variants[1].textContent).toMatch(/factory\/agents\/implement-neon\.md/);
  expect(variants[1].textContent).toMatch(/harness: agy\s*model: gemini-4-neon-high/);
  expect(variants[1].textContent).toMatch(/neon.*implement.*Overridden|neon.*implement/);
  expect(implement.textContent).toMatch(/Variants sharing this prompt/);
  expect(implement.textContent).toMatch(/Shared prompt/);

  const single = query<HTMLDetailsElement>("details", rows[1]);
  await click(dom, query("summary", single));
  expect(single.textContent).toMatch(/factory\/agents\/merge-gate\.md/);
  expect(single.textContent).toMatch(/Used byWhere merge-gate runs|Used by/);
  expect(queryAll("[data-use]", single).map(use => query("code", use).textContent)).toStrictEqual(["default", "reviewed", "web"]);

  const folds = () => queryAll<HTMLDetailsElement>("[data-agents] > [data-slot=panel-section] > details").map(fold => [query("summary", fold).textContent, fold.open]);
  expect(folds()).toStrictEqual([["Pipeline-specific agents (2)", false], ["Unused agents (1)", false]]);
  expect(document.querySelector('[aria-label="Agents only in reviewed"]'), "closed, pipeline-specific agents are not in the page").toBe(null);
  expect(document.querySelector('[aria-label="Unused agents"]')).toBe(null);

  const [specific, unused] = queryAll<HTMLDetailsElement>("[data-agents] > [data-slot=panel-section] > details");
  await click(dom, query("summary", specific));
  expect(query('[aria-label="Agents only in reviewed"]').textContent).toMatch(/review.*Codex.*gpt-5-codex.*reviewed/);
  await click(dom, query("summary", unused));
  expect(query('[aria-label="Unused agents"]').textContent).toMatch(/triageCodex default.*No pipeline/);
});

test("factory files that are out of date get a Banner that says which and what to run", { timeout: 30000 }, async context => {
  await mount(context, "pipelines-detail");
  await eventually(() => expect(document.querySelector("[data-factory-warning]")).toBeTruthy());
  const warning = query("[data-factory-warning]");
  expect(warning.dataset.slot).toBe("banner");
  expect(warning.dataset.andon).toBe("attention");
  expect(warning.textContent).toMatch(/2 factory files are out of date/);
  expect(warning.textContent).toMatch(/jidoka factory upgrade.*jidoka reload/);
  expect(warning.textContent).toMatch(/agents\/publish\.md \(edited locally\)/);
  expect(warning.textContent).toMatch(/scripts\/checkout\.sh/);
  expect(warning.textContent).not.toMatch(/\(outdated\)/);
});

test("with nothing in the factory the page says what belongs here, twice, and offers no figure", { timeout: 30000 }, async context => {
  await mount(context, "no-factory");
  await eventually(() => expect(document.querySelectorAll("[data-slot=empty-state]").length).toBe(2));
  expect(queryAll("[data-slot=empty-state] h2").map(title => title.textContent)).toStrictEqual(["No pipelines yet", "No agents yet"]);
  expect(query("[data-slot=empty-state]").textContent).toMatch(/factory\/pipelines\/.*jidoka reload/);
  expect(query("[data-settings-sub]").textContent).toBe("0 pipelines and 0 agents.");
  expect(document.querySelector("[data-pipeline-card]")).toBe(null);
  expect(document.querySelector("[data-hairline]")).toBe(null);
});

test("a failed load is an ErrorBanner with Retry, and Retry loads the page", { timeout: 30000 }, async context => {
  const { dom, switchTo } = await mount(context, "error");
  await eventually(() => expect(document.querySelector("[data-slot=error-banner]")).toBeTruthy());
  const banner = query("[data-slot=error-banner]");
  expect(banner.textContent).toMatch(/Couldn’t load the pipelines/);
  expect(document.querySelector("[data-settings-skeleton]")).toBe(null);
  expect(document.querySelector("[data-pipeline-card]")).toBe(null);
  switchTo("factory");
  await click(dom, required(queryAll("button", banner).find(button => button.textContent === "Retry"), "Retry button"));
  await eventually(() => expect(document.querySelectorAll("[data-pipeline-card]").length).toBe(4));
  expect(document.querySelector("[data-slot=error-banner]")).toBe(null);
});

test("while the factory loads the page shows its own layout: pipeline panels with steps in a row, then agent rows", { timeout: 30000 }, async context => {
  let release = () => {};
  const held = new Promise<Response>(resolve => { release = () => resolve(connectReply()); });
  await mount(context, "factory", { answer: (method, url) => (isPipelinesCall(url, "ListPipelines") ? held : undefined) });
  const loading = query("[data-settings-skeleton]");
  expect(loading.getAttribute("role")).toBe("status");
  expect(loading.getAttribute("aria-busy")).toBe("true");
  expect(loading.textContent).toMatch(/Loading pipelines/);
  expect(loading.querySelectorAll("[data-skeleton-node]").length).toBe(6);
  expect(loading.querySelectorAll("[data-skeleton-row]").length).toBe(3);
  expect(loading.querySelectorAll("[data-slot=skeleton][aria-hidden=true]").length, "a skeleton says nothing to a screen reader").toBe(loading.querySelectorAll("[data-slot=skeleton]").length);
  expect(document.querySelector("[data-settings-sub] [data-slot=skeleton]"), "the line under the title holds its height").toBeTruthy();
  await act(async () => release());
});

test("Pipelines draws on the tokens alone: no legacy class, colour literal or length in its JSX, and its styles.css blocks are gone", async () => {
  const folder = "./settings/pipelines/";
  const files = (await readdir(new URL(folder, srcDir))).map(name => folder + name);
  files.push("./job/pipeline.tsx", "./components/ui/pipeline-strip.tsx", "./agent-badge.tsx");
  const legacy = /(?<![\w-])(?:pill|list|empty|page-note|page-sub|page-warning|factory-warning|ticket-meta|label|panel|preset-[\w-]+|pipeline-[\w-]+|inspector(?:-[\w-]+)?|step-[\w-]+|agent-[\w-]+|settings-[\w-]+|runner-label|skeleton(?:-[\w-]+)?|state-working|chart-title)(?![\w-])/;
  for (const file of files) {
    const code = (await readFile(new URL(file, srcDir), "utf8")).replace(/\/\/.*$/gm, "").replace(/\{\/\*[\s\S]*?\*\/\}/g, "");
    for (const [, classes] of code.matchAll(/className="([^"]*)"/g)) expect(classes, `${file} uses a legacy class: ${classes}`).not.toMatch(legacy);
    expect(code, `${file} has a colour literal`).not.toMatch(/#[0-9a-f]{3,8}\b|\b(?:rgba?|hsla?|oklch)\(/i);
    expect(code, `${file} has a raw length or an inline style`).not.toMatch(/\d(?:px|rem)\b|style=\{/);
    expect(code, `${file} imports a legacy component`).not.toMatch(/components\/legacy/);
    // pipelines.ts is where the kinds are classified, and so where they are named.
    if (!file.endsWith("/pipelines.ts")) expect(code, `${file} branches on a step kind the table already names`).not.toMatch(/kind === "(?:gate|trigger|shell|agent)"/);
  }
  const styles = await readFile(new URL("./styles.css", srcDir), "utf8");
  expect(styles, "the screen's styles.css blocks are gone").not.toMatch(/\.(?:preset-|pipeline|inspector|step-|agent-|runner-label)/);
  await expect(readFile(new URL("./settings-pages.jsx", srcDir)), "the old page is gone").rejects.toThrow();
});

test("with Pipelines the last screen on the tokens, the legacy layer is gone: its theme, element styles, components and region", async () => {
  const styles = await readFile(new URL("./styles.css", srcDir), "utf8");
  expect(styles).not.toMatch(/Legacy theme|--legacy-|--(?:background|surface|muted|foreground|primary|danger):|\.settings-body|\.page\b|\.pill\b|@keyframes run-spin|\[data-tokens\]/);
  expect(styles, "the page's ground and type are the tokens'").toMatch(/^body \{[^}]*var\(--color-background-body\)[^}]*var\(--font-sans\)/m);
  for (const gone of ["./components/legacy/button.jsx", "./components/legacy/error-banner.jsx", "./components/legacy/select.jsx", "./settings/legacy.jsx"]) {
    await expect(readFile(new URL(gone, srcDir)), gone).rejects.toThrow();
  }
  expect(await readFile(new URL("./main.tsx", srcDir), "utf8"), "the legacy face is no longer loaded").not.toMatch(/fontsource-variable\/inter/);
  expect(await readFile(new URL("./settings/shell.tsx", srcDir), "utf8")).not.toMatch(/onTokens|settings-body/);
  expect(await readFile(new URL("./settings.ts", srcDir), "utf8")).not.toMatch(/settingsPageOnTokens/);
});
