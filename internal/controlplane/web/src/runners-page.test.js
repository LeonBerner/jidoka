import assert from "node:assert/strict";
import test from "node:test";
import React, { act } from "react";
import { JSDOM } from "jsdom";
import { testVite } from "./test-vite.js";
import { connectFailure, connectReply, contract, isIdentityCall, isJobsCall, isListRunners, isSetupCall } from "./test-fixtures.js";

const c = await contract();

test("Runners: removing an offline runner asks first, then drops it from the fleet", { timeout: 30000 }, async context => {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/runners" });
  const previous = new Map();
  for (const name of ["window", "document", "navigator", "localStorage", "Event", "MouseEvent", "HTMLElement", "getComputedStyle", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }
  const now = new Date().toISOString();
  let runners = [
    { name: "laptop", kind: "local", lastContact: now, jobs: [] },
    { name: "old-laptop", kind: "local", lastContact: "2026-01-01T00:00:00Z", jobs: [] },
  ];
  const removed = [];
  globalThis.fetch = async (url, options = {}) => {
    if (isIdentityCall(url, "GetAuthStatus")) return c.reply(c.GetAuthStatusResponseSchema, c.authStatus());
    if (isIdentityCall(url, "GetMe")) return c.reply(c.GetMeResponseSchema, c.me());
    if (isSetupCall(url, "GetSetup")) return c.reply(c.GetSetupResponseSchema, c.getSetup());
    if (isJobsCall(url, "ListJobs")) return connectReply({ doneTotal: 0 });
    if (isListRunners(url)) return connectReply({ runners, queue: { waiting: 0 } });
    if (url.startsWith("/api/jidoka.v1.RunnerService/RemoveRunner") && options.method === "POST") {
      const { name } = JSON.parse(new TextDecoder().decode(options.body));
      removed.push(name);
      runners = runners.filter(runner => runner.name !== name);
      return connectReply({});
    }
    return connectFailure("not_found", `no route ${url}`);
  };
  const server = await testVite();
  let root;
  context.after(async () => {
    globalThis.IS_REACT_ACT_ENVIRONMENT = true;
    await act(async () => root?.unmount());
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else delete globalThis[name];
    }
  });
  globalThis.IS_REACT_ACT_ENVIRONMENT = false;
  root = (await server.ssrLoadModule("/src/main.tsx")).appRoot;
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;

  await eventually(() => assert.match(document.querySelector("[data-runners-sub]")?.textContent || "", /1 of 2 online/));
  assert.equal(document.querySelector('[aria-label="Remove laptop"]'), null, "an online runner cannot be removed");
  await act(async () => document.querySelector('[aria-label="Remove old-laptop"]').click());
  assert.deepEqual(removed, [], "removing asks first");
  assert.match(document.querySelector('[aria-label="Remove old-laptop?"]').textContent, /comes back if it asks for work again/);
  await act(async () => [...document.querySelectorAll('[aria-label="Remove old-laptop?"] button')].find(button => button.textContent === "Remove").click());
  await eventually(() => assert.match(document.querySelector("[data-runners-sub]").textContent, /1 of 1 online/));
  assert.deepEqual(removed, ["old-laptop"]);
});

test("Runners empty state shows role-aware Tokens CTA and copyable runner.yaml and start command", { timeout: 30000 }, async context => {
  const dom = new JSDOM('<div id="root"></div>', { url: "https://jidoka.example/#/runners" });
  const previous = new Map();
  for (const name of ["window", "document", "navigator", "localStorage", "Event", "MouseEvent", "HTMLElement", "getComputedStyle", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }
  const copied = [];
  Object.defineProperty(dom.window.navigator, "clipboard", {
    configurable: true,
    value: { writeText: async value => { copied.push(value); } },
  });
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

  const { RunnersPage } = await server.ssrLoadModule("/src/runners/runners-page.tsx");
  await act(async () => root.render(React.createElement(RunnersPage, { runners: [], queue: { waiting: 0 }, loaded: true, role: c.UserRole.ADMIN })));

  const panel = document.querySelector('[data-slot="empty-state"]');
  assert.ok(panel, "expected structured runners-empty panel");
  assert.ok(panel.querySelector('a[href="#/settings/tokens"]'), "admin sees Tokens CTA");
  assert.match(panel.textContent, /control_plane: https:\/\/jidoka\.example/);
  assert.match(panel.textContent, /jidoka runner start/);

  const copyYamlBtn = panel.querySelector('button[aria-label="Copy runner.yaml"]');
  const copyStartBtn = panel.querySelector('button[aria-label="Copy start command"]');
  assert.ok(copyYamlBtn);
  assert.ok(copyStartBtn);
  await act(async () => copyYamlBtn.click());
  await act(async () => copyStartBtn.click());
  assert.equal(copied.length, 2);
  assert.match(copied[0], /control_plane: https:\/\/jidoka\.example/);
  assert.equal(copied[1], "jidoka runner start");
  assert.equal(copyYamlBtn.getAttribute("aria-label"), "Copied");
  assert.equal(copyStartBtn.getAttribute("aria-label"), "Copied");

  // Non-admin roles (member, viewer) must not see dead-end #/settings/tokens link.
  for (const role of [c.UserRole.MEMBER, c.UserRole.VIEWER]) {
    await act(async () => root.render(React.createElement(RunnersPage, { runners: [], queue: { waiting: 0 }, loaded: true, role })));
    const nonAdminPanel = document.querySelector('[data-slot="empty-state"]');
    assert.ok(nonAdminPanel);
    assert.equal(nonAdminPanel.querySelector('a[href="#/settings/tokens"]'), null, `${c.UserRole[role]} must not see admin-only Tokens link`);
    assert.match(nonAdminPanel.textContent, /Ask an admin/);
  }
});

async function eventually(check, attempts = 60) {
  for (let i = 0; i < attempts; i++) {
    try { check(); return; } catch (error) { if (i === attempts - 1) throw error; }
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }
}
