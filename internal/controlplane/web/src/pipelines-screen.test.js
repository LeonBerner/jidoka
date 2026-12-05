// Settings: Pipelines and agents as redesigned on the design system (#31):
// pipelines drawn with the strip Job detail uses, each step's details in a
// dialog that holds focus and gives it back, agents in disclosures, loading,
// empty and error states, and nothing drawn outside the tokens. Each test
// reads the same fixture scenarios the browser tests do.
import assert from "node:assert/strict";
import { readdir, readFile } from "node:fs/promises";
import test from "node:test";
import React, { act } from "react";
import { JSDOM } from "jsdom";
import { loadScenario, respond } from "../e2e/fixtures.js";
import { testVite } from "./test-vite.js";

async function eventually(check, attempts = 80) {
  for (let i = 0; i < attempts; i++) {
    try { check(); return; } catch (error) { if (i === attempts - 1) throw error; }
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }
}

// mount renders the page in a fresh DOM against a fixture scenario. answer can
// replace a response, or hold it by returning a promise.
async function mount(context, scenario, { answer } = {}) {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/settings/pipelines", pretendToBeVisual: true });
  const previous = new Map();
  for (const name of ["window", "document", "navigator", "HTMLElement", "Element", "Node", "NodeFilter", "ShadowRoot", "Event", "CustomEvent", "KeyboardEvent", "MouseEvent", "FocusEvent", "MutationObserver", "getComputedStyle", "requestAnimationFrame", "cancelAnimationFrame", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }
  let fixtures = loadScenario(scenario);
  globalThis.fetch = async (url, options = {}) => {
    const held = answer?.(options.method || "GET", url);
    if (held) return held;
    const { status, body } = respond(fixtures, options.method || "GET", url);
    return { ok: status < 400, status, json: async () => body };
  };
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;
  const server = await testVite();
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(document.getElementById("root"));
  context.after(async () => {
    await act(async () => root.unmount());
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else delete globalThis[name];
    }
  });
  (await server.ssrLoadModule("/src/settings/use-resource.js")).clearSettingsCache();
  const { PipelinesPage } = await server.ssrLoadModule("/src/settings/pipelines/pipelines-page.jsx");
  await act(async () => root.render(React.createElement(PipelinesPage, { onSignedOut() {} })));
  return { dom, switchTo: next => { fixtures = loadScenario(next); } };
}

const click = (dom, element) => act(async () => { element.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true, cancelable: true })); });
const press = (dom, element, key) => act(async () => { element.dispatchEvent(new dom.window.KeyboardEvent("keydown", { key, bubbles: true, cancelable: true })); });
const focus = element => act(async () => { element.focus(); });
const card = name => document.querySelector(`[data-pipeline-card="${name}"]`);
const node = (pipeline, step) => card(pipeline).querySelector(`[data-step="${step}"] button`);
const dialog = () => document.querySelector('[role="dialog"]');
const ready = () => eventually(() => assert.ok(document.querySelector("[data-pipeline-card]")));

test("every kind of step is named and drawn from one table, and none takes a hue", async () => {
  const { stepKinds, kindOf } = await (await testVite()).ssrLoadModule("/src/settings/pipelines/step-kinds.js");
  const steps = {
    agent: { name: "implement", run: "jidoka agent implement", agents: [{ name: "implement", harness: "claude" }] },
    script_agent: { name: "review", run: "review.sh", scripts: [{ path: "scripts/review.sh", content: "" }], agents: [{ name: "review", harness: "claude" }] },
    shell: { name: "checkout", run: "checkout.sh", agents: [] },
    gate: { name: "approve", gate: { message: "Ship it?" }, agents: [] },
    trigger: { name: "notify", trigger: { pipeline: "web" }, agents: [] },
  };
  assert.deepEqual(Object.keys(stepKinds).sort(), Object.keys(steps).sort());
  for (const [kind, step] of Object.entries(steps)) assert.equal(kindOf(step), stepKinds[kind], `${kind} reads its own row`);
  assert.deepEqual(Object.values(stepKinds).map(kind => kind.label), ["Agent", "Script and agent", "Shell", "Gate", "Trigger"]);
  assert.equal(new Set(Object.values(stepKinds).map(kind => kind.icon)).size, 5, "each kind has an icon of its own");
  for (const kind of Object.values(stepKinds)) assert.deepEqual(Object.keys(kind).sort(), ["icon", "label"], "a kind is a word and an icon, never a colour");
});

test("agents lay out as reusable roles first, with pipeline-specific and unused agents folded behind them", async () => {
  const { agentSections } = await (await testVite()).ssrLoadModule("/src/settings/pipelines/agent-sections.js");
  const agents = [
    { name: "implement", harness: "claude", prompt: "Implement.", pipelines: ["default", "web"] },
    { name: "writer", harness: "agy", prompt: "Write.", pipelines: ["spec"] },
    { name: "scratch", harness: "pi", prompt: "Old.", pipelines: [] },
  ];
  const shown = agentSections(agents).map(section => [section.key, section.fold || null, section.blocks.map(block => [block.heading, block.label, block.groups.map(group => group.key)])]);
  assert.deepEqual(shown, [
    ["primary", null, [["Reusable roles", "Reusable agents", ["implement"]]]],
    ["pipelines", "Pipeline-specific agents (1)", [["Only in spec", "Agents only in spec", ["writer"]]]],
    ["unused", "Unused agents (1)", [["", "Unused agents", ["scratch"]]]],
  ]);
  const alone = agentSections([{ name: "scratch", harness: "pi", prompt: "Old.", pipelines: [] }]);
  assert.deepEqual(alone.map(section => [section.key, section.fold || null, section.blocks[0].heading]), [["unused", null, "Unused agents"]], "with nothing else in use, unused agents are the page");
  assert.deepEqual(agentSections([]), []);
});

test("a pipeline is a Panel, a strip of numbered steps, and its facts in a description list", { timeout: 30000 }, async context => {
  await mount(context, "pipelines-detail");
  await ready();
  assert.equal(document.querySelector("[data-settings-sub]").textContent, "5 pipelines and 7 agents.");
  assert.deepEqual([...document.querySelectorAll("[data-pipeline-card]")].map(panel => panel.dataset.pipelineCard), ["default", "reviewed", "schema-change", "web", "neon"]);
  assert.equal(document.querySelectorAll("[data-pipeline-card] h2").length, 5, "each pipeline's panel is named by its title");
  assert.ok(document.querySelector('[data-pipeline-card="default"] [data-slot="panel"], [data-slot="panel"][data-pipeline-card="default"]'));

  const badges = name => [...card(name).querySelector("header").querySelectorAll("[data-slot=badge]")].map(badge => badge.textContent);
  assert.deepEqual(badges("default"), ["Default", "1h timeout"]);
  assert.deepEqual(badges("neon"), ["Extends reviewed", "Antigravitygemini-4-neon-high", "1h 30m timeout"]);
  assert.equal(document.querySelector("[data-pipeline-card] [data-andon]"), null, "a pipeline's badges are neutral: a hue is only ever a state");

  const strip = card("default").querySelector("[data-pipeline]");
  assert.equal(strip.getAttribute("aria-label"), "Steps of default");
  assert.deepEqual([...strip.querySelectorAll("[data-pipeline-name]")].map(name => name.textContent), ["checkout", "implement", "publish", "merge-gate", "merge"]);
  assert.deepEqual([...strip.querySelectorAll("li")].map(item => item.querySelector("button span[aria-hidden]").textContent), ["1", "2", "3", "4", "5"], "the glyph is the step's number");
  const checkout = strip.querySelector('[data-step="checkout"]');
  assert.equal(checkout.dataset.kind, "shell");
  assert.match(checkout.querySelector("[data-pipeline-meta]").textContent, /^Shell5m$/, "its kind and timeout, each its own fact");
  assert.equal(checkout.querySelector("code").textContent, "checkout.sh", "a shell step shows its command");
  assert.deepEqual([...strip.querySelectorAll('[data-step="implement"] [data-agent-badge]')].map(badge => badge.title), ["Agent implement, on Claude Code, model opus"]);

  const gate = card("schema-change").querySelector('[data-kind="gate"]');
  assert.match(gate.querySelector("[data-pipeline-meta]").textContent, /Gate24h/);
  assert.match(gate.textContent, /Apply this backfill to production\?/);
  assert.equal(card("schema-change").querySelector('[data-kind="trigger"] code').textContent, "→ web");
  assert.match(node("neon", "implement").parentElement.textContent, /Overridden/, "a step that runs an agent on another harness than its file says so");
  assert.doesNotMatch(node("default", "implement").parentElement.textContent, /Overridden/);

  const facts = name => [...card(name).querySelectorAll("[data-slot=description-list] > div")].map(row => [row.querySelector("dt").textContent, row.querySelector("dd").textContent]);
  assert.deepEqual(facts("default"), [
    ["Inputs", "base_branchDefault mainThe branch the pull request targetsticketRequiredThe issue this change answers"],
    ["On merge", "webchannel=releasesenv=staging"],
  ]);
  assert.deepEqual(facts("web"), [["Runs on", "linux"]]);
  assert.equal(card("reviewed").querySelector("[data-slot=description-list]"), null, "a pipeline with nothing to say draws no list");
});

test("a step opens in a dialog that holds focus, shows the step as selected, closes on Escape and gives focus back", { timeout: 30000 }, async context => {
  const { dom } = await mount(context, "pipelines-detail");
  await ready();
  const checkout = node("neon", "checkout");
  assert.equal(checkout.getAttribute("aria-label"), "Inspect step 1, checkout (Shell)");
  assert.equal(checkout.getAttribute("aria-haspopup"), "dialog");
  assert.equal(checkout.getAttribute("aria-expanded"), "false");
  assert.equal(dialog(), null, "nothing is open until a step is chosen");

  await focus(checkout);
  await click(dom, checkout);
  await eventually(() => assert.ok(dialog()));
  await eventually(() => assert.ok(dialog().contains(document.activeElement), "focus moves into the dialog"));
  assert.equal(document.getElementById(dialog().getAttribute("aria-labelledby")).textContent, "Step 1, checkout");
  assert.match(document.getElementById(dialog().getAttribute("aria-describedby")).textContent, /Shell step in neon/);
  assert.equal(checkout.getAttribute("aria-expanded"), "true");
  assert.equal(checkout.dataset.selected, "true", "the step whose dialog is open is selected");
  assert.match(dialog().textContent, /factory\/scripts\/checkout\.sh/);
  assert.match(dialog().textContent, /jidoka checkout/);
  assert.match(dialog().textContent, /Timeout5m/);
  assert.equal(dialog().querySelector("input, textarea"), null, "nothing here edits the factory");

  await press(dom, document.activeElement, "Escape");
  await eventually(() => assert.equal(dialog(), null, "Escape closes it"));
  await eventually(() => assert.ok(document.activeElement === checkout, "focus returns to the step"));
  assert.equal(checkout.getAttribute("aria-expanded"), "false");
  assert.equal(checkout.dataset.selected, undefined);
});

test("the dialog of an agent step shows its overridden harness, front matter and prompt; a gate and a trigger show theirs", { timeout: 30000 }, async context => {
  const { dom } = await mount(context, "pipelines-detail");
  await ready();

  await click(dom, node("neon", "implement"));
  await eventually(() => assert.ok(dialog()));
  const agent = dialog().querySelector("[data-step-agent=implement]");
  assert.match(agent.textContent, /factory\/agents\/implement\.md/);
  assert.match(agent.textContent, /Overridden/);
  assert.match(agent.textContent, /File default: Claude Code opus/);
  assert.match(agent.textContent, /harness: claude\s*model: opus/);
  assert.match(agent.textContent, /Prompt/);
  assert.equal(dialog().querySelector("[data-slot=badge] [data-slot=badge]"), null);
  await press(dom, document.activeElement, "Escape");
  await eventually(() => assert.equal(dialog(), null));

  await click(dom, node("schema-change", "approve-migration"));
  await eventually(() => assert.ok(dialog()));
  assert.match(dialog().textContent, /Timeout1d|Timeout24h/);
  assert.match(dialog().textContent, /Gate messageApply this backfill to production\?/);
  assert.match(dialog().textContent, /Details fileplan\.md/);
  await press(dom, document.activeElement, "Escape");
  await eventually(() => assert.equal(dialog(), null));

  await click(dom, node("schema-change", "notify-web"));
  await eventually(() => assert.ok(dialog()));
  assert.match(dialog().textContent, /Target pipelineweb/);
  assert.match(dialog().textContent, /Variablesenv\s*stagingregion\s*eu-west/, "variables read in alphabetical order");
});

test("an agent is a disclosure that opens to its file, where it runs and its prompt; what is folded away stays out of the page until opened", { timeout: 30000 }, async context => {
  const { dom } = await mount(context, "pipelines-detail");
  await ready();
  const rows = [...document.querySelectorAll("[data-agent-group]")];
  assert.deepEqual(rows.map(row => row.dataset.agentGroup), ["implement", "merge-gate", "publish"], "the reusable roles lead");
  const implement = rows[0].querySelector("details");
  assert.equal(implement.open, false, "every agent starts closed");
  assert.match(implement.querySelector("summary").textContent, /implement2 variantsimplement, implement-neon/);
  assert.equal(implement.querySelector("[data-variant]"), null, "closed, it holds nothing");

  await click(dom, implement.querySelector("summary"));
  assert.equal(implement.open, true);
  const variants = [...implement.querySelectorAll("[data-variant]")];
  assert.deepEqual(variants.map(variant => variant.dataset.variant), ["implement", "implement-neon"]);
  assert.match(variants[1].textContent, /factory\/agents\/implement-neon\.md/);
  assert.match(variants[1].textContent, /harness: agy\s*model: gemini-4-neon-high/);
  assert.match(variants[1].textContent, /neon.*implement.*Overridden|neon.*implement/);
  assert.match(implement.textContent, /Variants sharing this prompt/);
  assert.match(implement.textContent, /Shared prompt/);

  const single = rows[1].querySelector("details");
  await click(dom, single.querySelector("summary"));
  assert.match(single.textContent, /factory\/agents\/merge-gate\.md/);
  assert.match(single.textContent, /Used byWhere merge-gate runs|Used by/);
  assert.deepEqual([...single.querySelectorAll("[data-use]")].map(use => use.querySelector("code").textContent), ["default", "reviewed", "web"]);

  const folds = () => [...document.querySelectorAll("[data-agents] > [data-slot=panel-section] > details")].map(fold => [fold.querySelector("summary").textContent, fold.open]);
  assert.deepEqual(folds(), [["Pipeline-specific agents (2)", false], ["Unused agents (1)", false]]);
  assert.equal(document.querySelector('[aria-label="Agents only in reviewed"]'), null, "closed, pipeline-specific agents are not in the page");
  assert.equal(document.querySelector('[aria-label="Unused agents"]'), null);

  const [specific, unused] = [...document.querySelectorAll("[data-agents] > [data-slot=panel-section] > details")];
  await click(dom, specific.querySelector("summary"));
  assert.match(document.querySelector('[aria-label="Agents only in reviewed"]').textContent, /review.*Codex.*gpt-5-codex.*reviewed/);
  await click(dom, unused.querySelector("summary"));
  assert.match(document.querySelector('[aria-label="Unused agents"]').textContent, /triageCodex default.*No pipeline/);
});

test("factory files that are out of date get a Banner that says which and what to run", { timeout: 30000 }, async context => {
  await mount(context, "pipelines-detail");
  await eventually(() => assert.ok(document.querySelector("[data-factory-warning]")));
  const warning = document.querySelector("[data-factory-warning]");
  assert.equal(warning.dataset.slot, "banner");
  assert.equal(warning.dataset.andon, "attention");
  assert.match(warning.textContent, /2 factory files are out of date/);
  assert.match(warning.textContent, /jidoka factory upgrade.*jidoka reload/);
  assert.match(warning.textContent, /agents\/publish\.md \(edited locally\)/);
  assert.match(warning.textContent, /scripts\/checkout\.sh/);
  assert.doesNotMatch(warning.textContent, /\(outdated\)/);
});

test("with nothing in the factory the page says what belongs here, twice, and offers no figure", { timeout: 30000 }, async context => {
  await mount(context, "no-factory");
  await eventually(() => assert.equal(document.querySelectorAll("[data-slot=empty-state]").length, 2));
  assert.deepEqual([...document.querySelectorAll("[data-slot=empty-state] h2")].map(title => title.textContent), ["No pipelines yet", "No agents yet"]);
  assert.match(document.querySelector("[data-slot=empty-state]").textContent, /factory\/pipelines\/.*jidoka reload/);
  assert.equal(document.querySelector("[data-settings-sub]").textContent, "0 pipelines and 0 agents.");
  assert.equal(document.querySelector("[data-pipeline-card]"), null);
  assert.equal(document.querySelector("[data-hairline]"), null);
});

test("a failed load is an ErrorBanner with Retry, and Retry loads the page", { timeout: 30000 }, async context => {
  const { dom, switchTo } = await mount(context, "error");
  await eventually(() => assert.ok(document.querySelector("[data-slot=error-banner]")));
  const banner = document.querySelector("[data-slot=error-banner]");
  assert.match(banner.textContent, /Couldn’t load the pipelines/);
  assert.equal(document.querySelector("[data-settings-skeleton]"), null);
  assert.equal(document.querySelector("[data-pipeline-card]"), null);
  switchTo("factory");
  await click(dom, [...banner.querySelectorAll("button")].find(button => button.textContent === "Retry"));
  await eventually(() => assert.equal(document.querySelectorAll("[data-pipeline-card]").length, 4));
  assert.equal(document.querySelector("[data-slot=error-banner]"), null);
});

test("while the factory loads the page shows its own layout: pipeline panels with steps in a row, then agent rows", { timeout: 30000 }, async context => {
  let release;
  const held = new Promise(resolve => { release = resolve; });
  await mount(context, "factory", { answer: (method, url) => (url === "/api/v1/pipelines" ? held.then(() => undefined) : undefined) });
  const loading = document.querySelector("[data-settings-skeleton]");
  assert.equal(loading.getAttribute("role"), "status");
  assert.equal(loading.getAttribute("aria-busy"), "true");
  assert.match(loading.textContent, /Loading pipelines/);
  assert.equal(loading.querySelectorAll("[data-skeleton-node]").length, 6);
  assert.equal(loading.querySelectorAll("[data-skeleton-row]").length, 3);
  assert.equal(loading.querySelectorAll("[data-slot=skeleton][aria-hidden=true]").length, loading.querySelectorAll("[data-slot=skeleton]").length, "a skeleton says nothing to a screen reader");
  assert.ok(document.querySelector("[data-settings-sub] [data-slot=skeleton]"), "the line under the title holds its height");
  await act(async () => release());
});

test("Pipelines draws on the tokens alone: no legacy class, colour literal or length in its JSX, and its styles.css blocks are gone", async () => {
  const folder = "./settings/pipelines/";
  const files = (await readdir(new URL(folder, import.meta.url))).map(name => folder + name);
  files.push("./job/pipeline.jsx", "./components/ui/pipeline-strip.jsx", "./agent-badge.jsx");
  const legacy = /(?<![\w-])(?:pill|list|empty|page-note|page-sub|page-warning|factory-warning|ticket-meta|label|panel|preset-[\w-]+|pipeline-[\w-]+|inspector(?:-[\w-]+)?|step-[\w-]+|agent-[\w-]+|settings-[\w-]+|runner-label|skeleton(?:-[\w-]+)?|state-working|chart-title)(?![\w-])/;
  for (const file of files) {
    const code = (await readFile(new URL(file, import.meta.url), "utf8")).replace(/\/\/.*$/gm, "").replace(/\{\/\*[\s\S]*?\*\/\}/g, "");
    for (const [, classes] of code.matchAll(/className="([^"]*)"/g)) assert.doesNotMatch(classes, legacy, `${file} uses a legacy class: ${classes}`);
    assert.doesNotMatch(code, /#[0-9a-f]{3,8}\b|\b(?:rgba?|hsla?|oklch)\(/i, `${file} has a colour literal`);
    assert.doesNotMatch(code, /\d(?:px|rem)\b|style=\{/, `${file} has a raw length or an inline style`);
    assert.doesNotMatch(code, /components\/legacy/, `${file} imports a legacy component`);
    assert.doesNotMatch(code, /kind === "(?:gate|trigger|shell|agent)"/, `${file} branches on a step kind the table already names`);
  }
  const styles = await readFile(new URL("./styles.css", import.meta.url), "utf8");
  assert.doesNotMatch(styles, /\.(?:preset-|pipeline|inspector|step-|agent-|runner-label)/, "the screen's styles.css blocks are gone");
  await assert.rejects(readFile(new URL("./settings-pages.jsx", import.meta.url)), "the old page is gone");
});

test("with Pipelines the last screen on the tokens, the legacy layer is gone: its theme, element styles, components and region", async () => {
  const styles = await readFile(new URL("./styles.css", import.meta.url), "utf8");
  assert.doesNotMatch(styles, /Legacy theme|--legacy-|--(?:background|surface|muted|foreground|primary|danger):|\.settings-body|\.page\b|\.pill\b|@keyframes run-spin|\[data-tokens\]/);
  assert.match(styles, /^body \{[^}]*var\(--color-background-body\)[^}]*var\(--font-sans\)/m, "the page's ground and type are the tokens'");
  for (const gone of ["./components/legacy/button.jsx", "./components/legacy/error-banner.jsx", "./components/legacy/select.jsx", "./settings/legacy.jsx"]) {
    await assert.rejects(readFile(new URL(gone, import.meta.url)), gone);
  }
  assert.doesNotMatch(await readFile(new URL("./main.jsx", import.meta.url), "utf8"), /fontsource-variable\/inter/, "the legacy face is no longer loaded");
  assert.doesNotMatch(await readFile(new URL("./settings/shell.jsx", import.meta.url), "utf8"), /onTokens|settings-body/);
  assert.doesNotMatch(await readFile(new URL("./settings.js", import.meta.url), "utf8"), /settingsPageOnTokens/);
});
