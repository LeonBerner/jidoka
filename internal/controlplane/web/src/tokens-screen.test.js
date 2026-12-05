// Settings: Tokens as redesigned on the design system (#30): tokens in a
// Table, the one-time secret on the attention tint with a CopyButton,
// regenerating and revoking asked in place with what stops working, loading,
// empty and error states, and nothing drawn outside the tokens.
import assert from "node:assert/strict";
import { readdir, readFile } from "node:fs/promises";
import test from "node:test";
import React, { act } from "react";
import { JSDOM } from "jsdom";
import { createServer } from "vite";

const reply = (status, body) => ({ ok: status < 400, status, json: async () => body });

async function eventually(check, attempts = 60) {
  for (let i = 0; i < attempts; i++) {
    try { check(); return; } catch (error) { if (i === attempts - 1) throw error; }
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }
}

// mount renders the Tokens page in a fresh DOM, its API answered by routes,
// and records every request that changes something.
async function mount(context, routes) {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/settings/tokens", pretendToBeVisual: true });
  const previous = new Map();
  for (const global of ["window", "document", "navigator", "HTMLElement", "Event", "KeyboardEvent", "getComputedStyle", "requestAnimationFrame", "cancelAnimationFrame", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(global, Object.getOwnPropertyDescriptor(globalThis, global));
    if (global in dom.window) Object.defineProperty(globalThis, global, { configurable: true, writable: true, value: dom.window[global] });
  }
  const calls = [];
  globalThis.fetch = async (url, options = {}) => {
    const method = options.method || "GET";
    if (method !== "GET") calls.push([method, url]);
    const route = routes[`${method} ${url}`];
    return route ? route() : reply(404, { error: `unexpected ${method} ${url}` });
  };
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;
  const server = await createServer({ server: { middlewareMode: true, hmr: false }, appType: "custom", logLevel: "silent" });
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(document.getElementById("root"));
  context.after(async () => {
    await act(async () => root.unmount());
    await server.close();
    dom.window.close();
    for (const [global, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, global, descriptor);
      else delete globalThis[global];
    }
  });
  (await server.ssrLoadModule("/src/settings/use-resource.js")).clearSettingsCache();
  const { TokensPage } = await server.ssrLoadModule("/src/settings/tokens/tokens-page.jsx");
  await act(async () => root.render(React.createElement(TokensPage, { onSignedOut: () => {} })));
  return { calls };
}

const button = (scope, text) => [...scope.querySelectorAll("button")].find(element => element.textContent === text);
const rows = () => [...document.querySelectorAll('table[aria-label="Tokens"] tbody tr[data-token]')];

const tokens = [
  { name: "build-02", role: "runner", prefix: "mch_8d3f", created_at: "2026-04-02T09:14:00Z", last_used_at: "2026-06-01T11:59:53Z" },
  { name: "deploy-bot", role: "operator", scope: "run", prefix: "mch_c52a", created_at: "2026-03-11T16:02:00Z", last_used_at: null },
  { name: "old-ci", role: "all", prefix: "mch_0a1c", created_at: "2025-11-03T12:00:00Z", revoked_at: "2026-02-20T10:15:00Z" },
];

test("tokens are a Table with neutral badges, a mono prefix and when each was made and used", { timeout: 30000 }, async context => {
  await mount(context, { "GET /api/v1/tokens": () => reply(200, { tokens }) });
  await eventually(() => assert.equal(rows().length, 2));
  const heads = [...document.querySelectorAll('table[aria-label="Tokens"] thead th')].map(head => head.textContent);
  assert.deepEqual(heads, ["Token", "Prefix", "Created", "Last used", "Actions"]);
  const [runner, bot] = rows();
  assert.equal(runner.querySelector("th[scope=row]").textContent.startsWith("build-02"), true, "the name heads its row");
  assert.deepEqual([...bot.querySelectorAll("[data-slot=badge]")].map(badge => badge.textContent), ["Bot", "Runs jobs"]);
  assert.equal(document.querySelector('table[aria-label="Tokens"] [data-andon]'), null, "a role is not a state");
  assert.equal(runner.querySelector("[data-slot=code]").textContent, "mch_8d3f…");
  assert.match(bot.textContent, /Never/, "a token never used says so");
  assert.equal(document.querySelector("[data-slot=disclosure]").open, false, "revoked tokens are folded away");
});

test("with no active token the page says what belongs there and keeps New token and the revoked ones", { timeout: 30000 }, async context => {
  await mount(context, { "GET /api/v1/tokens": () => reply(200, { tokens: [tokens[2]] }) });
  await eventually(() => assert.ok(document.querySelector("[data-slot=empty-state]")));
  const empty = document.querySelector("[data-slot=empty-state]");
  assert.equal(empty.querySelector("h2").textContent, "No active tokens");
  assert.match(empty.textContent, /Make one with New token/);
  assert.equal(empty.querySelector("[data-hairline]"), null);
  assert.ok(button(document, "New token"), "the one action that fills it");
  assert.equal(document.querySelector('table[aria-label="Tokens"]'), null);
  assert.match(document.querySelector("[data-settings-sub]").textContent, /0 active tokens, 1 revoked/);
  assert.ok(document.querySelector('table[aria-label="Revoked tokens"] tr[data-revoked]'));
});

test("tokens that fail to load say why with Retry, and Retry loads them", { timeout: 30000 }, async context => {
  let fail = true;
  await mount(context, {
    "GET /api/v1/tokens": () => (fail ? reply(500, { error: "couldn’t load tokens: the database did not answer" }) : reply(200, { tokens })),
  });
  await eventually(() => assert.ok(document.querySelector("[data-slot=error-banner]")));
  const banner = document.querySelector("[data-slot=error-banner]");
  assert.match(banner.textContent, /Couldn’t load tokens: the database did not answer\./);
  assert.equal(document.querySelector("[data-settings-skeleton]"), null, "an error replaces the skeleton");
  assert.equal(button(document, "New token"), undefined, "nothing to add to until the list loads");
  fail = false;
  await act(async () => button(banner, "Retry").click());
  await eventually(() => assert.equal(rows().length, 2));
  assert.equal(document.querySelector("[data-slot=error-banner]"), null);
});

test("a failed regenerate keeps the question open and says why; revoking a token puts its secret away", { timeout: 30000 }, async context => {
  let regenerateFails = true;
  const { calls } = await mount(context, {
    "GET /api/v1/tokens": () => reply(200, { tokens }),
    "POST /api/v1/tokens/build-02/regenerate": () => (regenerateFails
      ? reply(500, { error: "the database did not answer" })
      : reply(200, { token: "mch_9f9f_secret", name: "build-02", role: "runner", tokens })),
    "DELETE /api/v1/tokens/build-02": () => reply(200, { tokens: tokens.map(token => (token.name === "build-02" ? { ...token, revoked_at: "2026-06-01T12:00:00Z" } : token)) }),
  });
  await eventually(() => assert.equal(rows().length, 2));
  await act(async () => document.querySelector('[aria-label="Regenerate build-02"]').click());
  const question = () => document.querySelector('[aria-label="Regenerate build-02?"]');
  await act(async () => button(question(), "Regenerate token").click());
  await eventually(() => assert.match(document.querySelector("[data-slot=error-banner]")?.textContent || "", /The database did not answer\./));
  assert.ok(question(), "the question stays, so it can be asked again");

  regenerateFails = false;
  await act(async () => button(question(), "Regenerate token").click());
  await eventually(() => assert.ok(document.querySelector("[data-token-secret]")));
  assert.equal(document.querySelector("[data-slot=error-banner]"), null, "a later success clears the error");
  assert.equal(document.querySelector('[data-token-secret] input').value, "mch_9f9f_secret");
  assert.ok(document.querySelector('[data-token-secret] [data-slot="copy-status"]'), "the secret has a CopyButton");

  await act(async () => document.querySelector('[aria-label="Revoke build-02"]').click());
  await act(async () => button(document.querySelector('[aria-label="Revoke build-02?"]'), "Revoke token").click());
  await eventually(() => assert.equal(rows().length, 1));
  assert.equal(document.querySelector("[data-token-secret]"), null, "a revoked token's secret is no use, so it goes");
  assert.deepEqual(calls, [
    ["POST", "/api/v1/tokens/build-02/regenerate"],
    ["POST", "/api/v1/tokens/build-02/regenerate"],
    ["DELETE", "/api/v1/tokens/build-02"],
  ]);
});

test("Tokens draws on the tokens alone: no legacy class, colour literal or length in its JSX", async () => {
  const folder = "./settings/tokens/";
  const files = (await readdir(new URL(folder, import.meta.url))).map(name => folder + name);
  const legacy = /\b(?:pill|list|empty|page-note|page-sub|ticket-meta|form-error|panel|field-label|field-control|skeleton|skeleton-[\w-]+|settings-[\w-]+|token-[\w-]+|state-working|text-danger)\b/;
  for (const file of files) {
    const code = (await readFile(new URL(file, import.meta.url), "utf8")).replace(/\/\/.*$/gm, "").replace(/\{\/\*[\s\S]*?\*\/\}/g, "");
    for (const [, classes] of code.matchAll(/className="([^"]*)"/g)) assert.doesNotMatch(classes, legacy, `${file} uses a legacy class: ${classes}`);
    assert.doesNotMatch(code, /#[0-9a-f]{3,8}\b|\b(?:rgba?|hsla?|oklch)\(/i, `${file} has a colour literal`);
    assert.doesNotMatch(code, /\d(?:px|rem)\b|style=\{/, `${file} has a raw length or an inline style`);
    assert.doesNotMatch(code, /components\/legacy/, `${file} imports a legacy component`);
  }
  const styles = await readFile(new URL("./styles.css", import.meta.url), "utf8");
  assert.doesNotMatch(styles, /\.token-/, "the screen's styles.css block is gone");
  const pages = await readFile(new URL("./settings-pages.jsx", import.meta.url), "utf8");
  assert.doesNotMatch(pages, /TokensPage|TokenRow|token-/, "the old Tokens page is gone");
});
