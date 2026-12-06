import { expect, test } from "vitest";
import React, { act } from "react";
import { createRoot } from "react-dom/client";
import { readFile } from "node:fs/promises";
import { JSDOM } from "jsdom";
import { connectFailure, connectReply, connectRequest, isIdentityCall } from "./test-fixtures.js";
import { srcDir } from "./test-files.js";

import * as c from "./test-fixtures.js";
const { AuthMethod } = c;
const githubOnly = { methods: [AuthMethod.GITHUB] };
const tokenOnly = { methods: [AuthMethod.TOKEN] };
const githubAndToken = { methods: [AuthMethod.GITHUB, AuthMethod.TOKEN] };
const noMethods = { methods: [] };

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
  let root;
  context.onTestFinished(async () => {
    globalThis.IS_REACT_ACT_ENVIRONMENT = true;
    await act(async () => root?.unmount());
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else delete globalThis[name];
    }
  });
  globalThis.IS_REACT_ACT_ENVIRONMENT = false;
  const { SignIn } = await (await import("@/sign-in"));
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
    authStatus: githubOnly,
    fetchImpl: async (url, options = {}) => {
      if (isIdentityCall(url, "PrepareInvite")) {
        preparedTokens.push(connectRequest(url, options).token);
        return connectReply({ role: "USER_ROLE_MEMBER", targetHint: "github:alice", startUrl: "/auth/github/start" });
      }
      throw new Error(`unexpected ${url}`);
    },
  });

  // Fragment secret was cleared from URL and sent to the API.
  expect(preparedTokens).toStrictEqual(["minv_secret123"]);
  expect(window.location.hash).toBe("#/sign-in");
  expect(document.querySelector("#token"), "token input hidden when token sign-in is off").toBe(null);
  expect(document.body.textContent, "token helper hint hidden when token sign-in is off").not.toMatch(/jidoka token create/);
  const oauthLink = githubLink();
  expect(oauthLink).toBeTruthy();
  expect(oauthLink.getAttribute("href")).toBe("/auth/github/start");
  expect(document.querySelector('[role="status"]').textContent).toMatch(/invited as member/);
});

test("SignIn shows friendly error banners for OAuth denial reasons", { timeout: 30000 }, async context => {
  await mountSignIn(context, {
    url: "http://localhost/#/sign-in?error=not_invited",
    authStatus: githubOnly,
    fetchImpl: async () => { throw new Error("unexpected fetch"); },
  });
  expect(document.querySelector('[role="alert"]').textContent).toMatch(/not invited/i);
});

test("SignIn shows token creation helper hint immediately when token sign-in is enabled", { timeout: 30000 }, async context => {
  await mountSignIn(context, {
    url: "http://localhost/#/sign-in",
    authStatus: tokenOnly,
    fetchImpl: async () => { throw new Error("unexpected fetch"); },
  });
  const input = document.querySelector("#token");
  const hint = document.getElementById(input.getAttribute("aria-describedby"));
  expect(input).toBeTruthy();
  expect(hint, "expected token helper hint before any error occurs").toBeTruthy();
  expect(hint.textContent).toMatch(/jidoka token create <name>/);
  expect(document.querySelector('[role="alert"]')).toBe(null);
});

test("SignIn replaces a boot error with a token error that has no Retry button", { timeout: 30000 }, async context => {
  let releaseSession;
  let retries = 0;
  await mountSignIn(context, {
    url: "http://localhost/#/sign-in",
    authStatus: tokenOnly,
    props: { error: "boot failed", onRetry: async () => { retries += 1; } },
    fetchImpl: async (url, options = {}) => {
      if (isIdentityCall(url, "SignIn")) {
        await new Promise(resolve => { releaseSession = resolve; });
        return connectFailure("unauthenticated", "invalid token");
      }
      throw new Error(`unexpected ${url}`);
    },
  });
  const bootAlert = document.querySelector('[role="alert"]');
  expect(bootAlert.textContent).toMatch(/boot failed/);
  expect(retryButton(bootAlert), "boot error offers Retry").toBeTruthy();

  const input = document.querySelector("#token");
  const setValue = Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, "value").set;
  await act(async () => {
    setValue.call(input, "bad-token");
    input.dispatchEvent(new window.Event("input", { bubbles: true }));
  });
  await act(async () => {
    document.querySelector("form").dispatchEvent(new window.Event("submit", { bubbles: true, cancelable: true }));
  });
  expect(document.querySelector('[role="alert"]'), "boot error stays cleared while sign-in is pending").toBe(null);

  await act(async () => { releaseSession(); });
  for (let i = 0; i < 20 && !document.querySelector('[role="alert"]'); i++) {
    await act(() => new Promise(resolve => setTimeout(resolve, 10)));
  }
  const tokenAlert = document.querySelector('[role="alert"]');
  expect(tokenAlert, "expected token error banner").toBeTruthy();
  expect(tokenAlert.textContent).toMatch(/not valid/);
  expect(retryButton(tokenAlert), "token error has no Retry button").toBe(null);
  expect(retries).toBe(0);
});

test("App passes boot sign-in status fetch errors to SignIn and recovers on retry", { timeout: 30000 }, async context => {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/" });
  const previous = new Map();
  for (const name of ["window", "document", "navigator", "localStorage", "Event", "MouseEvent", "HTMLElement", "getComputedStyle", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }
  let attempts = 0;
  globalThis.fetch = async url => {
    if (isIdentityCall(url, "GetAuthStatus")) {
      attempts += 1;
      if (attempts === 1) return connectFailure("unavailable", "control plane starting");
      return c.reply(c.GetAuthStatusResponseSchema, c.authStatus({ authenticated: false, methods: githubAndToken.methods }));
    }
    throw new Error(`unexpected ${url}`);
  };
  let appRoot;
  context.onTestFinished(async () => {
    globalThis.IS_REACT_ACT_ENVIRONMENT = true;
    await act(async () => appRoot?.unmount());
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else delete globalThis[name];
    }
  });
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;
  const loaded = await (await import("@/main"));
  appRoot = loaded.appRoot;

  for (let i = 0; i < 40 && !document.querySelector("[data-sign-in]"); i++) {
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }
  const alert = document.querySelector('[data-sign-in] [role="alert"]');
  expect(alert, "expected boot error banner on SignIn").toBeTruthy();
  expect(alert.textContent).toMatch(/control plane starting/);

  const retryBtn = retryButton(alert);
  expect(retryBtn, "expected Retry button on boot error banner").toBeTruthy();
  await act(async () => retryBtn.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })));
  for (let i = 0; i < 40 && !githubLink(); i++) {
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }
  expect(githubLink(), "retry loads updated auth methods").toBeTruthy();
  expect(document.querySelector('[data-sign-in] [role="alert"]'), "boot error clears after successful retry").toBe(null);
});

// The redesign (#28): the first screen a new person sees says what Jidoka is,
// and every way it can fail says what to do next.
const noFetch = async () => { throw new Error("unexpected fetch"); };

test("SignIn carries the identity: the mark, what Jidoka is, the padlock on the page and the way in", { timeout: 30000 }, async context => {
  await mountSignIn(context, { url: "http://localhost/#/sign-in", authStatus: githubAndToken, fetchImpl: noFetch });
  const main = document.querySelector("main[data-sign-in]");
  expect(main.querySelector('[data-slot="brand"]').textContent).toBe("Jidoka");
  expect(main.querySelector("h1").textContent).toBe("A job runner for coding agents");
  expect(main.textContent).toMatch(/what is waiting on a person/);
  expect(main.querySelector('[data-slot="figure"]').dataset.ground, "the padlock's plate is the page it sits on").toBe("body");
  expect(githubLink().dataset.slot, "Continue with GitHub is the Button primitive").toBe("button");
  expect(githubLink().className, "GitHub is the one primary action").toMatch(/bg-accent/);
  const tokenButton = [...document.querySelectorAll("button")].find(button => button.type === "submit");
  expect(tokenButton.textContent).toBe("Sign in with token");
  expect(tokenButton.className, "the token button steps back beside GitHub").not.toMatch(/bg-accent/);
});

test("SignIn makes the token button the primary action when it is the only way in", { timeout: 30000 }, async context => {
  await mountSignIn(context, { url: "http://localhost/#/sign-in", authStatus: tokenOnly, fetchImpl: noFetch });
  expect(githubLink()).toBe(null);
  expect(document.body.textContent).not.toMatch(/Or sign in with a token/);
  const tokenButton = document.querySelector('button[type="submit"]');
  expect(tokenButton.className).toMatch(/bg-accent/);
  expect(tokenButton.disabled, "nothing to send until a token is typed").toBe(true);
});

for (const [code, next] of [
  ["not_invited", /Ask an admin for an invite link/],
  ["oauth_failed", /Continue with GitHub to try again/],
  ["oauth_denied", /Continue with GitHub to try again/],
  ["disabled", /Ask an admin to turn it back on/],
]) {
  test(`SignIn explains the ${code} OAuth failure and says what to do next`, { timeout: 30000 }, async context => {
    await mountSignIn(context, { url: `http://localhost/#/sign-in?error=${code}`, authStatus: githubOnly, fetchImpl: noFetch });
    const alert = document.querySelector('[role="alert"]');
    expect(alert.textContent).toMatch(next);
    expect(alert.dataset.slot).toBe("error-banner");
    expect(retryButton(alert), "an OAuth failure is retried through GitHub, not a Retry button").toBe(null);
    expect(githubLink(), "the way to try again stays beside the error").toBeTruthy();
  });
}

test("SignIn shows the empty state when the control plane has every way in turned off", { timeout: 30000 }, async context => {
  await mountSignIn(context, { url: "http://localhost/#/sign-in", authStatus: noMethods, fetchImpl: noFetch });
  expect(document.body.textContent).toMatch(/No way to sign in is turned on/);
  expect(document.body.textContent).toMatch(/auth\.github\.enabled/);
  expect(githubLink()).toBe(null);
  expect(document.querySelector("#token")).toBe(null);
});

test("SignIn does not claim no way in is on while a boot error hides the methods", { timeout: 30000 }, async context => {
  await mountSignIn(context, {
    url: "http://localhost/#/sign-in",
    authStatus: noMethods,
    props: { error: "control plane starting", onRetry: async () => {} },
    fetchImpl: noFetch,
  });
  expect(document.querySelector('[role="alert"]').textContent).toMatch(/control plane starting/);
  expect(document.body.textContent).not.toMatch(/No way to sign in is turned on/);
});

test("SignIn holds the GitHub action's place with a skeleton while it checks an invite, then explains a bad one", { timeout: 30000 }, async context => {
  let answer;
  await mountSignIn(context, {
    url: "http://localhost/#/invite#minv_expired",
    authStatus: githubOnly,
    fetchImpl: () => new Promise(resolve => { answer = resolve; }),
  });
  const busy = document.querySelector('[aria-busy="true"][role="status"]');
  expect(busy, "a busy region while the invite is checked").toBeTruthy();
  expect(busy.textContent).toMatch(/Checking your invite link/);
  expect(busy.querySelector('[data-slot="skeleton"]'), "drawn with the Skeleton primitive").toBeTruthy();
  expect(githubLink(), "no button until the invite is known").toBe(null);

  await act(async () => answer(connectFailure("not_found", "that invite link is invalid or has expired")));
  for (let i = 0; i < 20 && !document.querySelector('[role="alert"]'); i++) await act(() => new Promise(resolve => setTimeout(resolve, 10)));
  expect(document.querySelector('[aria-busy="true"]')).toBe(null);
  expect(document.querySelector('[role="alert"]'), "a failed invite says so").toBeTruthy();
  expect(githubLink(), "and GitHub is offered again").toBeTruthy();
});

// The screen is drawn from components/ui and the tokens alone, so none of the
// class names its old styles.css block defined may come back, and no colour or
// length may be written into it by hand.
test("the sign-in screen uses none of its old classes and no raw colour or size", async () => {
  const source = await readFile(new URL("./sign-in.tsx", srcDir), "utf8");
  const styles = await readFile(new URL("./styles.css", srcDir), "utf8");
  const retired = ["sign-in", "sign-in-figure", "sign-in-card", "sign-in-oauth-btn", "sign-in-invite", "sign-in-divider", "sign-in-hint", "field-label", "field-control", "field-hint", "form-error", "page-error", "state-working"];
  const classes = [...source.matchAll(/className=(?:"([^"]*)"|\{[^}]*?"([^"]*)")/g)].flatMap(match => (match[1] ?? match[2]).split(/\s+/));
  for (const name of retired) expect(!classes.includes(name), `sign-in.tsx uses the retired class ${name}`).toBeTruthy();
  expect(styles, "styles.css has no sign-in block").not.toMatch(/\.sign-in/);
  expect(source, "no legacy primitives").not.toMatch(/components\/legacy/);
  const code = source.replace(/\/\/.*$/gm, "");
  for (const [pattern, what] of [
    [/#[0-9a-f]{3,8}\b/i, "a hex colour"],
    [/\b(?:rgba?|hsla?|oklch|oklab|color-mix)\(/, "a colour function"],
    [/\d(?:px|rem)\b/, "a px or rem length"],
    [/\bstyle=\{/, "an inline style"],
  ]) expect(code, `sign-in.tsx has ${what}`).not.toMatch(pattern);
});
