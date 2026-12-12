import { basename } from "node:path";
import { expect, test, vi } from "vitest";
import React, { act, forwardRef, type ComponentProps } from "react";
import type { LucideProps } from "lucide-react";
import { renderToStaticMarkup } from "react-dom/server";
import gallery from "./gallery.tsx?raw";
import { Avatar } from "@/components/ui/avatar";
import { Badge, StatusBadge } from "@/components/ui/badge";
import { Banner } from "@/components/ui/banner";
import { Button } from "@/components/ui/button";
import { Checkbox, Switch } from "@/components/ui/checkbox";
import { ConfirmInline } from "@/components/ui/confirm-inline";
import { CopyButton } from "@/components/ui/copy-button";
import { Description, DescriptionList } from "@/components/ui/description-list";
import { Disclosure } from "@/components/ui/disclosure";
import { EmptyState } from "@/components/ui/empty-state";
import { Field } from "@/components/ui/field";
import { Figure } from "@/components/ui/figure";
import { IconButton } from "@/components/ui/icon-button";
import { Input, Textarea } from "@/components/ui/input";
import { Meter } from "@/components/ui/meter";
import { Notice } from "@/components/ui/notice";
import { PipelineNode, PipelineStrip } from "@/components/ui/pipeline-strip";
import { Problem } from "@/components/ui/problem";
import { SegmentedControl } from "@/components/ui/segmented-control";
import { Select } from "@/components/ui/select";
import { Stat, StatGrid } from "@/components/ui/stat";
import { StatusIcon } from "@/components/ui/status-icon";
import { andon, andonStates } from "@/components/ui/status";
import { StepLamp, UnlitLamp } from "@/components/ui/step-lamp";
import { Table, TableBody, TableRow, TableRowHead } from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Toolbar } from "@/components/ui/toolbar";
import { focusRing } from "@/lib/utils";
import { active, click, drawFigures, eventually, found, markup, openApp, press, query, queryAll, render, unmount } from "./test-dom";
import { scanned } from "./test-files";

// Only .ts and .tsx files are primitives, and nothing else is in the folder.
const primitiveSources = () => scanned(import.meta.glob<string>("./components/ui/*.{ts,tsx}", { query: "?raw", import: "default", eager: true }), "./components/ui/", "./components/ui/button.tsx", "./components/ui/status.ts")
  .map(([path, source]) => ({ name: basename(path), source }));

// An id React makes (":r1:") is no selector, so the element is found by comparing ids.
const withId = (scope: ParentNode, id: string | null) => found(queryAll("[id]", scope).find(element => element.id === id), `element with id ${id}`);

// The token layer is styles.css. A primitive that writes its own colour or
// length has stepped outside it.
test("primitives use tokens: no colour literal, no px or rem, nothing off the 4px grid", () => {
  const banned = [
    [/#[0-9a-f]{3,8}\b/i, "a hex colour"],
    [/\b(?:rgba?|hsla?|oklch|oklab|lab|lch|color-mix)\(/, "a colour function"],
    [/\d(?:px|rem)\b/, "a px or rem length"],
    [/[\w:]-\d+\.5\b/, "a half step off the 4px grid"],
  ];
  for (const { name, source } of [...primitiveSources(), { name: "gallery.tsx", source: gallery }]) {
    const code = source.replace(/\/\/.*$/gm, "").replace(/\/\*[\s\S]*?\*\//g, "");
    for (const [pattern, what] of banned) expect(code, `${name} has ${what}`).not.toMatch(pattern);
  }
});

test("every control a keyboard reaches shows the focus ring", () => {
  const h = React.createElement;
  const controls = {
    button: h(Button, null, "Start job"),
    "icon-button": h(IconButton, { label: "Retry step" }, "x"),
    "copy-button": h(CopyButton, { value: "j_1" }),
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
    const focusable = query("a, button, input, select, textarea, summary, [role=tab]", markup(element));
    expect(focusable, `${name} renders a focusable element`).toBeTruthy();
    for (const utility of ring) expect(focusable.classList.contains(utility), `${name} has ${utility}`).toBeTruthy();
    expect(focusable.closest("[data-slot]"), `${name} carries data-slot, so legacy element styles skip it`).toBeTruthy();
  }
});

test("a status badge is an icon and a word for each andon state, never colour alone", () => {
  expect(andonStates).toStrictEqual(["stopped", "attention", "running", "queued", "done", "cancelled"]);
  const icons = new Set();
  for (const state of andonStates) {
    const badge = query("[data-slot=status-badge]", markup(React.createElement(StatusBadge, { state })));
    expect(badge.dataset.andon).toBe(state);
    expect(badge.textContent).toBe(andon[state].label);
    expect(badge.className).toMatch(new RegExp(`--status-${state}-tint`));
    const icon = query("svg", badge);
    expect(icon.getAttribute("aria-hidden")).toBe("true");
    icons.add((icon.getAttribute("class") ?? "").split(" ")[1]);
    expect((icon.getAttribute("class") ?? "").includes("animate-spin-running"), `only running spins (${state})`).toBe(state === "running");
  }
  expect(icons.size, "each state has its own icon").toBe(andonStates.length);

  const merged = markup(React.createElement(StatusBadge, { state: "done", icon: forwardRef<SVGSVGElement, LucideProps>(() => React.createElement("svg", { "data-icon": "merge" })) }, "Merged"));
  expect(query("[data-andon=done]", merged).textContent).toBe("Merged");
  expect(merged.querySelector("[data-icon=merge]"), "an icon replaces the state's own").toBeTruthy();
});

test("a segmented control presses one option, counts each, and hands back the one chosen", async () => {
  const chosen: (string | number)[] = [];
  const options = [{ value: "", label: "All" }, { value: "failed", label: "Failed", count: 2 }, { value: "running", label: "Running", count: 0 }];
  const toolbar = markup(React.createElement(Toolbar, { label: "Filter jobs" }, React.createElement(SegmentedControl, { label: "Show jobs that are", options, value: "failed", onChange: value => chosen.push(value) })));
  expect(query('[data-slot="toolbar"]', toolbar).getAttribute("role")).toBe("group");
  expect(query('[data-slot="toolbar"]', toolbar).getAttribute("aria-label")).toBe("Filter jobs");
  const group = query('[data-slot="segmented-control"]', toolbar);
  expect(group.getAttribute("role")).toBe("group");
  expect(group.getAttribute("aria-label")).toBe("Show jobs that are");
  const buttons = queryAll<HTMLButtonElement>("button", group);
  expect(buttons.map(button => [button.dataset.value, button.getAttribute("aria-pressed"), button.type])).toStrictEqual([["", "false", "button"], ["failed", "true", "button"], ["running", "false", "button"]]);
  expect(buttons.map(button => button.querySelector('[data-slot="segmented-count"]')?.textContent ?? null), "a count of 0 still shows").toStrictEqual([null, "2", "0"]);
  expect(buttons[1].className, "the pressed option changes weight, not only colour").toMatch(/aria-pressed:font-medium/);

  await render(React.createElement(SegmentedControl, { label: "Show jobs that are", options, value: "", onChange: value => chosen.push(value) }));
  await click(query('[data-value="running"]'));
  expect(chosen).toStrictEqual(["running"]);
});

test("a field labels its control and announces its hint or error", () => {
  const Control = (props: ComponentProps<typeof Field>["children"]["props"]) => React.createElement(Input, props);
  const field = (props: Partial<Omit<ComponentProps<typeof Field>, "label" | "children">> & { id?: string }) => markup(React.createElement(Field, { label: "Branch", ...props, children: React.createElement(Control, { id: props.id }) }));

  const hinted = field({ hint: "Jobs push here", id: "branch" });
  const input = query<HTMLInputElement>("input", hinted);
  expect(input.id, "a control keeps its own id").toBe("branch");
  expect(query<HTMLLabelElement>("label", hinted).htmlFor).toBe("branch");
  expect(withId(hinted, input.getAttribute("aria-describedby")).textContent).toBe("Jobs push here");
  expect(input.hasAttribute("aria-invalid")).toBe(false);

  const failed = field({ hint: "Jobs push here", error: "A branch name can’t contain spaces" });
  const bad = query<HTMLInputElement>("input", failed);
  expect(bad.id, "a control without an id gets one").toBeTruthy();
  expect(query<HTMLLabelElement>("label", failed).htmlFor).toBe(bad.id);
  expect(bad.getAttribute("aria-invalid")).toBe("true");
  const note = withId(failed, bad.getAttribute("aria-describedby"));
  expect(note.textContent, "the error replaces the hint").toBe("A branch name can’t contain spaces");
  expect(note.getAttribute("role")).toBe("alert");

  expect(query("input", field({})).hasAttribute("aria-describedby")).toBe(false);

  const acted = field({ id: "branch", action: React.createElement("button", null, "Reset") });
  expect(query("label", acted).nextElementSibling?.textContent, "an action sits at the far end of the label's line").toBe("Reset");
  expect(query("label", acted).parentElement?.className, "and holds the line's height").toMatch(/min-h-/);
  expect(query("label", field({ id: "branch" })).parentElement?.className).not.toMatch(/min-h-/);
  expect(query("label", field({ id: "branch", action: null })).parentElement?.className, "an empty action holds it too, so showing the action moves nothing").toMatch(/min-h-/);

  const described = markup(React.createElement(Field, { label: "Pipeline", hint: "Runs in order", children: React.createElement(Control, { id: "pipeline", "aria-describedby": "pipeline-about" }) }));
  expect(query("input", described).getAttribute("aria-describedby"), "the control's own description stays, and the note joins it").toBe("pipeline-about pipeline-note");
});

test("a notice says what is so in a state's colours and icon, politely", () => {
  const notice = (props: ComponentProps<typeof Notice>) => markup(React.createElement(Notice, props, "No runner is online"));
  const queued = query("[data-slot=notice]", notice({}));
  expect(queued.getAttribute("role")).toBe("status");
  expect(queued.dataset.andon, "a notice is about waiting unless told otherwise").toBe("queued");
  expect(query("svg", queued).getAttribute("aria-hidden")).toBe("true");
  expect(queued.textContent).toMatch(/No runner is online/);
  expect(query("[data-slot=notice]", notice({ state: "attention" })).dataset.andon).toBe("attention");
});

test("a problem says what is wrong in a state's colours and icon, then links its fix", () => {
  const problem = (props: ComponentProps<typeof Problem>, text = "main has no branch protection.") => query("[data-slot=problem]", markup(React.createElement(Problem, props, text)));
  const warning = problem({ href: "https://example.com/protect", fix: "Protect the branch" });
  expect(warning.dataset.andon, "a problem needs someone unless told otherwise").toBe("attention");
  expect(query("svg", warning).getAttribute("aria-hidden")).toBe("true");
  const link = query("a[data-slot=text-link]", warning);
  expect(link.getAttribute("href")).toBe("https://example.com/protect");
  expect(link.getAttribute("target"), "a guide outside Jidoka opens in a new tab").toBe("_blank");
  expect(warning.textContent).toMatch(/^main has no branch protection\. Protect the branch \(opens in a new tab\)$/);
  expect(query("a", problem({ state: "stopped", href: "#/settings/projects" })).getAttribute("target"), "a page inside Jidoka opens in place").toBe(null);
  expect(problem({ state: "stopped" }).dataset.andon).toBe("stopped");
  expect(problem({}).querySelector("a"), "with no fix to link, it only says what is wrong").toBe(null);
});

test("a rows description list rules each fact off from the next, a term beside its value", () => {
  const list = query("[data-slot=description-list]", markup(React.createElement(DescriptionList, { label: "GitHub settings", layout: "rows" },
    React.createElement(Description, { term: "Handle", hint: "The login" }, "acme-jidoka"),
    React.createElement(Description, { term: "Auto-merge" }, "On"))));
  expect(list.dataset.layout).toBe("rows");
  expect(list.getAttribute("aria-label")).toBe("GitHub settings");
  expect(queryAll("dt", list).map(term => term.textContent)).toStrictEqual(["Handle", "Auto-merge"]);
  for (const item of list.children) expect(item.className, "each fact carries its rule; the first drops it").toMatch(/border-t/);
  expect(query("dd", list).textContent).toMatch(/acme-jidokaThe login/);
});

test("confirm in place offers a way back and the action, and holds both while busy", () => {
  const inlineConfirm = (props: Partial<ComponentProps<typeof ConfirmInline>>) => markup(React.createElement(ConfirmInline, { label: "Revoke ci-bot?", message: "Its runner stops.", confirmLabel: "Revoke", busyLabel: "Revoking", onConfirm() {}, onCancel() {}, ...props }));
  const idle = inlineConfirm({});
  const group = query("[role=group]", idle);
  expect(group.getAttribute("aria-label")).toBe("Revoke ci-bot?");
  expect(queryAll("button", group).map(button => button.textContent)).toStrictEqual(["Keep", "Revoke"]);
  const busy = inlineConfirm({ busy: true });
  expect(queryAll<HTMLButtonElement>("button", busy).map(button => [button.textContent, button.disabled])).toStrictEqual([["Keep", true], ["Revoking", true]]);
  expect(busy.querySelectorAll("button")[1].getAttribute("aria-busy")).toBe("true");
});

test("confirm in place takes the focus to its way back, and Escape takes it unless busy", async () => {
  let cancelled = 0;
  const show = (busy: boolean) => render(React.createElement(ConfirmInline, { label: "Revoke ci-bot?", message: "Its runner stops.", confirmLabel: "Revoke", busy, onConfirm() {}, onCancel: () => { cancelled += 1; } }));
  const escape = () => press(query("[role=group]"), "Escape");
  await show(false);
  expect(active().textContent).toBe("Keep");
  await escape();
  expect(cancelled).toBe(1);
  await show(true);
  await escape();
  expect(cancelled, "a busy confirm holds until its request ends").toBe(1);
});

test("a banner is a status on its state's tint: an icon, a title, and what to do", () => {
  const banner = (props: Partial<ComponentProps<typeof Banner>>) => query("[data-slot=banner]", markup(React.createElement(Banner, { title: "No runner is online", ...props }, React.createElement("p", null, "Start one."))));
  const attention = banner({});
  expect(attention.getAttribute("role")).toBe("status");
  expect(attention.dataset.andon).toBe("attention");
  expect(attention.className).toMatch(/bg-\(--status-attention-tint\)/);
  expect(attention.className).toMatch(/text-\(--status-attention-fg\)/);
  expect(query("svg", attention).getAttribute("aria-hidden")).toBe("true");
  expect(queryAll("p", attention).map(p => p.textContent)).toStrictEqual(["No runner is online", "Start one."]);
  expect(banner({ state: "stopped" }).dataset.andon).toBe("stopped");
});

// The gallery is where #17 screenshots the primitives, so a primitive missing
// from it would go unseen.
test("the gallery shows every primitive", () => {
  const imported = new Set([...gallery.matchAll(/import \{([^}]+)\} from "@\/components\/ui\//g)].flatMap(m => m[1].split(",").map(name => name.trim())));
  for (const { name, source } of primitiveSources()) {
    if (name === "brand.tsx") continue; // the mark has its own page, docs/design-system/mark.html
    for (const [, exported] of source.matchAll(/export (?:function|const) (\w+)/g)) {
      if (/Variants$|^controlBase$/.test(exported)) continue;
      expect(imported.has(exported) || gallery.includes(`<${exported}`) || exported === "andon", `${name}: ${exported} is in the gallery`).toBeTruthy();
    }
  }
});

test("#/gallery shows the primitives without signing in", async () => {
  const requests: Parameters<typeof fetch>[0][] = [];
  vi.stubGlobal("fetch", async (url: Parameters<typeof fetch>[0]) => { requests.push(url); return Response.json({}, { status: 401 }); });
  await openApp("#/gallery");
  await eventually(() => query("h1"));
  expect(query("h1").textContent).toBe("Primitives");
  expect(requests, "the gallery asks the API for nothing").toStrictEqual([]);
});

// A figure only illustrates. jsdom has no IntersectionObserver, so Hairline
// cannot draw here, which is the case of a browser that can't, or a chunk
// that fails to load: the empty state keeps its words and drops the picture.
test("an empty state whose figure cannot draw keeps its words", async () => {
  const quiet = vi.spyOn(console, "error").mockImplementation(() => {});
  await render(React.createElement(EmptyState, { title: "No runners connected", figure: "runners" }, "Start a runner."));
  const state = query('[data-slot="empty-state"]');
  await eventually(() => expect(query('[data-slot="figure"]', state).childElementCount, "the figure is gone").toBe(0));
  expect(quiet.mock.calls.length > 0, "the figure did fail to draw").toBeTruthy();
  expect(withId(document, state.getAttribute("aria-labelledby")).textContent).toBe("No runners connected");
  expect(state.textContent).toMatch(/Start a runner\./);
});

test("an empty state's figure reads out what is under the pointer, and stops when the state leaves", async () => {
  const watched = drawFigures();
  await render(React.createElement(EmptyState, { title: "No runners connected", figure: "runners" }, "Start a runner."));
  await eventually(() => query('[data-hairline="rack"] svg'));
  const rack = query('[data-hairline="rack"]');
  const readOut = () => query('[data-slot="figure"] p').textContent;
  expect(rack.getAttribute("role")).toBe("img");
  expect(rack.getAttribute("aria-label")).toBe("An empty rack, its rails holding no machine");
  expect(readOut()).toBe("rest");
  expect([...watched]).toStrictEqual([rack]);

  rack.getBoundingClientRect = () => ({ left: 0, top: 0, width: 400, height: 320 }) as DOMRect;
  await act(async () => { rack.dispatchEvent(new PointerEvent("pointermove", { clientX: 200, clientY: 134, pointerType: "mouse" })); });
  expect(readOut()).toBe("slot 3 · 0");
  await act(async () => { rack.dispatchEvent(new PointerEvent("pointerleave", { pointerType: "mouse" })); });
  await eventually(() => expect(readOut()).toBe("rest"));

  await unmount();
  expect(watched.size, "the figure was taken down with its empty state").toBe(0);
});

test("an empty state without a figure draws none", () => {
  const html = renderToStaticMarkup(React.createElement(EmptyState, { title: "No jobs yet" }, "Start one."));
  expect(html).not.toMatch(/data-slot="figure"/);
  expect(html).toMatch(/No jobs yet/);
});

test("a status icon stands alone in its state's solid, and is named only when nothing beside it is", () => {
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

test("a step lamp is lit in its state's solid, dark while queued, and always says its state", () => {
  const h = React.createElement;
  for (const state of andonStates) {
    const lamp = query("[data-slot=step-lamp]", markup(h(StepLamp, { state })));
    const lit = state !== "queued";
    expect(lamp.dataset.andon).toBe(state);
    expect(lamp.dataset.lit).toBe(String(lit));
    const square = query("[aria-hidden=true]", lamp);
    expect(square.className.includes(`bg-(--status-${state})`), `${state} fills with its solid only when lit`).toBe(lit);
    expect(square.className.includes("inset-ring-border-strong"), `${state} is a hairline outline only when dark`).toBe(!lit);
    expect(lamp.textContent, `${state} is never colour alone`).toBe(andon[state].label);
  }
  const named = query("[data-slot=step-lamp]", markup(h(StepLamp, { state: "stopped", label: "implement" })));
  expect(named.className, "the label is set in mono").toMatch(/font-mono/);
  expect(named.textContent, "a label names the step, and the state follows it").toBe("implement, Failed");
});

test("an unlit lamp is a pipeline's step: dark, outlined in the attention solid for a gate, and with no state to say", () => {
  const h = React.createElement;
  const plain = query("[data-slot=unlit-lamp]", markup(h(UnlitLamp, { label: "checkout" })));
  const gate = query("[data-slot=unlit-lamp]", markup(h(UnlitLamp, { label: "approve", gate: true })));
  expect([plain.textContent, gate.textContent], "a gate says so; a step says only its name").toStrictEqual(["checkout", "approve, gate"]);
  expect(query("[aria-hidden=true]", plain).className).toMatch(/inset-ring-border-strong/);
  expect(query("[aria-hidden=true]", gate).className).toMatch(/inset-ring-\(--status-attention\)/);
  for (const lamp of [plain, gate]) expect(query("[aria-hidden=true]", lamp).className, "an unlit lamp is never filled").not.toMatch(/\bbg-/);
});

test("an inline description list sets each term over its value", () => {
  const h = React.createElement;
  const inline = renderToStaticMarkup(h(DescriptionList, { label: "Job", layout: "inline" }, h(Description, { term: "Repository" }, "acme/api")));
  expect(inline).toMatch(/data-layout="inline"[^>]*class="[^"]*flex flex-wrap/);
  expect(inline).toMatch(/<div class="flex min-w-0 flex-col gap-1"><dt class="text-xs text-text-secondary">Repository<\/dt>/);
  const columns = renderToStaticMarkup(h(DescriptionList, { label: "Runner" }, h(Description, { term: "Name" }, "mac-mini")));
  expect(columns).toMatch(/data-layout="columns"[^>]*class="[^"]*grid/);
  expect(columns).toMatch(/col-span-2 grid grid-cols-subgrid/);
});

test("a disclosure opens from its summary, holds its own state or the caller's, and renders its body only when open", async () => {
  const h = React.createElement;

  await render(h(Disclosure, { summary: "Prompt" }, h("p", { id: "body" }, "Fix it")));
  const details = () => query<HTMLDetailsElement>("details[data-slot=disclosure]");
  expect(details().open).toBe(false);
  expect(document.getElementById("body"), "a closed disclosure renders no body").toBe(null);
  await click(query("summary"));
  expect(details().open).toBe(true);
  expect(query("#body").textContent).toBe("Fix it");
  await click(query("summary"));
  expect(details().open).toBe(false);

  const heard: boolean[] = [];
  await render(h(Disclosure, { summary: "Restore", open: true, onOpenChange: open => heard.push(open) }, h("p", { id: "body" }, "log")));
  await click(query("summary"));
  expect(heard).toStrictEqual([false]);
  expect(details().open, "a held disclosure waits for its caller").toBe(true);
});

// A figure's plate must be the colour under it. On a surface (an empty state)
// the default plate fits; on the page itself (sign-in) ground="body" swaps it.
test("a figure's plate follows the ground it sits on", () => {
  const onSurface = renderToStaticMarkup(React.createElement(Figure, { name: "jobs" }));
  expect(onSurface).toMatch(/data-ground="surface"/);
  expect(onSurface).not.toMatch(/--hairline-plate/);
  const onBody = renderToStaticMarkup(React.createElement(Figure, { name: "sign-in", ground: "body" }));
  expect(onBody).toMatch(/data-ground="body"/);
  expect(onBody).toMatch(/\[--hairline-plate:var\(--color-background-body\)\]/);
});

test("a segmented control is a named group of buttons, one pressed, whose labels never wrap", () => {
  const options = [7, 14, 30].map(days => ({ value: days, label: `${days} days` }));
  const control = markup(React.createElement(SegmentedControl, { label: "Time range", options, value: 14, onChange() {} }));
  const group = query("[data-slot=segmented-control]", control);
  expect(group.getAttribute("role")).toBe("group");
  expect(group.getAttribute("aria-label")).toBe("Time range");
  const buttons = queryAll<HTMLButtonElement>("button", group);
  expect(buttons.map(button => [button.textContent, button.getAttribute("aria-pressed"), button.type])).toStrictEqual([["7 days", "false", "button"], ["14 days", "true", "button"], ["30 days", "false", "button"]]);
  for (const button of buttons) expect(button.classList.contains("whitespace-nowrap"), "a label never wraps to two lines").toBeTruthy();
});

test("a segmented control sets an option marked mono in the code face", () => {
  const options = [{ value: "", label: "All steps" }, { value: "ship", label: "ship", mono: true }];
  const [all, ship] = queryAll("button", markup(React.createElement(SegmentedControl, { label: "Filter by step", options, value: "", onChange() {} })));
  expect(ship.classList.contains("font-mono"), "a step name is in mono").toBeTruthy();
  expect(!all.classList.contains("font-mono"), "a plain label is not").toBeTruthy();
});

test("a figure is its label, its number in tabular figures and its detail, in one framed row", () => {
  const h = React.createElement;
  const overview = markup(h(StatGrid, { label: "Overview" },
    h(Stat, { label: "Jobs", value: "78", detail: "2 active", trend: h("svg") }),
    h(Stat, { label: "Cycle time", value: "41m 0s" })));
  const grid = query("dl[data-slot=stat-grid]", overview);
  expect(grid.getAttribute("aria-label")).toBe("Overview");
  const [jobs, cycle] = queryAll("[data-slot=stat]", grid);
  expect([...jobs.children].map(child => child.tagName.toLowerCase())).toStrictEqual(["dt", "dd", "dd", "dd"]);
  expect(query("dt + dd", jobs).className).toMatch(/tabular-nums/);
  expect(jobs.lastElementChild?.getAttribute("aria-hidden"), "a trend line is not read aloud").toBe("true");
  expect(cycle.querySelectorAll("dd").length, "no empty detail").toBe(1);
});

test("a meter clamps its share and keeps its words", () => {
  const meterAt = (value: number) => query("[data-slot=meter]", markup(React.createElement(Meter, { value, label: "84%" })));
  const meter = meterAt(0.84);
  expect(meter.textContent).toBe("84%");
  expect(query("[aria-hidden] span", meter).style.width).toBe("84%");
  expect(query("[aria-hidden] span", meterAt(1.7)).style.width).toBe("100%");
  expect(query("[aria-hidden] span", meterAt(-1)).style.width).toBe("0%");
  expect(meter.innerHTML, "a share is ink, not a state").not.toMatch(/--status-/);
});

test("a disclosure starts closed unless asked, and a flush table drops its own frame", () => {
  const h = React.createElement;
  const closed = markup(h(Disclosure, { title: "Detailed metrics", summary: "Daily numbers" }, "x"));
  expect(query("details", closed).hasAttribute("open")).toBe(false);
  expect(query("summary", closed).textContent).toMatch(/Detailed metrics.*Daily numbers/);
  const open = markup(h(Disclosure, { title: "Detailed metrics", defaultOpen: true }, "x"));
  expect(query("details", open).hasAttribute("open")).toBe(true);

  const table = (flush: boolean) => markup(h(Table, { flush, label: "Jobs" }, h(TableBody, null, h(TableRow, null, h(TableRowHead, null, "acme/api")))));
  expect(query("[data-slot=table]", table(false)).className).toMatch(/border/);
  expect(query("[data-slot=table]", table(true)).className).not.toMatch(/border|rounded-container/);
  expect(query("th", table(true)).getAttribute("scope")).toBe("row");
});

test("an avatar is the person's picture, or their initials on the neutral ground, and says nothing to a screen reader", () => {
  const avatar = (props: ComponentProps<typeof Avatar>) => query("[data-slot=avatar]", markup(React.createElement(Avatar, props)));
  const picture = avatar({ src: "https://avatars.example/u/1", name: "Maya Lindqvist" });
  expect(picture.tagName).toBe("IMG");
  expect(picture.getAttribute("alt")).toBe("");
  expect(picture.getAttribute("aria-hidden")).toBe("true");
  const initials = avatar({ name: "Maya Lindqvist" });
  expect(initials.tagName).toBe("SPAN");
  expect(initials.textContent).toBe("ML");
  expect(initials.getAttribute("aria-hidden")).toBe("true");
  expect(initials.className).toMatch(/bg-background-hover/);
  expect(avatar({ name: "@jchen" }).textContent).toBe("J");
  expect(avatar({ name: "Ada King Lovelace" }).textContent).toBe("AK");
  expect(avatar({ name: "Ada", size: "md" }).className).toMatch(/size-10/);
});

test("a pipeline strip is a labelled region of steps in order; a node is a button only when it opens something", () => {
  const h = React.createElement;
  const done = { "data-state": "done" };
  const pipeline = markup(h(PipelineStrip, { label: "Pipeline for ship" },
    h(PipelineNode, { key: "a", ...done, glyph: h("i", null, "1"), name: "checkout", meta: "Shell", label: "Inspect step 1, checkout", popup: "dialog", footer: h("code", null, "git clone") }),
    h(PipelineNode, { key: "b", glyph: h("i", null, "2"), name: "review", meta: "Agent", label: "Inspect step 2, review", popup: "dialog", selected: true }),
    h(PipelineNode, { key: "c", glyph: null, name: "ship", meta: "Pending", dashed: true, disabled: true, edge: "stopped", label: "ship: Pending" })));
  const strip = query("[data-pipeline]", pipeline);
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
