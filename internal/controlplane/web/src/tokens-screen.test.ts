// Settings: Tokens as redesigned on the design system (#30): tokens in a
// Table, the one-time secret on the attention tint with a CopyButton,
// regenerating and revoking asked in place with what stops working, loading,
// empty and error states, and nothing drawn outside the tokens.
import { readdir, readFile } from "node:fs/promises";
import { expect, test, type TestContext } from "vitest";
import React, { act } from "react";
import { JSDOM } from "jsdom";
import type { DescMessage, JsonObject, MessageInitShape } from "@bufbuild/protobuf";
import { at, apiToken, connectFailure, connectRequest, create, ListTokensResponseSchema, RegenerateTokenResponseSchema, reply, RevokeTokenResponseSchema, TokenRole, TokenSchema, TokenScope } from "./test-fixtures";
import { srcDir } from "./test-files";
import { query, queryAll } from "./test-dom";


// answer is a reply to a Connect call: the message of a schema, as the control
// plane sends it.
type Routes = Record<string, () => Response>;

const answer = <S extends DescMessage>(schema: S, init: MessageInitShape<S>) => reply(schema, create(schema, init));

async function eventually(check: () => void, attempts = 60) {
  for (let i = 0; i < attempts; i++) {
    try { check(); return; } catch (error) { if (i === attempts - 1) throw error; }
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }
}

// mount renders the Tokens page in a fresh DOM, its API answered by routes,
// which are keyed by procedure ("TokenService/ListTokens"). It records every
// call that changes something, as the procedure and the message it sent.
async function mount(context: TestContext, routes: Routes) {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/settings/tokens", pretendToBeVisual: true });
  const previous = new Map<string, PropertyDescriptor | undefined>();
  for (const global of ["window", "document", "navigator", "HTMLElement", "Event", "KeyboardEvent", "getComputedStyle", "requestAnimationFrame", "cancelAnimationFrame", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(global, Object.getOwnPropertyDescriptor(globalThis, global));
    if (global in dom.window) Object.defineProperty(globalThis, global, { configurable: true, writable: true, value: dom.window[global] });
  }
  const calls: [string, JsonObject][] = [];
  globalThis.fetch = async (url, options = {}) => {
    const procedure = new URL(String(url), "http://localhost").pathname.replace("/api/jidoka.v1.", "");
    if ((options.method || "GET") !== "GET") calls.push([procedure, connectRequest(url, options)]);
    const route = routes[procedure];
    return route ? route() : connectFailure("not_found", `unexpected ${procedure}`);
  };
  Reflect.set(globalThis, "IS_REACT_ACT_ENVIRONMENT", true);
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(query("#root"));
  context.onTestFinished(async () => {
    await act(async () => root.unmount());
    dom.window.close();
    for (const [global, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, global, descriptor);
      else Reflect.deleteProperty(globalThis, global);
    }
  });
  (await (await import("@/settings/use-resource"))).clearSettingsCache();
  const { TokensPage } = await (await import("@/settings/tokens/tokens-page"));
  await act(async () => root.render(React.createElement(TokensPage, { onSignedOut: () => {} })));
  return { calls };
}

const buttonOrNone = (scope: ParentNode, text: string) => queryAll<HTMLButtonElement>("button", scope).find(element => element.textContent === text);
const button = (scope: ParentNode, text: string) => {
  const found = buttonOrNone(scope, text);
  if (!found) throw new Error(`no button says ${text}`);
  return found;
};
const rows = () => queryAll('table[aria-label="Tokens"] tbody tr[data-token]');

const tokens = [
  apiToken({ name: "build-02", role: TokenRole.RUNNER, prefix: "mch_8d3f", createdAt: "2026-04-02T09:14:00Z", lastUsedAt: "2026-06-01T11:59:53Z" }),
  apiToken({ name: "deploy-bot", role: TokenRole.OPERATOR, scope: TokenScope.RUN, prefix: "mch_c52a", createdAt: "2026-03-11T16:02:00Z" }),
  apiToken({ name: "old-ci", role: TokenRole.ANY, prefix: "mch_0a1c", createdAt: "2025-11-03T12:00:00Z", revokedAt: "2026-02-20T10:15:00Z" }),
];

test("tokens are a Table with neutral badges, a mono prefix and when each was made and used", { timeout: 30000 }, async context => {
  await mount(context, { "TokenService/ListTokens": () => answer(ListTokensResponseSchema, { tokens }) });
  await eventually(() => expect(rows().length).toBe(2));
  const heads = queryAll('table[aria-label="Tokens"] thead th').map(head => head.textContent);
  expect(heads).toStrictEqual(["Token", "Prefix", "Created", "Last used", "Actions"]);
  const [runner, bot] = rows();
  expect(query("th[scope=row]", runner).textContent.startsWith("build-02"), "the name heads its row").toBe(true);
  expect(queryAll("[data-slot=badge]", bot).map(badge => badge.textContent)).toStrictEqual(["Bot", "Runs jobs"]);
  expect(document.querySelector('table[aria-label="Tokens"] [data-andon]'), "a role is not a state").toBe(null);
  expect(query("[data-slot=code]", runner).textContent).toBe("mch_8d3f…");
  expect(bot.textContent, "a token never used says so").toMatch(/Never/);
  expect(query<HTMLDetailsElement>("[data-slot=disclosure]").open, "revoked tokens are folded away").toBe(false);
});

test("with no active token the page says what belongs there and keeps New token and the revoked ones", { timeout: 30000 }, async context => {
  await mount(context, { "TokenService/ListTokens": () => answer(ListTokensResponseSchema, { tokens: [tokens[2]] }) });
  await eventually(() => expect(document.querySelector("[data-slot=empty-state]")).toBeTruthy());
  const empty = query("[data-slot=empty-state]");
  expect(query("h2", empty).textContent).toBe("No active tokens");
  expect(empty.textContent).toMatch(/Make one with New token/);
  expect(empty.querySelector("[data-hairline]")).toBe(null);
  expect(button(document, "New token"), "the one action that fills it").toBeTruthy();
  expect(document.querySelector('table[aria-label="Tokens"]')).toBe(null);
  expect(query("[data-settings-sub]").textContent).toMatch(/0 active tokens, 1 revoked/);
  expect(document.querySelector('table[aria-label="Revoked tokens"] tr[data-revoked]')).toBeTruthy();
});

test("tokens that fail to load say why with Retry, and Retry loads them", { timeout: 30000 }, async context => {
  let fail = true;
  await mount(context, {
    "TokenService/ListTokens": () => (fail ? connectFailure("internal", "couldn’t load tokens: the database did not answer") : answer(ListTokensResponseSchema, { tokens })),
  });
  await eventually(() => expect(document.querySelector("[data-slot=error-banner]")).toBeTruthy());
  const banner = query("[data-slot=error-banner]");
  expect(banner.textContent).toMatch(/Couldn’t load tokens: the database did not answer\./);
  expect(document.querySelector("[data-settings-skeleton]"), "an error replaces the skeleton").toBe(null);
  expect(buttonOrNone(document, "New token"), "nothing to add to until the list loads").toBe(undefined);
  fail = false;
  await act(async () => button(banner, "Retry").click());
  await eventually(() => expect(rows().length).toBe(2));
  expect(document.querySelector("[data-slot=error-banner]")).toBe(null);
});

test("a failed regenerate keeps the question open and says why; revoking a token puts its secret away", { timeout: 30000 }, async context => {
  let regenerateFails = true;
  const { calls } = await mount(context, {
    "TokenService/ListTokens": () => answer(ListTokensResponseSchema, { tokens }),
    "TokenService/RegenerateToken": () => (regenerateFails
      ? connectFailure("internal", "the database did not answer")
      : answer(RegenerateTokenResponseSchema, { secret: "mch_9f9f_secret", token: tokens[0], tokens })),
    "TokenService/RevokeToken": () => answer(RevokeTokenResponseSchema, { tokens: tokens.map(token => (token.name === "build-02" ? create(TokenSchema, { ...token, revokedAt: at("2026-06-01T12:00:00Z") }) : token)) }),
  });
  await eventually(() => expect(rows().length).toBe(2));
  await act(async () => query('[aria-label="Regenerate build-02"]').click());
  const question = () => query('[aria-label="Regenerate build-02?"]');
  await act(async () => button(question(), "Regenerate token").click());
  await eventually(() => expect(document.querySelector("[data-slot=error-banner]")?.textContent || "").toMatch(/The database did not answer\./));
  expect(question(), "the question stays, so it can be asked again").toBeTruthy();

  regenerateFails = false;
  await act(async () => button(question(), "Regenerate token").click());
  await eventually(() => expect(document.querySelector("[data-token-secret]")).toBeTruthy());
  expect(document.querySelector("[data-slot=error-banner]"), "a later success clears the error").toBe(null);
  expect(query<HTMLInputElement>('[data-token-secret] input').value).toBe("mch_9f9f_secret");
  expect(document.querySelector('[data-token-secret] [data-slot="copy-status"]'), "the secret has a CopyButton").toBeTruthy();

  await act(async () => query('[aria-label="Revoke build-02"]').click());
  await act(async () => button(query('[aria-label="Revoke build-02?"]'), "Revoke token").click());
  await eventually(() => expect(rows().length).toBe(1));
  expect(document.querySelector("[data-token-secret]"), "a revoked token's secret is no use, so it goes").toBe(null);
  expect(calls).toStrictEqual([
    ["TokenService/RegenerateToken", { name: "build-02" }],
    ["TokenService/RegenerateToken", { name: "build-02" }],
    ["TokenService/RevokeToken", { name: "build-02" }],
  ]);
});

test("Tokens draws on the tokens alone: no legacy class, colour literal or length in its JSX", async () => {
  const folder = "./settings/tokens/";
  const files = (await readdir(new URL(folder, srcDir))).map(name => folder + name);
  const legacy = /\b(?:pill|list|empty|page-note|page-sub|ticket-meta|form-error|panel|field-label|field-control|skeleton|skeleton-[\w-]+|settings-[\w-]+|token-[\w-]+|state-working|text-danger)\b/;
  for (const file of files) {
    const code = (await readFile(new URL(file, srcDir), "utf8")).replace(/\/\/.*$/gm, "").replace(/\{\/\*[\s\S]*?\*\/\}/g, "");
    for (const [, classes] of code.matchAll(/className="([^"]*)"/g)) expect(classes, `${file} uses a legacy class: ${classes}`).not.toMatch(legacy);
    expect(code, `${file} has a colour literal`).not.toMatch(/#[0-9a-f]{3,8}\b|\b(?:rgba?|hsla?|oklch)\(/i);
    expect(code, `${file} has a raw length or an inline style`).not.toMatch(/\d(?:px|rem)\b|style=\{/);
    expect(code, `${file} imports a legacy component`).not.toMatch(/components\/legacy/);
  }
  const styles = await readFile(new URL("./styles.css", srcDir), "utf8");
  expect(styles, "the screen's styles.css block is gone").not.toMatch(/\.token-/);
});
