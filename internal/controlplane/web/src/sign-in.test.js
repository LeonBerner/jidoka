import assert from "node:assert/strict";
import test from "node:test";
import React, { act } from "react";
import { createRoot } from "react-dom/client";
import { readFile } from "node:fs/promises";
import { JSDOM } from "jsdom";
import { createServer } from "vite";

const githubLink = () => [...document.querySelectorAll("a")].find(link => link.textContent === "Continue with GitHub") || null;
const retryButton = within => [...within.querySelectorAll("button")].find(button => button.textContent === "Retry") || null;

async function mountSignIn(context, { url, authStatus, fetchImpl, props = {} }) {
  const dom = new JSDOM('<div id="root"></div>', { url });
  const previous = new Map();
  for (const name of ["window", "document", "navigator", "localStorage", "Event", "MouseEvent", "HTMLElement", "getComputedStyle", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }
  globalThis.fetch = fetchImpl;
  const server = await createServer({ server: { middlewareMode: true, hmr: false }, appType: "custom" });
  let root;
  context.after(async () => {
    globalThis.IS_REACT_ACT_ENVIRONMENT = true;
    await act(async () => root?.unmount());
    await server.close();
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else delete globalThis[name];
    }
  });
  globalThis.IS_REACT_ACT_ENVIRONMENT = false;
  const { SignIn } = await server.ssrLoadModule("/src/sign-in.jsx");
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;
  root = createRoot(document.getElementById("root"));
  await act(async () => {
    root.render(React.createElement(SignIn, { authStatus, onSignedIn: () => {}, ...props }));
  });
}

test("GitHub OAuth mode hides token input and prepares fragment invites", { timeout: 30000 }, async context => {
  const preparedTokens = [];
  await mountSignIn(context, {
    url: "http://localhost/#/invite#minv_secret123",
    authStatus: { methods: ["github"], token_signin_enabled: false },
    fetchImpl: async (url, options = {}) => {
      if (url === "/api/v1/invites/prepare" && options.method === "POST") {
        preparedTokens.push(JSON.parse(options.body).token);
        return { ok: true, status: 200, json: async () => ({ valid: true, role: "member", target_hint: "github:alice", start_url: "/auth/github/start" }) };
      }
      throw new Error(`unexpected ${url}`);
    },
  });

  // Fragment secret was cleared from URL and sent via POST.
  assert.deepEqual(preparedTokens, ["minv_secret123"]);
  assert.equal(window.location.hash, "#/sign-in");
  assert.equal(document.querySelector("#token"), null, "token input hidden when token_signin_enabled is false");
  assert.doesNotMatch(document.body.textContent, /jidoka token create/, "token helper hint hidden when token_signin_enabled is false");
  const oauthLink = githubLink();
  assert.ok(oauthLink);
  assert.equal(oauthLink.getAttribute("href"), "/auth/github/start");
  assert.match(document.querySelector('[role="status"]').textContent, /invited as member/);
});

test("SignIn shows friendly error banners for OAuth denial reasons", { timeout: 30000 }, async context => {
  await mountSignIn(context, {
    url: "http://localhost/#/sign-in?error=not_invited",
    authStatus: { methods: ["github"], token_signin_enabled: false },
    fetchImpl: async () => { throw new Error("unexpected fetch"); },
  });
  assert.match(document.querySelector('[role="alert"]').textContent, /not invited/i);
});

test("SignIn shows token creation helper hint immediately when token sign-in is enabled", { timeout: 30000 }, async context => {
  await mountSignIn(context, {
    url: "http://localhost/#/sign-in",
    authStatus: { methods: [], token_signin_enabled: true },
    fetchImpl: async () => { throw new Error("unexpected fetch"); },
  });
  const input = document.querySelector("#token");
  const hint = document.getElementById(input.getAttribute("aria-describedby"));
  assert.ok(input);
  assert.ok(hint, "expected token helper hint before any error occurs");
  assert.match(hint.textContent, /jidoka token create <name>/);
  assert.equal(document.querySelector('[role="alert"]'), null);
});

test("SignIn replaces a boot error with a token error that has no Retry button", { timeout: 30000 }, async context => {
  let releaseSession;
  let retries = 0;
  await mountSignIn(context, {
    url: "http://localhost/#/sign-in",
    authStatus: { methods: [], token_signin_enabled: true },
    props: { error: "boot failed", onRetry: async () => { retries += 1; } },
    fetchImpl: async (url, options = {}) => {
      if (url === "/api/v1/session" && options.method === "POST") {
        await new Promise(resolve => { releaseSession = resolve; });
        return { ok: false, status: 400, json: async () => ({ error: "invalid token" }) };
      }
      throw new Error(`unexpected ${url}`);
    },
  });
  const bootAlert = document.querySelector('[role="alert"]');
  assert.match(bootAlert.textContent, /boot failed/);
  assert.ok(retryButton(bootAlert), "boot error offers Retry");

  const input = document.querySelector("#token");
  const setValue = Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, "value").set;
  await act(async () => {
    setValue.call(input, "bad-token");
    input.dispatchEvent(new window.Event("input", { bubbles: true }));
  });
  await act(async () => {
    document.querySelector("form").dispatchEvent(new window.Event("submit", { bubbles: true, cancelable: true }));
  });
  assert.equal(document.querySelector('[role="alert"]'), null, "boot error stays cleared while sign-in is pending");

  await act(async () => { releaseSession(); });
  for (let i = 0; i < 20 && !document.querySelector('[role="alert"]'); i++) {
    await act(() => new Promise(resolve => setTimeout(resolve, 10)));
  }
  const tokenAlert = document.querySelector('[role="alert"]');
  assert.ok(tokenAlert, "expected token error banner");
  assert.match(tokenAlert.textContent, /invalid token/);
  assert.equal(retryButton(tokenAlert), null, "token error has no Retry button");
  assert.equal(retries, 0);
});

test("App passes boot /api/v1/auth/status fetch errors to SignIn and recovers on retry", { timeout: 30000 }, async context => {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/" });
  const previous = new Map();
  for (const name of ["window", "document", "navigator", "localStorage", "Event", "MouseEvent", "HTMLElement", "getComputedStyle", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }
  let attempts = 0;
  globalThis.fetch = async url => {
    if (url === "/api/v1/auth/status") {
      attempts += 1;
      if (attempts === 1) {
        return { ok: false, status: 503, json: async () => ({ error: "control plane starting" }) };
      }
      return { ok: true, status: 200, json: async () => ({ authenticated: false, methods: ["github"], token_signin_enabled: true }) };
    }
    throw new Error(`unexpected ${url}`);
  };
  const server = await createServer({ server: { middlewareMode: true, hmr: false }, appType: "custom", logLevel: "silent" });
  let appRoot;
  context.after(async () => {
    globalThis.IS_REACT_ACT_ENVIRONMENT = true;
    await act(async () => appRoot?.unmount());
    await server.close();
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else delete globalThis[name];
    }
  });
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;
  const loaded = await server.ssrLoadModule("/src/main.jsx");
  appRoot = loaded.appRoot;

  for (let i = 0; i < 40 && !document.querySelector("[data-sign-in]"); i++) {
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }
  const alert = document.querySelector('[data-sign-in] [role="alert"]');
  assert.ok(alert, "expected boot error banner on SignIn");
  assert.match(alert.textContent, /control plane starting/);

  const retryBtn = retryButton(alert);
  assert.ok(retryBtn, "expected Retry button on boot error banner");
  await act(async () => retryBtn.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
  for (let i = 0; i < 40 && !githubLink(); i++) {
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }
  assert.ok(githubLink(), "retry loads updated auth methods");
  assert.equal(document.querySelector('[data-sign-in] [role="alert"]'), null, "boot error clears after successful retry");
});

// The redesign (#28): the first screen a new person sees says what Jidoka is,
// and every way it can fail says what to do next.
const noFetch = async () => { throw new Error("unexpected fetch"); };

test("SignIn carries the identity: the mark, what Jidoka is, the padlock on the page and the way in", { timeout: 30000 }, async context => {
  await mountSignIn(context, { url: "http://localhost/#/sign-in", authStatus: { methods: ["github"], token_signin_enabled: true }, fetchImpl: noFetch });
  const main = document.querySelector("main[data-sign-in]");
  assert.ok(main.hasAttribute("data-tokens"), "the screen is drawn on the tokens");
  assert.equal(main.querySelector('[data-slot="brand"]').textContent, "Jidoka");
  assert.equal(main.querySelector("h1").textContent, "A job runner for coding agents");
  assert.match(main.textContent, /what is waiting on a person/);
  assert.equal(main.querySelector('[data-slot="figure"]').dataset.ground, "body", "the padlock's plate is the page it sits on");
  assert.equal(githubLink().dataset.slot, "button", "Continue with GitHub is the Button primitive");
  assert.match(githubLink().className, /bg-accent/, "GitHub is the one primary action");
  const tokenButton = [...document.querySelectorAll("button")].find(button => button.type === "submit");
  assert.equal(tokenButton.textContent, "Sign in with token");
  assert.doesNotMatch(tokenButton.className, /bg-accent/, "the token button steps back beside GitHub");
});

test("SignIn makes the token button the primary action when it is the only way in", { timeout: 30000 }, async context => {
  await mountSignIn(context, { url: "http://localhost/#/sign-in", authStatus: { methods: [], token_signin_enabled: true }, fetchImpl: noFetch });
  assert.equal(githubLink(), null);
  assert.doesNotMatch(document.body.textContent, /Or sign in with a token/);
  const tokenButton = document.querySelector('button[type="submit"]');
  assert.match(tokenButton.className, /bg-accent/);
  assert.equal(tokenButton.disabled, true, "nothing to send until a token is typed");
});

for (const [code, next] of [
  ["not_invited", /Ask an admin for an invite link/],
  ["oauth_failed", /Continue with GitHub to try again/],
  ["oauth_denied", /Continue with GitHub to try again/],
  ["disabled", /Ask an admin to turn it back on/],
]) {
  test(`SignIn explains the ${code} OAuth failure and says what to do next`, { timeout: 30000 }, async context => {
    await mountSignIn(context, { url: `http://localhost/#/sign-in?error=${code}`, authStatus: { methods: ["github"], token_signin_enabled: false }, fetchImpl: noFetch });
    const alert = document.querySelector('[role="alert"]');
    assert.match(alert.textContent, next);
    assert.equal(alert.dataset.slot, "error-banner");
    assert.equal(retryButton(alert), null, "an OAuth failure is retried through GitHub, not a Retry button");
    assert.ok(githubLink(), "the way to try again stays beside the error");
  });
}

test("SignIn shows the empty state when the control plane has every way in turned off", { timeout: 30000 }, async context => {
  await mountSignIn(context, { url: "http://localhost/#/sign-in", authStatus: { methods: [], token_signin_enabled: false }, fetchImpl: noFetch });
  assert.match(document.body.textContent, /No way to sign in is turned on/);
  assert.match(document.body.textContent, /auth\.github\.enabled/);
  assert.equal(githubLink(), null);
  assert.equal(document.querySelector("#token"), null);
});

test("SignIn does not claim no way in is on while a boot error hides the methods", { timeout: 30000 }, async context => {
  await mountSignIn(context, {
    url: "http://localhost/#/sign-in",
    authStatus: { methods: [], token_signin_enabled: false },
    props: { error: "control plane starting", onRetry: async () => {} },
    fetchImpl: noFetch,
  });
  assert.match(document.querySelector('[role="alert"]').textContent, /control plane starting/);
  assert.doesNotMatch(document.body.textContent, /No way to sign in is turned on/);
});

test("SignIn holds the GitHub action's place with a skeleton while it checks an invite, then explains a bad one", { timeout: 30000 }, async context => {
  let answer;
  await mountSignIn(context, {
    url: "http://localhost/#/invite#minv_expired",
    authStatus: { methods: ["github"], token_signin_enabled: false },
    fetchImpl: () => new Promise(resolve => { answer = resolve; }),
  });
  const busy = document.querySelector('[aria-busy="true"][role="status"]');
  assert.ok(busy, "a busy region while the invite is checked");
  assert.match(busy.textContent, /Checking your invite link/);
  assert.ok(busy.querySelector('[data-slot="skeleton"]'), "drawn with the Skeleton primitive");
  assert.equal(githubLink(), null, "no button until the invite is known");

  await act(async () => answer({ ok: false, status: 400, json: async () => ({}) }));
  for (let i = 0; i < 20 && !document.querySelector('[role="alert"]'); i++) await act(() => new Promise(resolve => setTimeout(resolve, 10)));
  assert.equal(document.querySelector('[aria-busy="true"]'), null);
  assert.ok(document.querySelector('[role="alert"]'), "a failed invite says so");
  assert.ok(githubLink(), "and GitHub is offered again");
});

// The screen is drawn from components/ui and the tokens alone, so none of the
// class names its old styles.css block defined may come back, and no colour or
// length may be written into it by hand.
test("the sign-in screen uses none of its old classes and no raw colour or size", async () => {
  const source = await readFile(new URL("./sign-in.jsx", import.meta.url), "utf8");
  const styles = await readFile(new URL("./styles.css", import.meta.url), "utf8");
  const retired = ["sign-in", "sign-in-figure", "sign-in-card", "sign-in-oauth-btn", "sign-in-invite", "sign-in-divider", "sign-in-hint", "field-label", "field-control", "field-hint", "form-error", "page-error", "state-working"];
  const classes = [...source.matchAll(/className=(?:"([^"]*)"|\{[^}]*?"([^"]*)")/g)].flatMap(match => (match[1] ?? match[2]).split(/\s+/));
  for (const name of retired) assert.ok(!classes.includes(name), `sign-in.jsx uses the retired class ${name}`);
  assert.doesNotMatch(styles, /\.sign-in/, "styles.css has no sign-in block");
  assert.doesNotMatch(source, /components\/legacy/, "no legacy primitives");
  const code = source.replace(/\/\/.*$/gm, "");
  for (const [pattern, what] of [
    [/#[0-9a-f]{3,8}\b/i, "a hex colour"],
    [/\b(?:rgba?|hsla?|oklch|oklab|color-mix)\(/, "a colour function"],
    [/\d(?:px|rem)\b/, "a px or rem length"],
    [/\bstyle=\{/, "an inline style"],
  ]) assert.doesNotMatch(code, pattern, `sign-in.jsx has ${what}`);
});
