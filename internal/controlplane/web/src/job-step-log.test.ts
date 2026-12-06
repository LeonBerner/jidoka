import { expect, onTestFinished, test } from "vitest";
import React, { act } from "react";
import { StepLog } from "@/job/step";
import { query, render } from "./test-dom";

// jsdom has no layout, so each test sets the pane's height and its
// lines' height by hand, the way a browser would after a re-wrap.
function mountLog() {
  const layout = { scrollHeight: 1000, clientHeight: 400, scrollTop: 0 };
  const properties = ["scrollHeight", "clientHeight", "scrollTop"] as const;
  for (const property of properties) {
    const native = Object.getOwnPropertyDescriptor(Element.prototype, property);
    Object.defineProperty(HTMLElement.prototype, property, {
      configurable: true,
      get(this: HTMLElement) { return "log" in this.dataset ? layout[property] : native?.get?.call(this); },
      set(this: HTMLElement, value: number) {
        if (!("log" in this.dataset)) return native?.set?.call(this, value);
        layout.scrollTop = Math.max(0, Math.min(value, layout.scrollHeight - layout.clientHeight));
      },
    });
  }
  onTestFinished(() => { for (const property of properties) Reflect.deleteProperty(HTMLElement.prototype, property); });

  const show = (text: string) => render(React.createElement(StepLog, { text, label: "test output" }));
  const scroll = (top?: number) => act(async () => {
    if (top !== undefined) layout.scrollTop = top;
    query("[data-log]").dispatchEvent(new Event("scroll"));
  });
  return { layout, show, scroll };
}

test("a log keeps following when its lines lengthen between its own pin and that pin's scroll event", async () => {
  const { layout, show, scroll } = mountLog();
  await show("line 1\nline 2");
  expect(layout.scrollTop, "a new log opens at its end").toBe(600);

  // The mono face arrives and re-wraps the lines before the pin's scroll
  // event lands, so the event sees a log taller than the one it pinned.
  layout.scrollHeight = 1400;
  await scroll();
  expect(layout.scrollTop, "the log treats its own scroll as its own and pins to the new end").toBe(1000);

  await show("line 1\nline 2\nline 3");
  layout.scrollHeight = 1500;
  await show("line 1\nline 2\nline 3\nline 4");
  expect(layout.scrollTop, "and it goes on following new lines").toBe(1100);
});

test("a log stops following once the reader scrolls up, and follows again at the end", async () => {
  const { layout, show, scroll } = mountLog();
  await show("line 1");
  await scroll(200);
  layout.scrollHeight = 1200;
  await show("line 1\nline 2");
  expect(layout.scrollTop, "the reader's place holds while new lines arrive").toBe(200);

  await scroll(800);
  layout.scrollHeight = 1300;
  await show("line 1\nline 2\nline 3");
  expect(layout.scrollTop, "back at the end, the log follows again").toBe(900);
});
