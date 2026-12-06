import { expect, test } from "vitest";
import React, { act } from "react";
import { JSDOM } from "jsdom";
import type { Root } from "react-dom/client";
import { connectFailure, connectReply, connectRequest, isIdentityCall, isJobsCall, isListRunners, isSetupCall } from "./test-fixtures";

import * as c from "./test-fixtures";
import { query, queryAll } from "./test-dom";

test("Runners: removing an offline runner asks first, then drops it from the fleet", { timeout: 30000 }, async context => {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/runners" });
  const previous = new Map<string, PropertyDescriptor | undefined>();
  for (const name of ["window", "document", "navigator", "localStorage", "Event", "MouseEvent", "HTMLElement", "getComputedStyle", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: Reflect.get(dom.window, name) });
  }
  const now = new Date().toISOString();
  let runners = [
    { name: "laptop", kind: "local", lastContact: now, jobs: [] },
    { name: "old-laptop", kind: "local", lastContact: "2026-01-01T00:00:00Z", jobs: [] },
  ];
  const removed: string[] = [];
  globalThis.fetch = async (url, options = {}) => {
    if (isIdentityCall(url, "GetAuthStatus")) return c.reply(c.GetAuthStatusResponseSchema, c.authStatus());
    if (isIdentityCall(url, "GetMe")) return c.reply(c.GetMeResponseSchema, c.me());
    if (isSetupCall(url, "GetSetup")) return c.reply(c.GetSetupResponseSchema, c.getSetup());
    if (isJobsCall(url, "ListJobs")) return connectReply({ doneTotal: 0 });
    if (isListRunners(url)) return connectReply({ runners, queue: { waiting: 0 } });
    if (String(url).startsWith("/api/jidoka.v1.RunnerService/RemoveRunner") && options.method === "POST") {
      const { name } = connectRequest<{ name: string }>(url, options);
      removed.push(name);
      runners = runners.filter(runner => runner.name !== name);
      return connectReply({});
    }
    return connectFailure("not_found", `no route ${url}`);
  };
  let root: Root | undefined;
  context.onTestFinished(async () => {
    globalThis.IS_REACT_ACT_ENVIRONMENT = true;
    await act(async () => root?.unmount());
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else Reflect.deleteProperty(globalThis, name);
    }
  });
  globalThis.IS_REACT_ACT_ENVIRONMENT = false;
  root = (await (await import("@/main"))).appRoot;
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;

  await eventually(() => expect(document.querySelector("[data-runners-sub]")?.textContent || "").toMatch(/1 of 2 online/));
  expect(document.querySelector('[aria-label="Remove laptop"]'), "an online runner cannot be removed").toBe(null);
  await act(async () => query('[aria-label="Remove old-laptop"]').click());
  expect(removed, "removing asks first").toStrictEqual([]);
  expect(query('[aria-label="Remove old-laptop?"]').textContent).toMatch(/comes back if it asks for work again/);
  await act(async () => queryAll<HTMLButtonElement>('[aria-label="Remove old-laptop?"] button').find(button => button.textContent === "Remove")?.click());
  await eventually(() => expect(query("[data-runners-sub]").textContent).toMatch(/1 of 1 online/));
  expect(removed).toStrictEqual(["old-laptop"]);
});

test("Runners empty state shows role-aware Tokens CTA and copyable runner.yaml and start command", { timeout: 30000 }, async context => {
  const dom = new JSDOM('<div id="root"></div>', { url: "https://jidoka.example/#/runners" });
  const previous = new Map<string, PropertyDescriptor | undefined>();
  for (const name of ["window", "document", "navigator", "localStorage", "Event", "MouseEvent", "HTMLElement", "getComputedStyle", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: Reflect.get(dom.window, name) });
  }
  const copied: string[] = [];
  Object.defineProperty(dom.window.navigator, "clipboard", {
    configurable: true,
    value: { writeText: async (value: string) => { copied.push(value); } },
  });
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;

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

  const { RunnersPage } = await (await import("@/runners/runners-page"));
  await act(async () => root.render(React.createElement(RunnersPage, { runners: [], queue: c.runQueue({ waiting: 0 }), loaded: true, role: c.UserRole.ADMIN })));

  const panel = query('[data-slot="empty-state"]');
  expect(panel, "expected structured runners-empty panel").toBeTruthy();
  expect(panel.querySelector('a[href="#/settings/tokens"]'), "admin sees Tokens CTA").toBeTruthy();
  expect(panel.textContent).toMatch(/control_plane: https:\/\/jidoka\.example/);
  expect(panel.textContent).toMatch(/jidoka runner start/);

  const copyYamlBtn = query('button[aria-label="Copy runner.yaml"]', panel);
  const copyStartBtn = query('button[aria-label="Copy start command"]', panel);
  expect(copyYamlBtn).toBeTruthy();
  expect(copyStartBtn).toBeTruthy();
  await act(async () => copyYamlBtn.click());
  await act(async () => copyStartBtn.click());
  expect(copied.length).toBe(2);
  expect(copied[0]).toMatch(/control_plane: https:\/\/jidoka\.example/);
  expect(copied[1]).toBe("jidoka runner start");
  expect(copyYamlBtn.getAttribute("aria-label")).toBe("Copied");
  expect(copyStartBtn.getAttribute("aria-label")).toBe("Copied");

  // Non-admin roles (member, viewer) must not see dead-end #/settings/tokens link.
  for (const role of [c.UserRole.MEMBER, c.UserRole.VIEWER]) {
    await act(async () => root.render(React.createElement(RunnersPage, { runners: [], queue: c.runQueue({ waiting: 0 }), loaded: true, role })));
    const nonAdminPanel = query('[data-slot="empty-state"]');
    expect(nonAdminPanel).toBeTruthy();
    expect(nonAdminPanel.querySelector('a[href="#/settings/tokens"]'), `${c.UserRole[role]} must not see admin-only Tokens link`).toBe(null);
    expect(nonAdminPanel.textContent).toMatch(/Ask an admin/);
  }
});

async function eventually(check: () => void, attempts = 60) {
  for (let i = 0; i < attempts; i++) {
    try { check(); return; } catch (error) { if (i === attempts - 1) throw error; }
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }
}
