import { readdir, readFile } from "node:fs/promises";
import { expect, test, vi } from "vitest";
import React, { act, forwardRef, type ComponentProps } from "react";
import type { LucideProps } from "lucide-react";
import { JSDOM } from "jsdom";
import { renderToStaticMarkup } from "react-dom/server";
import type { Root } from "react-dom/client";
import type { Field } from "@/components/ui/field";
import type { Notice } from "@/components/ui/notice";
import type { Problem } from "@/components/ui/problem";
import type { ConfirmInline } from "@/components/ui/confirm-inline";
import type { Banner } from "@/components/ui/banner";
import type { Avatar } from "@/components/ui/avatar";
import { srcDir } from "./test-files";
import { query, queryAll } from "./test-dom";

const ui = new URL("./components/ui/", srcDir);

// byId is the element a document gives an id, which may hold characters a selector would need escaped.
function byId(document: Document, id: string | null): HTMLElement {
  const found = id === null ? null : document.getElementById(id);
  if (!found) throw new Error(`nothing has id ${id}`);
  return found;
}

async function primitiveSources() {
  const names = (await readdir(ui)).filter(name => /\.tsx?$/.test(name));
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
  for (const { name, source } of [...await primitiveSources(), { name: "gallery.tsx", source: await readFile(new URL("./gallery.tsx", srcDir), "utf8") }]) {
    const code = source.replace(/\/\/.*$/gm, "").replace(/\/\*[\s\S]*?\*\//g, "");
    for (const [pattern, what] of banned) expect(code, `${name} has ${what}`).not.toMatch(pattern);
  }
});

test("every control a keyboard reaches shows the focus ring", async context => {
  const { focusRing } = await import("@/lib/utils");
  const { Button } = await import("@/components/ui/button");
  const { IconButton } = await import("@/components/ui/icon-button");
  const { Input, Textarea } = await import("@/components/ui/input");
  const { Select } = await import("@/components/ui/select");
  const { Checkbox, Switch } = await import("@/components/ui/checkbox");
  const { Badge, StatusBadge } = await import("@/components/ui/badge");
  const { Tabs, TabsList, TabsTrigger, TabsContent } = await import("@/components/ui/tabs");
  const { CopyButton } = await import("@/components/ui/copy-button");
  const { SegmentedControl } = await import("@/components/ui/segmented-control");
  const { Disclosure } = await import("@/components/ui/disclosure");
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
    const focusable = query("a, button, input, select, textarea, summary, [role=tab]", dom.window.document);
    expect(focusable, `${name} renders a focusable element`).toBeTruthy();
    for (const utility of ring) expect(focusable.classList.contains(utility), `${name} has ${utility}`).toBeTruthy();
    expect(focusable.closest("[data-slot]"), `${name} carries data-slot, so legacy element styles skip it`).toBeTruthy();
  }
});

test("a status badge is an icon and a word for each andon state, never colour alone", async context => {
  const { StatusBadge } = await import("@/components/ui/badge");
  const { andon, andonStates } = await import("@/components/ui/status");
  expect(andonStates).toStrictEqual(["stopped", "attention", "running", "queued", "done", "cancelled"]);
  const icons = new Set();
  for (const state of andonStates) {
    const badge = query("[data-slot=status-badge]", new JSDOM(renderToStaticMarkup(React.createElement(StatusBadge, { state }))).window.document);
    expect(badge.dataset.andon).toBe(state);
    expect(badge.textContent).toBe(andon[state].label);
    expect(badge.className).toMatch(new RegExp(`--status-${state}-tint`));
    const icon = query("svg", badge);
    expect(icon.getAttribute("aria-hidden")).toBe("true");
    icons.add((icon.getAttribute("class") ?? "").split(" ")[1]);
    expect((icon.getAttribute("class") ?? "").includes("animate-spin-running"), `only running spins (${state})`).toBe(state === "running");
  }
  expect(icons.size, "each state has its own icon").toBe(andonStates.length);

  const merged = new JSDOM(renderToStaticMarkup(React.createElement(StatusBadge, { state: "done", icon: forwardRef<SVGSVGElement, LucideProps>(() => React.createElement("svg", { "data-icon": "merge" })) }, "Merged"))).window.document;
  expect(query("[data-andon=done]", merged).textContent).toBe("Merged");
  expect(merged.querySelector("[data-icon=merge]"), "an icon replaces the state's own").toBeTruthy();
});

test("a segmented control presses one option, counts each, and hands back the one chosen", async context => {
  const { SegmentedControl } = await import("@/components/ui/segmented-control");
  const { Toolbar } = await import("@/components/ui/toolbar");
  const chosen: (string | number)[] = [];
  const options = [{ value: "", label: "All" }, { value: "failed", label: "Failed", count: 2 }, { value: "running", label: "Running", count: 0 }];
  const dom = new JSDOM('<div id="root"></div>');
  const markup = renderToStaticMarkup(React.createElement(Toolbar, { label: "Filter jobs" }, React.createElement(SegmentedControl, { label: "Show jobs that are", options, value: "failed", onChange: value => chosen.push(value) })));
  query("#root", dom.window.document).innerHTML = markup;
  const document = dom.window.document;
  expect(query('[data-slot="toolbar"]', document).getAttribute("role")).toBe("group");
  expect(query('[data-slot="toolbar"]', document).getAttribute("aria-label")).toBe("Filter jobs");
  const group = query('[data-slot="segmented-control"]', document);
  expect(group.getAttribute("role")).toBe("group");
  expect(group.getAttribute("aria-label")).toBe("Show jobs that are");
  const buttons = queryAll<HTMLButtonElement>("button", group);
  expect(buttons.map(button => [button.dataset.value, button.getAttribute("aria-pressed"), button.type])).toStrictEqual([["", "false", "button"], ["failed", "true", "button"], ["running", "false", "button"]]);
  expect(buttons.map(button => button.querySelector('[data-slot="segmented-count"]')?.textContent ?? null), "a count of 0 still shows").toStrictEqual([null, "2", "0"]);
  expect(buttons[1].className, "the pressed option changes weight, not only colour").toMatch(/aria-pressed:font-medium/);

  const { createRoot } = await import("react-dom/client");
  const live = new JSDOM('<div id="root"></div>');
  const saved: [string, PropertyDescriptor | undefined][] = ["window", "document", "IS_REACT_ACT_ENVIRONMENT"].map(name => [name, Object.getOwnPropertyDescriptor(globalThis, name)]);
  for (const [name, value] of Object.entries({ window: live.window, document: live.window.document, IS_REACT_ACT_ENVIRONMENT: true })) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value });
  context.onTestFinished(() => { for (const [name, descriptor] of saved) descriptor ? Object.defineProperty(globalThis, name, descriptor) : Reflect.deleteProperty(globalThis, name); });
  const root = createRoot(query("#root", live.window.document));
  await act(async () => root.render(React.createElement(SegmentedControl, { label: "Show jobs that are", options, value: "", onChange: value => chosen.push(value) })));
  await act(async () => query('[data-value="running"]', live.window.document).click());
  expect(chosen).toStrictEqual(["running"]);
  await act(async () => root.unmount());
});

test("a field labels its control and announces its hint or error", async context => {
  const { Field } = await import("@/components/ui/field");
  const { Input } = await import("@/components/ui/input");
  const Control = (props: ComponentProps<typeof Field>["children"]["props"]) => React.createElement(Input, props);
  const render = (props: Partial<Omit<ComponentProps<typeof Field>, "label" | "children">> & { id?: string }) => new JSDOM(renderToStaticMarkup(React.createElement(Field, { label: "Branch", ...props, children: React.createElement(Control, { id: props.id }) }))).window.document;

  const hinted = render({ hint: "Jobs push here", id: "branch" });
  const input = query<HTMLInputElement>("input", hinted);
  expect(input.id, "a control keeps its own id").toBe("branch");
  expect(query<HTMLLabelElement>("label", hinted).htmlFor).toBe("branch");
  expect(byId(hinted, input.getAttribute("aria-describedby")).textContent).toBe("Jobs push here");
  expect(input.hasAttribute("aria-invalid")).toBe(false);

  const failed = render({ hint: "Jobs push here", error: "A branch name can’t contain spaces" });
  const bad = query<HTMLInputElement>("input", failed);
  expect(bad.id, "a control without an id gets one").toBeTruthy();
  expect(query<HTMLLabelElement>("label", failed).htmlFor).toBe(bad.id);
  expect(bad.getAttribute("aria-invalid")).toBe("true");
  const note = byId(failed, bad.getAttribute("aria-describedby"));
  expect(note.textContent, "the error replaces the hint").toBe("A branch name can’t contain spaces");
  expect(note.getAttribute("role")).toBe("alert");

  expect(query("input", render({})).hasAttribute("aria-describedby")).toBe(false);

  const acted = render({ id: "branch", action: React.createElement("button", null, "Reset") });
  expect(query("label", acted).nextElementSibling?.textContent, "an action sits at the far end of the label's line").toBe("Reset");
  expect(query("label", acted).parentElement?.className, "and holds the line's height").toMatch(/min-h-/);
  expect(query("label", render({ id: "branch" })).parentElement?.className).not.toMatch(/min-h-/);
  expect(query("label", render({ id: "branch", action: null })).parentElement?.className, "an empty action holds it too, so showing the action moves nothing").toMatch(/min-h-/);

  const described = new JSDOM(renderToStaticMarkup(React.createElement(Field, { label: "Pipeline", hint: "Runs in order", children: React.createElement(Control, { id: "pipeline", "aria-describedby": "pipeline-about" }) }))).window.document;
  expect(query("input", described).getAttribute("aria-describedby"), "the control's own description stays, and the note joins it").toBe("pipeline-about pipeline-note");
});

test("a notice says what is so in a state's colours and icon, politely", async context => {
  const { Notice } = await import("@/components/ui/notice");
  const render = (props: ComponentProps<typeof Notice>) => new JSDOM(renderToStaticMarkup(React.createElement(Notice, props, "No runner is online"))).window.document;
  const queued = query("[data-slot=notice]", render({}));
  expect(queued.getAttribute("role")).toBe("status");
  expect(queued.dataset.andon, "a notice is about waiting unless told otherwise").toBe("queued");
  expect(query("svg", queued).getAttribute("aria-hidden")).toBe("true");
  expect(queued.textContent).toMatch(/No runner is online/);
  expect(query("[data-slot=notice]", render({ state: "attention" })).dataset.andon).toBe("attention");
});

test("a problem says what is wrong in a state's colours and icon, then links its fix", async context => {
  const { Problem } = await import("@/components/ui/problem");
  const render = (props: ComponentProps<typeof Problem>, text = "main has no branch protection.") => query("[data-slot=problem]", new JSDOM(renderToStaticMarkup(React.createElement(Problem, props, text))).window.document);
  const warning = render({ href: "https://example.com/protect", fix: "Protect the branch" });
  expect(warning.dataset.andon, "a problem needs someone unless told otherwise").toBe("attention");
  expect(query("svg", warning).getAttribute("aria-hidden")).toBe("true");
  const link = query("a[data-slot=text-link]", warning);
  expect(link.getAttribute("href")).toBe("https://example.com/protect");
  expect(link.getAttribute("target"), "a guide outside Jidoka opens in a new tab").toBe("_blank");
  expect(warning.textContent).toMatch(/^main has no branch protection\. Protect the branch \(opens in a new tab\)$/);
  expect(query("a", render({ state: "stopped", href: "#/settings/projects" })).getAttribute("target"), "a page inside Jidoka opens in place").toBe(null);
  expect(render({ state: "stopped" }).dataset.andon).toBe("stopped");
  expect(render({}).querySelector("a"), "with no fix to link, it only says what is wrong").toBe(null);
});

test("a rows description list rules each fact off from the next, a term beside its value", async context => {
  const { Description, DescriptionList } = await import("@/components/ui/description-list");
  const html = renderToStaticMarkup(React.createElement(DescriptionList, { label: "GitHub settings", layout: "rows" },
    React.createElement(Description, { term: "Handle", hint: "The login" }, "acme-jidoka"),
    React.createElement(Description, { term: "Auto-merge" }, "On")));
  const list = query("[data-slot=description-list]", new JSDOM(html).window.document);
  expect(list.dataset.layout).toBe("rows");
  expect(list.getAttribute("aria-label")).toBe("GitHub settings");
  expect(queryAll("dt", list).map(term => term.textContent)).toStrictEqual(["Handle", "Auto-merge"]);
  for (const item of list.children) expect(item.className, "each fact carries its rule; the first drops it").toMatch(/border-t/);
  expect(query("dd", list).textContent).toMatch(/acme-jidokaThe login/);
});

test("confirm in place offers a way back and the action, and holds both while busy", async context => {
  const { ConfirmInline } = await import("@/components/ui/confirm-inline");
  const render = (props: Partial<ComponentProps<typeof ConfirmInline>>) => new JSDOM(renderToStaticMarkup(React.createElement(ConfirmInline, { label: "Revoke ci-bot?", message: "Its runner stops.", confirmLabel: "Revoke", busyLabel: "Revoking", onConfirm() {}, onCancel() {}, ...props }))).window.document;
  const idle = render({});
  const group = query("[role=group]", idle);
  expect(group.getAttribute("aria-label")).toBe("Revoke ci-bot?");
  expect(queryAll("button", group).map(button => button.textContent)).toStrictEqual(["Keep", "Revoke"]);
  const busy = render({ busy: true });
  expect(queryAll<HTMLButtonElement>("button", busy).map(button => [button.textContent, button.disabled])).toStrictEqual([["Keep", true], ["Revoking", true]]);
  expect(busy.querySelectorAll("button")[1].getAttribute("aria-busy")).toBe("true");
});

test("confirm in place takes the focus to its way back, and Escape takes it unless busy", { timeout: 30000 }, async context => {
  const dom = new JSDOM('<div id="root"></div>');
  const previous = new Map<string, PropertyDescriptor | undefined>();
  for (const name of ["window", "document", "HTMLElement", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }
  Reflect.set(globalThis, "IS_REACT_ACT_ENVIRONMENT", true);
  const { ConfirmInline } = await import("@/components/ui/confirm-inline");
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
  let cancelled = 0;
  const show = (busy: boolean) => act(async () => root.render(React.createElement(ConfirmInline, { label: "Revoke ci-bot?", message: "Its runner stops.", confirmLabel: "Revoke", busy, onConfirm() {}, onCancel: () => { cancelled += 1; } })));
  const escape = () => act(async () => query("[role=group]", document).dispatchEvent(new dom.window.KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
  await show(false);
  expect(document.activeElement?.textContent).toBe("Keep");
  await escape();
  expect(cancelled).toBe(1);
  await show(true);
  await escape();
  expect(cancelled, "a busy confirm holds until its request ends").toBe(1);
});

test("a banner is a status on its state's tint: an icon, a title, and what to do", async context => {
  const { Banner } = await import("@/components/ui/banner");
  const render = (props: Partial<ComponentProps<typeof Banner>>) => query("[data-slot=banner]", new JSDOM(renderToStaticMarkup(React.createElement(Banner, { title: "No runner is online", ...props }, React.createElement("p", null, "Start one.")))).window.document);
  const attention = render({});
  expect(attention.getAttribute("role")).toBe("status");
  expect(attention.dataset.andon).toBe("attention");
  expect(attention.className).toMatch(/bg-\(--status-attention-tint\)/);
  expect(attention.className).toMatch(/text-\(--status-attention-fg\)/);
  expect(query("svg", attention).getAttribute("aria-hidden")).toBe("true");
  expect(queryAll("p", attention).map(p => p.textContent)).toStrictEqual(["No runner is online", "Start one."]);
  expect(render({ state: "stopped" }).dataset.andon).toBe("stopped");
});

// The gallery is where #17 screenshots the primitives, so a primitive missing
// from it would go unseen.
test("the gallery shows every primitive", async () => {
  const gallery = await readFile(new URL("./gallery.tsx", srcDir), "utf8");
  const imported = new Set([...gallery.matchAll(/import \{([^}]+)\} from "@\/components\/ui\//g)].flatMap(m => m[1].split(",").map(name => name.trim())));
  for (const { name, source } of await primitiveSources()) {
    if (name === "brand.tsx") continue; // the mark has its own page, docs/design-system/mark.html
    for (const [, exported] of source.matchAll(/export (?:function|const) (\w+)/g)) {
      if (/Variants$|^controlBase$/.test(exported)) continue;
      expect(imported.has(exported) || gallery.includes(`<${exported}`) || exported === "andon", `${name}: ${exported} is in the gallery`).toBeTruthy();
    }
  }
});

test("#/gallery shows the primitives without signing in", { timeout: 30000 }, async context => {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/gallery", pretendToBeVisual: true });
  const names = ["window", "document", "navigator", "localStorage", "HTMLElement", "getComputedStyle", "requestAnimationFrame", "cancelAnimationFrame", "fetch", "IS_REACT_ACT_ENVIRONMENT"];
  const previous = new Map(names.map(name => [name, Object.getOwnPropertyDescriptor(globalThis, name)]));
  for (const name of names) if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  const requests: Parameters<typeof fetch>[0][] = [];
  globalThis.fetch = async url => { requests.push(url); return Response.json({}, { status: 401 }); };
  let root: Root | undefined;
  context.onTestFinished(async () => {
    await act(async () => root?.unmount());
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else Reflect.deleteProperty(globalThis, name);
    }
  });
  root = (await (await import("@/main"))).appRoot;
  Reflect.set(globalThis, "IS_REACT_ACT_ENVIRONMENT", true);
  for (let i = 0; i < 100 && !document.querySelector("h1"); i++) await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  expect(document.querySelector("h1")?.textContent).toBe("Primitives");
  expect(requests, "the gallery asks the API for nothing").toStrictEqual([]);
});

// A figure only illustrates. jsdom has no IntersectionObserver, so Hairline
// cannot draw here, which is the case of a browser that can't, or a chunk
// that fails to load: the empty state keeps its words and drops the picture.
test("an empty state whose figure cannot draw keeps its words", { timeout: 30000 }, async context => {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/" });
  const names = ["window", "document", "navigator", "HTMLElement", "IS_REACT_ACT_ENVIRONMENT"];
  const previous = new Map(names.map(name => [name, Object.getOwnPropertyDescriptor(globalThis, name)]));
  for (const name of names) if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  Reflect.set(globalThis, "IS_REACT_ACT_ENVIRONMENT", true);
  const quiet = vi.spyOn(console, "error").mockImplementation(() => {});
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
  const { EmptyState } = await import("@/components/ui/empty-state");
  await act(async () => root.render(React.createElement(EmptyState, { title: "No runners connected", figure: "runners" }, "Start a runner.")));
  const state = query('[data-slot="empty-state"]');
  for (let i = 0; i < 100 && query('[data-slot="figure"]', state).childElementCount; i++) await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  expect(query('[data-slot="figure"]', state).childElementCount, "the figure is gone").toBe(0);
  expect(quiet.mock.calls.length > 0, "the figure did fail to draw").toBeTruthy();
  expect(byId(document, state.getAttribute("aria-labelledby")).textContent).toBe("No runners connected");
  expect(state.textContent).toMatch(/Start a runner\./);
});

test("an empty state without a figure draws none", async context => {
  const { EmptyState } = await import("@/components/ui/empty-state");
  const html = renderToStaticMarkup(React.createElement(EmptyState, { title: "No jobs yet" }, "Start one."));
  expect(html).not.toMatch(/data-slot="figure"/);
  expect(html).toMatch(/No jobs yet/);
});

test("a status icon stands alone in its state's solid, and is named only when nothing beside it is", async context => {
  const { StatusIcon } = await import("@/components/ui/status-icon");
  const { andonStates } = await import("@/components/ui/status");
  for (const state of andonStates) {
    const html = renderToStaticMarkup(React.createElement(StatusIcon, { state }));
    expect(html).toMatch(new RegExp(`data-andon="${state}"`));
    expect(html, `${state} draws in its solid`).toMatch(new RegExp(`text-\\(--status-${state}\\)`));
    expect(html).toMatch(/aria-hidden="true"/);
  }
  expect(renderToStaticMarkup(React.createElement(StatusIcon, { state: "running" })), "only running turns").toMatch(/motion-safe:animate-spin-running/);
  const named = renderToStaticMarkup(React.createElement(StatusIcon, { state: "stopped", label: "Failed" }));
  expect(named).toMatch(/role="img" aria-label="Failed"/);
  expect(named).not.toMatch(/aria-hidden/);
});

test("an inline description list sets each term over its value", async context => {
  const { Description, DescriptionList } = await import("@/components/ui/description-list");
  const h = React.createElement;
  const inline = renderToStaticMarkup(h(DescriptionList, { label: "Job", layout: "inline" }, h(Description, { term: "Repository" }, "acme/api")));
  expect(inline).toMatch(/data-layout="inline"[^>]*class="[^"]*flex flex-wrap/);
  expect(inline).toMatch(/<div class="flex min-w-0 flex-col gap-1"><dt class="text-xs text-text-secondary">Repository<\/dt>/);
  const columns = renderToStaticMarkup(h(DescriptionList, { label: "Runner" }, h(Description, { term: "Name" }, "mac-mini")));
  expect(columns).toMatch(/data-layout="columns"[^>]*class="[^"]*grid/);
  expect(columns).toMatch(/col-span-2 grid grid-cols-subgrid/);
});

test("a disclosure opens from its summary, holds its own state or the caller's, and renders its body only when open", async context => {
  const dom = new JSDOM('<div id="root"></div>');
  const names = ["window", "document", "navigator", "HTMLElement", "IS_REACT_ACT_ENVIRONMENT"];
  const previous = new Map(names.map(name => [name, Object.getOwnPropertyDescriptor(globalThis, name)]));
  for (const name of names) if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  Reflect.set(globalThis, "IS_REACT_ACT_ENVIRONMENT", true);
  const { Disclosure } = await import("@/components/ui/disclosure");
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
  const h = React.createElement;
  const click = (element: Element) => act(async () => element.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true, cancelable: true })));

  await act(async () => root.render(h(Disclosure, { summary: "Prompt" }, h("p", { id: "body" }, "Fix it"))));
  const details = () => query<HTMLDetailsElement>("details[data-slot=disclosure]");
  expect(details().open).toBe(false);
  expect(document.getElementById("body"), "a closed disclosure renders no body").toBe(null);
  await click(query("summary"));
  expect(details().open).toBe(true);
  expect(byId(document, "body").textContent).toBe("Fix it");
  await click(query("summary"));
  expect(details().open).toBe(false);

  const heard: boolean[] = [];
  await act(async () => root.render(h(Disclosure, { summary: "Restore", open: true, onOpenChange: open => heard.push(open) }, h("p", { id: "body" }, "log"))));
  await click(query("summary"));
  expect(heard).toStrictEqual([false]);
  expect(details().open, "a held disclosure waits for its caller").toBe(true);
});

// A figure's plate must be the colour under it. On a surface (an empty state)
// the default plate fits; on the page itself (sign-in) ground="body" swaps it.
test("a figure's plate follows the ground it sits on", async context => {
  const { Figure } = await import("@/components/ui/figure");
  const onSurface = renderToStaticMarkup(React.createElement(Figure, { name: "jobs" }));
  expect(onSurface).toMatch(/data-ground="surface"/);
  expect(onSurface).not.toMatch(/--hairline-plate/);
  const onBody = renderToStaticMarkup(React.createElement(Figure, { name: "sign-in", ground: "body" }));
  expect(onBody).toMatch(/data-ground="body"/);
  expect(onBody).toMatch(/\[--hairline-plate:var\(--color-background-body\)\]/);
});

test("a segmented control is a named group of buttons, one pressed, whose labels never wrap", async context => {
  const { SegmentedControl } = await import("@/components/ui/segmented-control");
  const options = [7, 14, 30].map(days => ({ value: days, label: `${days} days` }));
  const document = new JSDOM(renderToStaticMarkup(React.createElement(SegmentedControl, { label: "Time range", options, value: 14, onChange() {} }))).window.document;
  const group = query("[data-slot=segmented-control]", document);
  expect(group.getAttribute("role")).toBe("group");
  expect(group.getAttribute("aria-label")).toBe("Time range");
  const buttons = queryAll<HTMLButtonElement>("button", group);
  expect(buttons.map(button => [button.textContent, button.getAttribute("aria-pressed"), button.type])).toStrictEqual([["7 days", "false", "button"], ["14 days", "true", "button"], ["30 days", "false", "button"]]);
  for (const button of buttons) expect(button.classList.contains("whitespace-nowrap"), "a label never wraps to two lines").toBeTruthy();
});

test("a segmented control sets an option marked mono in the code face", async context => {
  const { SegmentedControl } = await import("@/components/ui/segmented-control");
  const options = [{ value: "", label: "All steps" }, { value: "ship", label: "ship", mono: true }];
  const document = new JSDOM(renderToStaticMarkup(React.createElement(SegmentedControl, { label: "Filter by step", options, value: "", onChange() {} }))).window.document;
  const [all, ship] = document.querySelectorAll("button");
  expect(ship.classList.contains("font-mono"), "a step name is in mono").toBeTruthy();
  expect(!all.classList.contains("font-mono"), "a plain label is not").toBeTruthy();
});

test("a figure is its label, its number in tabular figures and its detail, in one framed row", async context => {
  const { Stat, StatGrid } = await import("@/components/ui/stat");
  const h = React.createElement;
  const document = new JSDOM(renderToStaticMarkup(h(StatGrid, { label: "Overview" },
    h(Stat, { label: "Jobs", value: "78", detail: "2 active", trend: h("svg") }),
    h(Stat, { label: "Cycle time", value: "41m 0s" })))).window.document;
  const grid = query("dl[data-slot=stat-grid]", document);
  expect(grid.getAttribute("aria-label")).toBe("Overview");
  const [jobs, cycle] = queryAll("[data-slot=stat]", grid);
  expect([...jobs.children].map(child => child.tagName.toLowerCase())).toStrictEqual(["dt", "dd", "dd", "dd"]);
  expect(query("dt + dd", jobs).className).toMatch(/tabular-nums/);
  expect(jobs.lastElementChild?.getAttribute("aria-hidden"), "a trend line is not read aloud").toBe("true");
  expect(cycle.querySelectorAll("dd").length, "no empty detail").toBe(1);
});

test("a meter clamps its share and keeps its words", async context => {
  const { Meter } = await import("@/components/ui/meter");
  const render = (value: number) => query("[data-slot=meter]", new JSDOM(renderToStaticMarkup(React.createElement(Meter, { value, label: "84%" }))).window.document);
  const meter = render(0.84);
  expect(meter.textContent).toBe("84%");
  expect(query("[aria-hidden] span", meter).style.width).toBe("84%");
  expect(query("[aria-hidden] span", render(1.7)).style.width).toBe("100%");
  expect(query("[aria-hidden] span", render(-1)).style.width).toBe("0%");
  expect(meter.innerHTML, "a share is ink, not a state").not.toMatch(/--status-/);
});

test("a disclosure starts closed unless asked, and a flush table drops its own frame", async context => {
  const { Disclosure } = await import("@/components/ui/disclosure");
  const { Table, TableBody, TableRow, TableRowHead } = await import("@/components/ui/table");
  const h = React.createElement;
  const closed = new JSDOM(renderToStaticMarkup(h(Disclosure, { title: "Detailed metrics", summary: "Daily numbers" }, "x"))).window.document;
  expect(query("details", closed).hasAttribute("open")).toBe(false);
  expect(query("summary", closed).textContent).toMatch(/Detailed metrics.*Daily numbers/);
  const open = new JSDOM(renderToStaticMarkup(h(Disclosure, { title: "Detailed metrics", defaultOpen: true }, "x"))).window.document;
  expect(query("details", open).hasAttribute("open")).toBe(true);

  const table = (flush: boolean) => new JSDOM(renderToStaticMarkup(h(Table, { flush, label: "Jobs" }, h(TableBody, null, h(TableRow, null, h(TableRowHead, null, "acme/api")))))).window.document;
  expect(query("[data-slot=table]", table(false)).className).toMatch(/border/);
  expect(query("[data-slot=table]", table(true)).className).not.toMatch(/border|rounded-container/);
  expect(query("th", table(true)).getAttribute("scope")).toBe("row");
});

test("an avatar is the person's picture, or their initials on the neutral ground, and says nothing to a screen reader", async context => {
  const { Avatar } = await import("@/components/ui/avatar");
  const render = (props: ComponentProps<typeof Avatar>) => query("[data-slot=avatar]", new JSDOM(renderToStaticMarkup(React.createElement(Avatar, props))).window.document);
  const picture = render({ src: "https://avatars.example/u/1", name: "Maya Lindqvist" });
  expect(picture.tagName).toBe("IMG");
  expect(picture.getAttribute("alt")).toBe("");
  expect(picture.getAttribute("aria-hidden")).toBe("true");
  const initials = render({ name: "Maya Lindqvist" });
  expect(initials.tagName).toBe("SPAN");
  expect(initials.textContent).toBe("ML");
  expect(initials.getAttribute("aria-hidden")).toBe("true");
  expect(initials.className).toMatch(/bg-background-hover/);
  expect(render({ name: "@jchen" }).textContent).toBe("J");
  expect(render({ name: "Ada King Lovelace" }).textContent).toBe("AK");
  expect(render({ name: "Ada", size: "md" }).className).toMatch(/size-10/);
});

test("a pipeline strip is a labelled region of steps in order; a node is a button only when it opens something", async context => {
  const { PipelineNode, PipelineStrip } = await import("@/components/ui/pipeline-strip");
  const h = React.createElement;
  const render = (nodes: React.ReactElement[]) => new JSDOM(renderToStaticMarkup(h(PipelineStrip, { label: "Pipeline for ship" }, ...nodes))).window.document;
  const done = { "data-state": "done" };
  const document = render([
    h(PipelineNode, { key: "a", ...done, glyph: h("i", null, "1"), name: "checkout", meta: "Shell", label: "Inspect step 1, checkout", popup: "dialog", footer: h("code", null, "git clone") }),
    h(PipelineNode, { key: "b", glyph: h("i", null, "2"), name: "review", meta: "Agent", label: "Inspect step 2, review", popup: "dialog", selected: true }),
    h(PipelineNode, { key: "c", glyph: null, name: "ship", meta: "Pending", dashed: true, disabled: true, edge: "stopped", label: "ship: Pending" }),
  ]);
  const strip = query("[data-pipeline]", document);
  expect(strip.getAttribute("aria-label")).toBe("Pipeline for ship");
  expect(strip.className, "a wide pipeline scrolls inside itself").toMatch(/overflow-x-auto/);
  const items = queryAll("ol > li", strip);
  expect(items.length).toBe(3);
  expect(items[0].dataset.state, "props beyond the node's own go to its list item").toBe("done");
  const [first, second, third] = items.map(item => query<HTMLButtonElement>("[data-pipeline-node]", item));
  expect([first, second, third].map(node => query("[data-pipeline-name]", node).textContent)).toStrictEqual(["checkout", "review", "ship"]);
  expect([first, second, third].map(node => query("[data-pipeline-meta]", node).textContent)).toStrictEqual(["Shell", "Agent", "Pending"]);
  expect(first.querySelector("code"), "the footer slot holds what the step runs").toBeTruthy();
  expect([first, second].map(node => [node.getAttribute("aria-haspopup"), node.getAttribute("aria-expanded")]), "a node that opens a dialog says so, and whether it is open").toStrictEqual([["dialog", "false"], ["dialog", "true"]]);
  expect(second.className, "the selected node takes the ink edge").toMatch(/border-accent/);
  expect(second.dataset.selected).toBe("true");
  expect(third.disabled).toBe(true);
  expect(third.className).toMatch(/border-dashed/);
  expect(third.className).toMatch(/border-\(--status-stopped\)/);
  expect(third.hasAttribute("aria-haspopup")).toBe(false);
});
