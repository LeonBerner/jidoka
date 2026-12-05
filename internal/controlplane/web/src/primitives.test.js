import assert from "node:assert/strict";
import { readdir, readFile } from "node:fs/promises";
import test from "node:test";
import React, { act } from "react";
import { JSDOM } from "jsdom";
import { renderToStaticMarkup } from "react-dom/server";
import { testVite } from "./test-vite.js";

const ui = new URL("./components/ui/", import.meta.url);

async function load(context, file) {
  const server = await testVite();
  return server.ssrLoadModule(file);
}

async function primitiveSources() {
  const names = (await readdir(ui)).filter(name => /\.jsx?$/.test(name));
  return Promise.all(names.map(async name => ({ name, source: await readFile(new URL(name, ui), "utf8") })));
}

// The token layer is styles.css. A primitive that writes its own colour or
// length has stepped outside it.
test("primitives use tokens: no colour literal, no px or rem, nothing off the 4px grid", async () => {
  const banned = [
    [/#[0-9a-f]{3,8}\b/i, "a hex colour"],
    [/\b(?:rgba?|hsla?|oklch|oklab|lab|lch|color-mix)\(/, "a colour function"],
    [/\d(?:px|rem)\b/, "a px or rem length"],
    [/[\w:]-\d+\.5\b/, "a half step off the 4px grid"],
  ];
  for (const { name, source } of [...await primitiveSources(), { name: "gallery.jsx", source: await readFile(new URL("./gallery.jsx", import.meta.url), "utf8") }]) {
    const code = source.replace(/\/\/.*$/gm, "").replace(/\/\*[\s\S]*?\*\//g, "");
    for (const [pattern, what] of banned) assert.doesNotMatch(code, pattern, `${name} has ${what}`);
  }
});

test("every control a keyboard reaches shows the focus ring", async context => {
  const { focusRing } = await load(context, "/src/lib/utils.js");
  const { Button } = await load(context, "/src/components/ui/button.jsx");
  const { IconButton } = await load(context, "/src/components/ui/icon-button.jsx");
  const { Input, Textarea } = await load(context, "/src/components/ui/input.jsx");
  const { Select } = await load(context, "/src/components/ui/select.jsx");
  const { Checkbox, Switch } = await load(context, "/src/components/ui/checkbox.jsx");
  const { Badge, StatusBadge } = await load(context, "/src/components/ui/badge.jsx");
  const { Tabs, TabsList, TabsTrigger, TabsContent } = await load(context, "/src/components/ui/tabs.jsx");
  const { CopyButton } = await load(context, "/src/components/ui/copy-button.jsx");
  const { SegmentedControl } = await load(context, "/src/components/ui/segmented-control.jsx");
  const { Disclosure } = await load(context, "/src/components/ui/disclosure.jsx");
  const h = React.createElement;
  const controls = {
    button: h(Button, null, "Start job"),
    "icon-button": h(IconButton, { label: "Retry step" }, "x"),
    "copy-button": h(CopyButton, { value: "t_1" }),
    input: h(Input),
    textarea: h(Textarea),
    select: h(Select, null, h("option", null, "ship")),
    checkbox: h(Checkbox),
    switch: h(Switch),
    "badge link": h(Badge, { href: "https://example.com" }, "main"),
    "status badge link": h(StatusBadge, { state: "done", href: "https://example.com" }),
    tab: h(Tabs, { defaultValue: "a" }, h(TabsList, null, h(TabsTrigger, { value: "a" }, "A")), h(TabsContent, { value: "a" }, "a")),
    disclosure: h(Disclosure, { summary: "Prompt" }, "Fix it"),
    "segmented control": h(SegmentedControl, { label: "Time range", options: [{ value: 7, label: "7 days" }], value: 7, onChange() {} }),
    "section disclosure": h(Disclosure, { title: "Detailed metrics" }, "more"),
  };
  const ring = focusRing.split(" ");
  for (const [name, element] of Object.entries(controls)) {
    const dom = new JSDOM(renderToStaticMarkup(element));
    const focusable = dom.window.document.querySelector("a, button, input, select, textarea, summary, [role=tab]");
    assert.ok(focusable, `${name} renders a focusable element`);
    for (const utility of ring) assert.ok(focusable.classList.contains(utility), `${name} has ${utility}`);
    assert.ok(focusable.closest("[data-slot]"), `${name} carries data-slot, so legacy element styles skip it`);
  }
});

test("a status badge is an icon and a word for each andon state, never colour alone", async context => {
  const { StatusBadge } = await load(context, "/src/components/ui/badge.jsx");
  const { andon, andonStates } = await load(context, "/src/components/ui/status.js");
  assert.deepEqual(andonStates, ["stopped", "attention", "running", "queued", "done", "cancelled"]);
  const icons = new Set();
  for (const state of andonStates) {
    const badge = new JSDOM(renderToStaticMarkup(React.createElement(StatusBadge, { state }))).window.document.querySelector("[data-slot=status-badge]");
    assert.equal(badge.dataset.andon, state);
    assert.equal(badge.textContent, andon[state].label);
    assert.match(badge.className, new RegExp(`--status-${state}-tint`));
    const icon = badge.querySelector("svg");
    assert.equal(icon.getAttribute("aria-hidden"), "true");
    icons.add(icon.getAttribute("class").split(" ")[1]);
    assert.equal(icon.getAttribute("class").includes("animate-spin-running"), state === "running", `only running spins (${state})`);
  }
  assert.equal(icons.size, andonStates.length, "each state has its own icon");

  const merged = new JSDOM(renderToStaticMarkup(React.createElement(StatusBadge, { state: "done", icon: () => React.createElement("svg", { "data-icon": "merge" }) }, "Merged"))).window.document;
  assert.equal(merged.querySelector("[data-andon=done]").textContent, "Merged");
  assert.ok(merged.querySelector("[data-icon=merge]"), "an icon replaces the state's own");
  const unknown = new JSDOM(renderToStaticMarkup(React.createElement(StatusBadge, { state: "exploded" }))).window.document;
  assert.equal(unknown.querySelector("[data-slot=status-badge]").dataset.andon, "queued", "an unknown state is shown as queued");
});

test("a segmented control presses one option, counts each, and hands back the one chosen", async context => {
  const { SegmentedControl } = await load(context, "/src/components/ui/segmented-control.jsx");
  const { Toolbar } = await load(context, "/src/components/ui/toolbar.jsx");
  const chosen = [];
  const options = [{ value: "", label: "All" }, { value: "failed", label: "Failed", count: 2 }, { value: "running", label: "Running", count: 0 }];
  const dom = new JSDOM('<div id="root"></div>');
  const markup = renderToStaticMarkup(React.createElement(Toolbar, { label: "Filter jobs" }, React.createElement(SegmentedControl, { label: "Show jobs that are", options, value: "failed", onChange: value => chosen.push(value) })));
  dom.window.document.getElementById("root").innerHTML = markup;
  const document = dom.window.document;
  assert.equal(document.querySelector('[data-slot="toolbar"]').getAttribute("role"), "group");
  assert.equal(document.querySelector('[data-slot="toolbar"]').getAttribute("aria-label"), "Filter jobs");
  const group = document.querySelector('[data-slot="segmented-control"]');
  assert.equal(group.getAttribute("role"), "group");
  assert.equal(group.getAttribute("aria-label"), "Show jobs that are");
  const buttons = [...group.querySelectorAll("button")];
  assert.deepEqual(buttons.map(button => [button.dataset.value, button.getAttribute("aria-pressed"), button.type]), [["", "false", "button"], ["failed", "true", "button"], ["running", "false", "button"]]);
  assert.deepEqual(buttons.map(button => button.querySelector('[data-slot="segmented-count"]')?.textContent ?? null), [null, "2", "0"], "a count of 0 still shows");
  assert.match(buttons[1].className, /aria-pressed:font-medium/, "the pressed option changes weight, not only colour");

  const { createRoot } = await import("react-dom/client");
  const live = new JSDOM('<div id="root"></div>');
  const saved = ["window", "document", "IS_REACT_ACT_ENVIRONMENT"].map(name => [name, Object.getOwnPropertyDescriptor(globalThis, name)]);
  Object.assign(globalThis, { window: live.window, document: live.window.document, IS_REACT_ACT_ENVIRONMENT: true });
  context.after(() => { for (const [name, descriptor] of saved) descriptor ? Object.defineProperty(globalThis, name, descriptor) : delete globalThis[name]; });
  const root = createRoot(live.window.document.getElementById("root"));
  await act(async () => root.render(React.createElement(SegmentedControl, { label: "Show jobs that are", options, value: "", onChange: value => chosen.push(value) })));
  await act(async () => live.window.document.querySelector('[data-value="running"]').click());
  assert.deepEqual(chosen, ["running"]);
  await act(async () => root.unmount());
});

test("a field labels its control and announces its hint or error", async context => {
  const { Field } = await load(context, "/src/components/ui/field.jsx");
  const { Input } = await load(context, "/src/components/ui/input.jsx");
  const render = props => new JSDOM(renderToStaticMarkup(React.createElement(Field, { label: "Branch", ...props }, React.createElement(Input, { id: props.id })))).window.document;

  const hinted = render({ hint: "Jobs push here", id: "branch" });
  const input = hinted.querySelector("input");
  assert.equal(input.id, "branch", "a control keeps its own id");
  assert.equal(hinted.querySelector("label").htmlFor, "branch");
  assert.equal(hinted.getElementById(input.getAttribute("aria-describedby")).textContent, "Jobs push here");
  assert.equal(input.hasAttribute("aria-invalid"), false);

  const failed = render({ hint: "Jobs push here", error: "A branch name can’t contain spaces" });
  const bad = failed.querySelector("input");
  assert.ok(bad.id, "a control without an id gets one");
  assert.equal(failed.querySelector("label").htmlFor, bad.id);
  assert.equal(bad.getAttribute("aria-invalid"), "true");
  const note = failed.getElementById(bad.getAttribute("aria-describedby"));
  assert.equal(note.textContent, "A branch name can’t contain spaces", "the error replaces the hint");
  assert.equal(note.getAttribute("role"), "alert");

  assert.equal(render({}).querySelector("input").hasAttribute("aria-describedby"), false);

  const acted = render({ id: "branch", action: React.createElement("button", null, "Reset") });
  assert.equal(acted.querySelector("label").nextElementSibling.textContent, "Reset", "an action sits at the far end of the label's line");
  assert.match(acted.querySelector("label").parentElement.className, /min-h-/, "and holds the line's height");
  assert.doesNotMatch(render({ id: "branch" }).querySelector("label").parentElement.className, /min-h-/);
  assert.match(render({ id: "branch", action: null }).querySelector("label").parentElement.className, /min-h-/, "an empty action holds it too, so showing the action moves nothing");

  const described = new JSDOM(renderToStaticMarkup(React.createElement(Field, { label: "Pipeline", hint: "Runs in order" }, React.createElement(Input, { id: "pipeline", "aria-describedby": "pipeline-about" })))).window.document;
  assert.equal(described.querySelector("input").getAttribute("aria-describedby"), "pipeline-about pipeline-note", "the control's own description stays, and the note joins it");
});

test("a notice says what is so in a state's colours and icon, politely", async context => {
  const { Notice } = await load(context, "/src/components/ui/notice.jsx");
  const render = props => new JSDOM(renderToStaticMarkup(React.createElement(Notice, props, "No runner is online"))).window.document;
  const queued = render({}).querySelector("[data-slot=notice]");
  assert.equal(queued.getAttribute("role"), "status");
  assert.equal(queued.dataset.andon, "queued", "a notice is about waiting unless told otherwise");
  assert.equal(queued.querySelector("svg").getAttribute("aria-hidden"), "true");
  assert.match(queued.textContent, /No runner is online/);
  assert.equal(render({ state: "attention" }).querySelector("[data-slot=notice]").dataset.andon, "attention");
  assert.equal(render({ state: "exploded" }).querySelector("[data-slot=notice]").dataset.andon, "queued");
});

test("a problem says what is wrong in a state's colours and icon, then links its fix", async context => {
  const { Problem } = await load(context, "/src/components/ui/problem.jsx");
  const render = (props, text = "main has no branch protection.") => new JSDOM(renderToStaticMarkup(React.createElement(Problem, props, text))).window.document.querySelector("[data-slot=problem]");
  const warning = render({ href: "https://example.com/protect", fix: "Protect the branch" });
  assert.equal(warning.dataset.andon, "attention", "a problem needs someone unless told otherwise");
  assert.equal(warning.querySelector("svg").getAttribute("aria-hidden"), "true");
  const link = warning.querySelector("a[data-slot=text-link]");
  assert.equal(link.getAttribute("href"), "https://example.com/protect");
  assert.equal(link.getAttribute("target"), "_blank", "a guide outside Jidoka opens in a new tab");
  assert.match(warning.textContent, /^main has no branch protection\. Protect the branch \(opens in a new tab\)$/);
  assert.equal(render({ state: "stopped", href: "#/settings/projects" }).querySelector("a").getAttribute("target"), null, "a page inside Jidoka opens in place");
  assert.equal(render({ state: "stopped" }).dataset.andon, "stopped");
  assert.equal(render({ state: "exploded" }).dataset.andon, "attention");
  assert.equal(render({}).querySelector("a"), null, "with no fix to link, it only says what is wrong");
});

test("a rows description list rules each fact off from the next, a term beside its value", async context => {
  const { Description, DescriptionList } = await load(context, "/src/components/ui/description-list.jsx");
  const html = renderToStaticMarkup(React.createElement(DescriptionList, { label: "GitHub settings", layout: "rows" },
    React.createElement(Description, { term: "Handle", hint: "The login" }, "acme-jidoka"),
    React.createElement(Description, { term: "Auto-merge" }, "On")));
  const list = new JSDOM(html).window.document.querySelector("[data-slot=description-list]");
  assert.equal(list.dataset.layout, "rows");
  assert.equal(list.getAttribute("aria-label"), "GitHub settings");
  assert.deepEqual([...list.querySelectorAll("dt")].map(term => term.textContent), ["Handle", "Auto-merge"]);
  for (const item of list.children) assert.match(item.className, /border-t/, "each fact carries its rule; the first drops it");
  assert.match(list.querySelector("dd").textContent, /acme-jidokaThe login/);
});

test("confirm in place offers a way back and the action, and holds both while busy", async context => {
  const { ConfirmInline } = await load(context, "/src/components/ui/confirm-inline.jsx");
  const render = props => new JSDOM(renderToStaticMarkup(React.createElement(ConfirmInline, { label: "Revoke ci-bot?", message: "Its runner stops.", confirmLabel: "Revoke", busyLabel: "Revoking", ...props }))).window.document;
  const idle = render({});
  const group = idle.querySelector("[role=group]");
  assert.equal(group.getAttribute("aria-label"), "Revoke ci-bot?");
  assert.deepEqual([...group.querySelectorAll("button")].map(button => button.textContent), ["Keep", "Revoke"]);
  const busy = render({ busy: true });
  assert.deepEqual([...busy.querySelectorAll("button")].map(button => [button.textContent, button.disabled]), [["Keep", true], ["Revoking", true]]);
  assert.equal(busy.querySelectorAll("button")[1].getAttribute("aria-busy"), "true");
});

test("confirm in place takes the focus to its way back, and Escape takes it unless busy", { timeout: 30000 }, async context => {
  const dom = new JSDOM('<div id="root"></div>');
  const previous = new Map();
  for (const name of ["window", "document", "HTMLElement", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;
  const { ConfirmInline } = await load(context, "/src/components/ui/confirm-inline.jsx");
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
  let cancelled = 0;
  const show = busy => act(async () => root.render(React.createElement(ConfirmInline, { label: "Revoke ci-bot?", confirmLabel: "Revoke", busy, onCancel: () => { cancelled += 1; } })));
  const escape = () => act(async () => document.querySelector("[role=group]").dispatchEvent(new dom.window.KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
  await show(false);
  assert.equal(document.activeElement.textContent, "Keep");
  await escape();
  assert.equal(cancelled, 1);
  await show(true);
  await escape();
  assert.equal(cancelled, 1, "a busy confirm holds until its request ends");
});

test("a banner is a status on its state's tint: an icon, a title, and what to do", async context => {
  const { Banner } = await load(context, "/src/components/ui/banner.jsx");
  const render = props => new JSDOM(renderToStaticMarkup(React.createElement(Banner, { title: "No runner is online", ...props }, React.createElement("p", null, "Start one.")))).window.document.querySelector("[data-slot=banner]");
  const attention = render({});
  assert.equal(attention.getAttribute("role"), "status");
  assert.equal(attention.dataset.andon, "attention");
  assert.match(attention.className, /bg-\(--status-attention-tint\)/);
  assert.match(attention.className, /text-\(--status-attention-fg\)/);
  assert.equal(attention.querySelector("svg").getAttribute("aria-hidden"), "true");
  assert.deepEqual([...attention.querySelectorAll("p")].map(p => p.textContent), ["No runner is online", "Start one."]);
  assert.equal(render({ state: "nonsense" }).dataset.andon, "attention");
  assert.equal(render({ state: "stopped" }).dataset.andon, "stopped");
});

// The gallery is where #17 screenshots the primitives, so a primitive missing
// from it would go unseen.
test("the gallery shows every primitive", async () => {
  const gallery = await readFile(new URL("./gallery.jsx", import.meta.url), "utf8");
  const imported = new Set([...gallery.matchAll(/import \{([^}]+)\} from "@\/components\/ui\//g)].flatMap(m => m[1].split(",").map(name => name.trim())));
  for (const { name, source } of await primitiveSources()) {
    if (name === "brand.jsx") continue; // the mark has its own page, docs/design-system/mark.html
    for (const [, exported] of source.matchAll(/export (?:function|const) (\w+)/g)) {
      if (/Variants$|^controlBase$/.test(exported)) continue;
      assert.ok(imported.has(exported) || gallery.includes(`<${exported}`) || exported === "andon", `${name}: ${exported} is in the gallery`);
    }
  }
});

test("#/gallery shows the primitives without signing in", { timeout: 30000 }, async context => {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/gallery", pretendToBeVisual: true });
  const names = ["window", "document", "navigator", "localStorage", "HTMLElement", "getComputedStyle", "requestAnimationFrame", "cancelAnimationFrame", "fetch", "IS_REACT_ACT_ENVIRONMENT"];
  const previous = new Map(names.map(name => [name, Object.getOwnPropertyDescriptor(globalThis, name)]));
  for (const name of names) if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  const requests = [];
  globalThis.fetch = async url => { requests.push(url); return { ok: false, status: 401, json: async () => ({}) }; };
  const server = await testVite();
  let root;
  context.after(async () => {
    await act(async () => root?.unmount());
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else delete globalThis[name];
    }
  });
  root = (await server.ssrLoadModule("/src/main.jsx")).appRoot;
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;
  for (let i = 0; i < 100 && !document.querySelector("h1"); i++) await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  assert.equal(document.querySelector("h1")?.textContent, "Primitives");
  assert.deepEqual(requests, [], "the gallery asks the API for nothing");
});

// A figure only illustrates. jsdom has no IntersectionObserver, so Hairline
// cannot draw here, which is the case of a browser that can't, or a chunk
// that fails to load: the empty state keeps its words and drops the picture.
test("an empty state whose figure cannot draw keeps its words", { timeout: 30000 }, async context => {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/" });
  const names = ["window", "document", "navigator", "HTMLElement", "IS_REACT_ACT_ENVIRONMENT"];
  const previous = new Map(names.map(name => [name, Object.getOwnPropertyDescriptor(globalThis, name)]));
  for (const name of names) if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;
  const quiet = context.mock.method(console, "error", () => {});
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
  const { EmptyState } = await load(context, "/src/components/ui/empty-state.jsx");
  await act(async () => root.render(React.createElement(EmptyState, { title: "No runners connected", figure: "runners" }, "Start a runner.")));
  const state = document.querySelector('[data-slot="empty-state"]');
  for (let i = 0; i < 100 && state.querySelector('[data-slot="figure"]').childElementCount; i++) await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  assert.equal(state.querySelector('[data-slot="figure"]').childElementCount, 0, "the figure is gone");
  assert.ok(quiet.mock.callCount() > 0, "the figure did fail to draw");
  assert.equal(document.getElementById(state.getAttribute("aria-labelledby")).textContent, "No runners connected");
  assert.match(state.textContent, /Start a runner\./);
});

test("an empty state without a figure draws none", async context => {
  const { EmptyState } = await load(context, "/src/components/ui/empty-state.jsx");
  const html = renderToStaticMarkup(React.createElement(EmptyState, { title: "No jobs yet" }, "Start one."));
  assert.doesNotMatch(html, /data-slot="figure"/);
  assert.match(html, /No jobs yet/);
});

test("a status icon stands alone in its state's solid, and is named only when nothing beside it is", async context => {
  const { StatusIcon } = await load(context, "/src/components/ui/status-icon.jsx");
  const { andonStates } = await load(context, "/src/components/ui/status.js");
  for (const state of andonStates) {
    const html = renderToStaticMarkup(React.createElement(StatusIcon, { state }));
    assert.match(html, new RegExp(`data-andon="${state}"`));
    assert.match(html, new RegExp(`text-\\(--status-${state}\\)`), `${state} draws in its solid`);
    assert.match(html, /aria-hidden="true"/);
  }
  assert.match(renderToStaticMarkup(React.createElement(StatusIcon, { state: "running" })), /motion-safe:animate-spin-running/, "only running turns");
  const named = renderToStaticMarkup(React.createElement(StatusIcon, { state: "stopped", label: "Failed" }));
  assert.match(named, /role="img" aria-label="Failed"/);
  assert.doesNotMatch(named, /aria-hidden/);
  assert.match(renderToStaticMarkup(React.createElement(StatusIcon, { state: "nonsense" })), /data-andon="queued"/);
});

test("an inline description list sets each term over its value", async context => {
  const { Description, DescriptionList } = await load(context, "/src/components/ui/description-list.jsx");
  const h = React.createElement;
  const inline = renderToStaticMarkup(h(DescriptionList, { label: "Job", layout: "inline" }, h(Description, { term: "Repository" }, "acme/api")));
  assert.match(inline, /data-layout="inline"[^>]*class="[^"]*flex flex-wrap/);
  assert.match(inline, /<div class="flex min-w-0 flex-col gap-1"><dt class="text-xs text-text-secondary">Repository<\/dt>/);
  const columns = renderToStaticMarkup(h(DescriptionList, { label: "Runner" }, h(Description, { term: "Name" }, "mac-mini")));
  assert.match(columns, /data-layout="columns"[^>]*class="[^"]*grid/);
  assert.match(columns, /col-span-2 grid grid-cols-subgrid/);
});

test("a disclosure opens from its summary, holds its own state or the caller's, and renders its body only when open", async context => {
  const dom = new JSDOM('<div id="root"></div>');
  const names = ["window", "document", "navigator", "HTMLElement", "IS_REACT_ACT_ENVIRONMENT"];
  const previous = new Map(names.map(name => [name, Object.getOwnPropertyDescriptor(globalThis, name)]));
  for (const name of names) if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;
  const { Disclosure } = await load(context, "/src/components/ui/disclosure.jsx");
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
  const h = React.createElement;
  const click = element => act(async () => element.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true, cancelable: true })));

  await act(async () => root.render(h(Disclosure, { summary: "Prompt" }, h("p", { id: "body" }, "Fix it"))));
  const details = () => document.querySelector("details[data-slot=disclosure]");
  assert.equal(details().open, false);
  assert.equal(document.getElementById("body"), null, "a closed disclosure renders no body");
  await click(document.querySelector("summary"));
  assert.equal(details().open, true);
  assert.equal(document.getElementById("body").textContent, "Fix it");
  await click(document.querySelector("summary"));
  assert.equal(details().open, false);

  const heard = [];
  await act(async () => root.render(h(Disclosure, { summary: "Restore", open: true, onOpenChange: open => heard.push(open) }, h("p", { id: "body" }, "log"))));
  await click(document.querySelector("summary"));
  assert.deepEqual(heard, [false]);
  assert.equal(details().open, true, "a held disclosure waits for its caller");
});

// A figure's plate must be the colour under it. On a surface (an empty state)
// the default plate fits; on the page itself (sign-in) ground="body" swaps it.
test("a figure's plate follows the ground it sits on", async context => {
  const { Figure } = await load(context, "/src/components/ui/figure.jsx");
  const onSurface = renderToStaticMarkup(React.createElement(Figure, { name: "jobs" }));
  assert.match(onSurface, /data-ground="surface"/);
  assert.doesNotMatch(onSurface, /--hairline-plate/);
  const onBody = renderToStaticMarkup(React.createElement(Figure, { name: "sign-in", ground: "body" }));
  assert.match(onBody, /data-ground="body"/);
  assert.match(onBody, /\[--hairline-plate:var\(--color-background-body\)\]/);
});

test("a segmented control is a named group of buttons, one pressed, whose labels never wrap", async context => {
  const { SegmentedControl } = await load(context, "/src/components/ui/segmented-control.jsx");
  const options = [7, 14, 30].map(days => ({ value: days, label: `${days} days` }));
  const document = new JSDOM(renderToStaticMarkup(React.createElement(SegmentedControl, { label: "Time range", options, value: 14, onChange() {} }))).window.document;
  const group = document.querySelector("[data-slot=segmented-control]");
  assert.equal(group.getAttribute("role"), "group");
  assert.equal(group.getAttribute("aria-label"), "Time range");
  const buttons = [...group.querySelectorAll("button")];
  assert.deepEqual(buttons.map(button => [button.textContent, button.getAttribute("aria-pressed"), button.type]), [["7 days", "false", "button"], ["14 days", "true", "button"], ["30 days", "false", "button"]]);
  for (const button of buttons) assert.ok(button.classList.contains("whitespace-nowrap"), "a label never wraps to two lines");
});

test("a segmented control sets an option marked mono in the code face", async context => {
  const { SegmentedControl } = await load(context, "/src/components/ui/segmented-control.jsx");
  const options = [{ value: "", label: "All steps" }, { value: "ship", label: "ship", mono: true }];
  const document = new JSDOM(renderToStaticMarkup(React.createElement(SegmentedControl, { label: "Filter by step", options, value: "", onChange() {} }))).window.document;
  const [all, ship] = document.querySelectorAll("button");
  assert.ok(ship.classList.contains("font-mono"), "a step name is in mono");
  assert.ok(!all.classList.contains("font-mono"), "a plain label is not");
});

test("a figure is its label, its number in tabular figures and its detail, in one framed row", async context => {
  const { Stat, StatGrid } = await load(context, "/src/components/ui/stat.jsx");
  const h = React.createElement;
  const document = new JSDOM(renderToStaticMarkup(h(StatGrid, { label: "Overview" },
    h(Stat, { label: "Jobs", value: "78", detail: "2 active", trend: h("svg") }),
    h(Stat, { label: "Cycle time", value: "41m 0s" })))).window.document;
  const grid = document.querySelector("dl[data-slot=stat-grid]");
  assert.equal(grid.getAttribute("aria-label"), "Overview");
  const [jobs, cycle] = grid.querySelectorAll("[data-slot=stat]");
  assert.deepEqual([...jobs.children].map(child => child.tagName.toLowerCase()), ["dt", "dd", "dd", "dd"]);
  assert.match(jobs.querySelector("dt + dd").className, /tabular-nums/);
  assert.equal(jobs.lastElementChild.getAttribute("aria-hidden"), "true", "a trend line is not read aloud");
  assert.equal(cycle.querySelectorAll("dd").length, 1, "no empty detail");
});

test("a meter clamps its share and keeps its words", async context => {
  const { Meter } = await load(context, "/src/components/ui/meter.jsx");
  const render = value => new JSDOM(renderToStaticMarkup(React.createElement(Meter, { value, label: "84%" }))).window.document.querySelector("[data-slot=meter]");
  const meter = render(0.84);
  assert.equal(meter.textContent, "84%");
  assert.equal(meter.querySelector("[aria-hidden] span").style.width, "84%");
  assert.equal(render(1.7).querySelector("[aria-hidden] span").style.width, "100%");
  assert.equal(render(-1).querySelector("[aria-hidden] span").style.width, "0%");
  assert.doesNotMatch(meter.innerHTML, /--status-/, "a share is ink, not a state");
});

test("a disclosure starts closed unless asked, and a flush table drops its own frame", async context => {
  const { Disclosure } = await load(context, "/src/components/ui/disclosure.jsx");
  const { Table, TableBody, TableRow, TableRowHead } = await load(context, "/src/components/ui/table.jsx");
  const h = React.createElement;
  const closed = new JSDOM(renderToStaticMarkup(h(Disclosure, { title: "Detailed metrics", summary: "Daily numbers" }, "x"))).window.document;
  assert.equal(closed.querySelector("details").hasAttribute("open"), false);
  assert.match(closed.querySelector("summary").textContent, /Detailed metrics.*Daily numbers/);
  const open = new JSDOM(renderToStaticMarkup(h(Disclosure, { title: "Detailed metrics", defaultOpen: true }, "x"))).window.document;
  assert.equal(open.querySelector("details").hasAttribute("open"), true);

  const table = flush => new JSDOM(renderToStaticMarkup(h(Table, { flush, label: "Jobs" }, h(TableBody, null, h(TableRow, null, h(TableRowHead, null, "acme/api")))))).window.document;
  assert.match(table(false).querySelector("[data-slot=table]").className, /border/);
  assert.doesNotMatch(table(true).querySelector("[data-slot=table]").className, /border|rounded-container/);
  assert.equal(table(true).querySelector("th").getAttribute("scope"), "row");
});

test("an avatar is the person's picture, or their initials on the neutral ground, and says nothing to a screen reader", async context => {
  const { Avatar } = await load(context, "/src/components/ui/avatar.jsx");
  const render = props => new JSDOM(renderToStaticMarkup(React.createElement(Avatar, props))).window.document.querySelector("[data-slot=avatar]");
  const picture = render({ src: "https://avatars.example/u/1", name: "Maya Lindqvist" });
  assert.equal(picture.tagName, "IMG");
  assert.equal(picture.getAttribute("alt"), "");
  assert.equal(picture.getAttribute("aria-hidden"), "true");
  const initials = render({ name: "Maya Lindqvist" });
  assert.equal(initials.tagName, "SPAN");
  assert.equal(initials.textContent, "ML");
  assert.equal(initials.getAttribute("aria-hidden"), "true");
  assert.match(initials.className, /bg-background-hover/);
  assert.equal(render({ name: "@jchen" }).textContent, "J");
  assert.equal(render({ name: "Ada King Lovelace" }).textContent, "AK");
  assert.match(render({ name: "Ada", size: "md" }).className, /size-10/);
});

test("a pipeline strip is a labelled region of steps in order; a node is a button only when it opens something", async context => {
  const { PipelineNode, PipelineStrip } = await load(context, "/src/components/ui/pipeline-strip.jsx");
  const h = React.createElement;
  const render = nodes => new JSDOM(renderToStaticMarkup(h(PipelineStrip, { label: "Pipeline for ship" }, ...nodes))).window.document;
  const document = render([
    h(PipelineNode, { key: "a", "data-state": "done", glyph: h("i", null, "1"), name: "checkout", meta: "Shell", label: "Inspect step 1, checkout", popup: "dialog", footer: h("code", null, "git clone") }),
    h(PipelineNode, { key: "b", glyph: h("i", null, "2"), name: "review", meta: "Agent", label: "Inspect step 2, review", popup: "dialog", selected: true }),
    h(PipelineNode, { key: "c", name: "ship", meta: "Pending", dashed: true, disabled: true, edge: "stopped", label: "ship: Pending" }),
  ]);
  const strip = document.querySelector("[data-pipeline]");
  assert.equal(strip.getAttribute("aria-label"), "Pipeline for ship");
  assert.match(strip.className, /overflow-x-auto/, "a wide pipeline scrolls inside itself");
  const items = [...strip.querySelectorAll("ol > li")];
  assert.equal(items.length, 3);
  assert.equal(items[0].dataset.state, "done", "props beyond the node's own go to its list item");
  const [first, second, third] = items.map(item => item.querySelector("[data-pipeline-node]"));
  assert.deepEqual([first, second, third].map(node => node.querySelector("[data-pipeline-name]").textContent), ["checkout", "review", "ship"]);
  assert.deepEqual([first, second, third].map(node => node.querySelector("[data-pipeline-meta]").textContent), ["Shell", "Agent", "Pending"]);
  assert.ok(first.querySelector("code"), "the footer slot holds what the step runs");
  assert.deepEqual([first, second].map(node => [node.getAttribute("aria-haspopup"), node.getAttribute("aria-expanded")]), [["dialog", "false"], ["dialog", "true"]], "a node that opens a dialog says so, and whether it is open");
  assert.match(second.className, /border-accent/, "the selected node takes the ink edge");
  assert.equal(second.dataset.selected, "true");
  assert.equal(third.disabled, true);
  assert.match(third.className, /border-dashed/);
  assert.match(third.className, /border-\(--status-stopped\)/);
  assert.equal(third.hasAttribute("aria-haspopup"), false);
});
