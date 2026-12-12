import { beforeEach, expect, test, vi } from "vitest";
import React, { type ComponentProps } from "react";
import { SignIn } from "@/sign-in";
import signInSource from "./sign-in.tsx?raw";

import * as c from "./test-fixtures";
import { connectFailure, mockApi } from "./test-api";
import { appStyles } from "./test-files";
import { click, deferred, eventually, found, openApp, query, queryAll, render, setValue, visit } from "./test-dom";
const { AuthMethod } = c;
const githubOnly = { methods: [AuthMethod.GITHUB] };
const tokenOnly = { methods: [AuthMethod.TOKEN] };
const githubAndToken = { methods: [AuthMethod.GITHUB, AuthMethod.TOKEN] };
const noMethods = { methods: [] };

const githubLink = () => queryAll<HTMLAnchorElement>("a").find(link => link.textContent === "Continue with GitHub") || null;
const retryButton = (within: ParentNode) => queryAll<HTMLButtonElement>("button", within).find(button => button.textContent === "Retry") || null;

type SignInProps = ComponentProps<typeof SignIn>;

// A test that serves no calls finds out when the page makes one.
beforeEach(() => { vi.stubGlobal("fetch", async () => { throw new Error("unexpected fetch"); }); });

async function showSignIn(hash: string, authStatus: SignInProps["authStatus"], props: Partial<SignInProps> = {}) {
  visit(hash);
  await render(React.createElement(SignIn, { authStatus, onSignedIn: () => {}, ...props }));
}

test("GitHub OAuth mode hides token input and prepares fragment invites", async () => {
  const api = mockApi().on(c.IdentityService.method.prepareInvite, () => ({ role: c.UserRole.MEMBER, targetHint: "github:alice", startUrl: "/auth/github/start" }));
  await showSignIn("#/invite#minv_secret123", githubOnly);

  // Fragment secret was cleared from URL and sent to the API.
  expect(api.calls(c.IdentityService.method.prepareInvite).map(call => call.request.token)).toStrictEqual(["minv_secret123"]);
  expect(window.location.hash).toBe("#/sign-in");
  expect(document.querySelector("#token"), "token input hidden when token sign-in is off").toBe(null);
  expect(document.body.textContent, "token helper hint hidden when token sign-in is off").not.toMatch(/jidoka token create/);
  const oauthLink = githubLink();
  expect(oauthLink).toBeTruthy();
  expect(found(oauthLink).getAttribute("href")).toBe("/auth/github/start");
  expect(query('[role="status"]').textContent).toMatch(/invited as member/);
});

test("SignIn shows friendly error banners for OAuth denial reasons", async () => {
  await showSignIn("#/sign-in?error=not_invited", githubOnly);
  expect(query('[role="alert"]').textContent).toMatch(/not invited/i);
});

test("SignIn shows token creation helper hint immediately when token sign-in is enabled", async () => {
  await showSignIn("#/sign-in", tokenOnly);
  const input = query<HTMLInputElement>("#token");
  const hint = query(`#${input.getAttribute("aria-describedby")}`);
  expect(input).toBeTruthy();
  expect(hint, "expected token helper hint before any error occurs").toBeTruthy();
  expect(hint.textContent).toMatch(/jidoka token create <name>/);
  expect(document.querySelector('[role="alert"]')).toBe(null);
});

test("SignIn replaces a boot error with a token error that has no Retry button", async () => {
  const session = deferred<void>();
  let retries = 0;
  mockApi().on(c.IdentityService.method.signIn, async () => {
    await session.promise;
    return connectFailure("unauthenticated", "invalid token");
  });
  await showSignIn("#/sign-in", tokenOnly, { error: "boot failed", onRetry: async () => { retries += 1; } });
  const bootAlert = query('[role="alert"]');
  expect(bootAlert.textContent).toMatch(/boot failed/);
  expect(retryButton(bootAlert), "boot error offers Retry").toBeTruthy();

  await setValue(query<HTMLInputElement>("#token"), "bad-token");
  await click(query('button[type="submit"]'));
  expect(document.querySelector('[role="alert"]'), "boot error stays cleared while sign-in is pending").toBe(null);

  session.resolve();
  await eventually(() => query('[role="alert"]'));
  const tokenAlert = query('[role="alert"]');
  expect(tokenAlert, "expected token error banner").toBeTruthy();
  expect(tokenAlert.textContent).toMatch(/not valid/);
  expect(retryButton(tokenAlert), "token error has no Retry button").toBe(null);
  expect(retries).toBe(0);
});

test("App passes boot sign-in status fetch errors to SignIn and recovers on retry", async () => {
  let attempts = 0;
  mockApi().on(c.IdentityService.method.getAuthStatus, () => {
    attempts += 1;
    if (attempts === 1) return connectFailure("unavailable", "control plane starting");
    return c.authStatus({ authenticated: false, methods: githubAndToken.methods });
  });
  await openApp("#/");

  await eventually(() => query("[data-sign-in]"));
  const alert = query('[data-sign-in] [role="alert"]');
  expect(alert, "expected boot error banner on SignIn").toBeTruthy();
  expect(alert.textContent).toMatch(/control plane starting/);

  const retryBtn = retryButton(alert);
  expect(retryBtn, "expected Retry button on boot error banner").toBeTruthy();
  await click(found(retryBtn));
  await eventually(() => expect(githubLink()).toBeTruthy());
  expect(githubLink(), "retry loads updated auth methods").toBeTruthy();
  expect(document.querySelector('[data-sign-in] [role="alert"]'), "boot error clears after successful retry").toBe(null);
});

// The redesign (#28): the first screen a new person sees says what Jidoka is,
// and every way it can fail says what to do next.
test("SignIn carries the identity: the mark, what Jidoka is, the padlock on the page and the way in", async () => {
  await showSignIn("#/sign-in", githubAndToken);
  const main = query("main[data-sign-in]");
  expect(query('[data-slot="brand"]', main).textContent).toBe("Jidoka");
  expect(query("h1", main).textContent).toBe("A job runner for coding agents");
  expect(main.textContent).toMatch(/what is waiting on a person/);
  expect(query('[data-slot="figure"]', main).dataset.ground, "the padlock's plate is the page it sits on").toBe("body");
  expect(found(githubLink()).dataset.slot, "Continue with GitHub is the Button primitive").toBe("button");
  expect(found(githubLink()).className, "GitHub is the one primary action").toMatch(/bg-accent/);
  const tokenButton = found(queryAll<HTMLButtonElement>("button").find(button => button.type === "submit"));
  expect(tokenButton.textContent).toBe("Sign in with token");
  expect(tokenButton.className, "the token button steps back beside GitHub").not.toMatch(/bg-accent/);
});

test("SignIn makes the token button the primary action when it is the only way in", async () => {
  await showSignIn("#/sign-in", tokenOnly);
  expect(githubLink()).toBe(null);
  expect(document.body.textContent).not.toMatch(/Or sign in with a token/);
  const tokenButton = query<HTMLButtonElement>('button[type="submit"]');
  expect(tokenButton.className).toMatch(/bg-accent/);
  expect(tokenButton.disabled, "nothing to send until a token is typed").toBe(true);
});

for (const [code, next] of [
  ["not_invited", /Ask an admin for an invite link/],
  ["oauth_failed", /Continue with GitHub to try again/],
  ["oauth_denied", /Continue with GitHub to try again/],
  ["disabled", /Ask an admin to turn it back on/],
]) {
  test(`SignIn explains the ${code} OAuth failure and says what to do next`, async () => {
    await showSignIn(`#/sign-in?error=${code}`, githubOnly);
    const alert = query('[role="alert"]');
    expect(alert.textContent).toMatch(next);
    expect(alert.dataset.slot).toBe("error-banner");
    expect(retryButton(alert), "an OAuth failure is retried through GitHub, not a Retry button").toBe(null);
    expect(githubLink(), "the way to try again stays beside the error").toBeTruthy();
  });
}

test("SignIn shows the empty state when the control plane has every way in turned off", async () => {
  await showSignIn("#/sign-in", noMethods);
  expect(document.body.textContent).toMatch(/No way to sign in is turned on/);
  expect(document.body.textContent).toMatch(/auth\.github\.enabled/);
  expect(githubLink()).toBe(null);
  expect(document.querySelector("#token")).toBe(null);
});

// While the proxy in front names a person, Jidoka signs in that person or
// nobody: a token would not help, but accepting an invite with GitHub can make
// them a member.
test("App says why the person the proxy named is refused, keeps GitHub and hides the token form", async () => {
  const refusal = "The proxy in front of Jidoka signed you in as mallory@example.com, and no member of this Jidoka has that email.";
  let refused = true;
  mockApi().on(c.IdentityService.method.getAuthStatus, () => c.authStatus({ authenticated: false, methods: [AuthMethod.GITHUB, AuthMethod.TOKEN, AuthMethod.PROXY], proxyRefusal: refused ? refusal : "" }));
  await openApp("#/");

  await eventually(() => query("[data-sign-in]"));
  const alert = query('[data-sign-in] [role="alert"]');
  expect(query("p", alert).textContent).toBe(refusal);
  expect(githubLink(), "an invite is accepted with GitHub").toBeTruthy();
  expect(document.querySelector("#token"), "a token cannot sign in while the proxy names someone").toBe(null);

  refused = false;
  await click(found(retryButton(alert)));
  await eventually(() => expect(document.querySelector('[data-sign-in] [role="alert"]')).toBe(null));
  expect(document.querySelector("#token"), "the token form is back once the proxy names nobody").toBeTruthy();
});

test("SignIn does not claim no way in is on when the proxy's person is refused", async () => {
  await showSignIn("#/sign-in", { methods: [AuthMethod.PROXY] }, { proxyRefusal: "Your Jidoka account is turned off." });
  expect(query('[role="alert"]').textContent).toMatch(/turned off/);
  expect(document.body.textContent).not.toMatch(/No way to sign in is turned on/);
});

test("SignIn does not claim no way in is on while a boot error hides the methods", async () => {
  await showSignIn("#/sign-in", noMethods, { error: "control plane starting", onRetry: async () => {} });
  expect(query('[role="alert"]').textContent).toMatch(/control plane starting/);
  expect(document.body.textContent).not.toMatch(/No way to sign in is turned on/);
});

test("SignIn holds the GitHub action's place with a skeleton while it checks an invite, then explains a bad one", async () => {
  const invite = deferred();
  mockApi().on(c.IdentityService.method.prepareInvite, () => invite.promise);
  await showSignIn("#/invite#minv_expired", githubOnly);
  const busy = query('[aria-busy="true"][role="status"]');
  expect(busy, "a busy region while the invite is checked").toBeTruthy();
  expect(busy.textContent).toMatch(/Checking your invite link/);
  expect(busy.querySelector('[data-slot="skeleton"]'), "drawn with the Skeleton primitive").toBeTruthy();
  expect(githubLink(), "no button until the invite is known").toBe(null);

  invite.resolve(connectFailure("not_found", "that invite link is invalid or has expired"));
  await eventually(() => query('[role="alert"]'));
  expect(document.querySelector('[aria-busy="true"]')).toBe(null);
  expect(document.querySelector('[role="alert"]'), "a failed invite says so").toBeTruthy();
  expect(githubLink(), "and GitHub is offered again").toBeTruthy();
});

// The screen is drawn from components/ui and the tokens alone, so none of the
// class names its old styles.css block defined may come back, and no colour or
// length may be written into it by hand.
test("the sign-in screen uses none of its old classes and no raw colour or size", () => {
  const retired = ["sign-in", "sign-in-figure", "sign-in-card", "sign-in-oauth-btn", "sign-in-invite", "sign-in-divider", "sign-in-hint", "field-label", "field-control", "field-hint", "form-error", "page-error", "state-working"];
  const classes = [...signInSource.matchAll(/className=(?:"([^"]*)"|\{[^}]*?"([^"]*)")/g)].flatMap(match => (match[1] ?? match[2]).split(/\s+/));
  for (const name of retired) expect(!classes.includes(name), `sign-in.tsx uses the retired class ${name}`).toBeTruthy();
  expect(appStyles, "styles.css has no sign-in block").not.toMatch(/\.sign-in/);
  expect(signInSource, "no legacy primitives").not.toMatch(/components\/legacy/);
  const code = signInSource.replace(/\/\/.*$/gm, "");
  for (const [pattern, what] of [
    [/#[0-9a-f]{3,8}\b/i, "a hex colour"],
    [/\b(?:rgba?|hsla?|oklch|oklab|color-mix)\(/, "a colour function"],
    [/\d(?:px|rem)\b/, "a px or rem length"],
    [/\bstyle=\{/, "an inline style"],
  ]) expect(code, `sign-in.tsx has ${what}`).not.toMatch(pattern);
});
