import { expect, test, type TestContext } from "vitest";
import React, { act } from "react";
import { JSDOM } from "jsdom";
import { query } from "./test-dom";
import { StepLog } from "@/job/step";
import { createRoot } from "react-dom/client";

// A JSDOM pane has no layout, so each test sets the pane's height and its
// lines' height by hand, the way a browser would after a re-wrap.
async function mountLog(context: TestContext) {
  const dom = new JSDOM('<div id="root"></div>');
  const names = ["window", "document", "navigator", "HTMLElement", "IS_REACT_ACT_ENVIRONMENT"];
  const previous = new Map(names.map(name => [name, Object.getOwnPropertyDescriptor(globalThis, name)]));
  for (const name of names) if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: Reflect.get(dom.window, name) });
  Reflect.set(globalThis, "IS_REACT_ACT_ENVIRONMENT", true);
  const root = createRoot(query("#root"));
  context.onTestFinished(async () => {
    await act(async () => root.unmount());
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else Reflect.deleteProperty(globalThis, name);
    }
  });

  const layout = { scrollHeight: 1000, clientHeight: 400, scrollTop: 0 };
  const properties = ["scrollHeight", "clientHeight", "scrollTop"] as const;
  const prototype = dom.window.HTMLElement.prototype;
  const own = (property: (typeof properties)[number]) => Object.getOwnPropertyDescriptor(dom.window.Element.prototype, property);
  for (const property of properties) {
    const native = own(property);
    Object.defineProperty(prototype, property, {
      configurable: true,
      get(this: HTMLElement) { return "log" in this.dataset ? layout[property] : native?.get?.call(this); },
      set(this: HTMLElement, value: number) {
        if (!("log" in this.dataset)) return native?.set?.call(this, value);
        layout.scrollTop = Math.max(0, Math.min(value, layout.scrollHeight - layout.clientHeight));
      },
    });
  }
  const render = (text: string) => act(async () => root.render(React.createElement(StepLog, { text, label: "test output" })));
    const scroll = (top?: number) => act(async () => {
    if (top !== undefined) layout.scrollTop = top;
    query("[data-log]").dispatchEvent(new dom.window.Event("scroll"));
  });
  return { layout, render, scroll };
}

test("a log keeps following when its lines lengthen between its own pin and that pin's scroll event", async context => {
  const { layout, render, scroll } = await mountLog(context);
  await render("line 1\nline 2");
  expect(layout.scrollTop, "a new log opens at its end").toBe(600);

  // The mono face arrives and re-wraps the lines before the pin's scroll
  // event lands, so the event sees a log taller than the one it pinned.
  layout.scrollHeight = 1400;
  await scroll();
  expect(layout.scrollTop, "the log treats its own scroll as its own and pins to the new end").toBe(1000);

  await render("line 1\nline 2\nline 3");
  layout.scrollHeight = 1500;
  await render("line 1\nline 2\nline 3\nline 4");
  expect(layout.scrollTop, "and it goes on following new lines").toBe(1100);
});

test("a log stops following once the reader scrolls up, and follows again at the end", async context => {
  const { layout, render, scroll } = await mountLog(context);
  await render("line 1");
  await scroll(200);
  layout.scrollHeight = 1200;
  await render("line 1\nline 2");
  expect(layout.scrollTop, "the reader's place holds while new lines arrive").toBe(200);

  await scroll(800);
  layout.scrollHeight = 1300;
  await render("line 1\nline 2\nline 3");
  expect(layout.scrollTop, "back at the end, the log follows again").toBe(900);
});
