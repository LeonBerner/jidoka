// Settings: Tokens as redesigned on the design system (#30): tokens in a
// Table, the one-time secret on the attention tint with a CopyButton,
// regenerating and revoking asked in place with what stops working, loading,
// empty and error states, and nothing drawn outside the tokens.
import { beforeEach, expect, test } from "vitest";
import React from "react";
import { clearSettingsCache } from "@/settings/use-resource";
import { TokensPage } from "@/settings/tokens/tokens-page";
import { at, apiToken, create, TokenRole, TokenSchema, TokenScope, TokenService } from "./test-fixtures";
import { connectFailure, mockApi } from "./test-api";
import { appStyles } from "./test-files";
import { buttonNamed, click, eventually, query, queryAll, render } from "./test-dom";

beforeEach(clearSettingsCache);

const mount = () => render(React.createElement(TokensPage, { onSignedOut: () => {} }));
const rows = () => queryAll('table[aria-label="Tokens"] tbody tr[data-token]');

const tokens = [
  apiToken({ name: "build-02", role: TokenRole.RUNNER, prefix: "mch_8d3f", createdAt: "2026-04-02T09:14:00Z", lastUsedAt: "2026-06-01T11:59:53Z" }),
  apiToken({ name: "deploy-bot", role: TokenRole.OPERATOR, scope: TokenScope.RUN, prefix: "mch_c52a", createdAt: "2026-03-11T16:02:00Z" }),
  apiToken({ name: "old-ci", role: TokenRole.ANY, prefix: "mch_0a1c", createdAt: "2025-11-03T12:00:00Z", revokedAt: "2026-02-20T10:15:00Z" }),
];

test("tokens are a Table with neutral badges, a mono prefix and when each was made and used", async () => {
  mockApi().on(TokenService.method.listTokens, () => ({ tokens }));
  await mount();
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

test("with no active token the page says what belongs there and keeps New token and the revoked ones", async () => {
  mockApi().on(TokenService.method.listTokens, () => ({ tokens: [tokens[2]] }));
  await mount();
  await eventually(() => expect(document.querySelector("[data-slot=empty-state]")).toBeTruthy());
  const empty = query("[data-slot=empty-state]");
  expect(query("h2", empty).textContent).toBe("No active tokens");
  expect(empty.textContent).toMatch(/Make one with New token/);
  expect(empty.querySelector("[data-hairline]")).toBe(null);
  expect(buttonNamed("New token"), "the one action that fills it").toBeTruthy();
  expect(document.querySelector('table[aria-label="Tokens"]')).toBe(null);
  expect(query("[data-settings-sub]").textContent).toMatch(/0 active tokens, 1 revoked/);
  expect(document.querySelector('table[aria-label="Revoked tokens"] tr[data-revoked]')).toBeTruthy();
});

test("tokens that fail to load say why with Retry, and Retry loads them", async () => {
  let fail = true;
  mockApi().on(TokenService.method.listTokens, () => (fail ? connectFailure("internal", "couldn’t load tokens: the database did not answer") : { tokens }));
  await mount();
  await eventually(() => expect(document.querySelector("[data-slot=error-banner]")).toBeTruthy());
  const banner = query("[data-slot=error-banner]");
  expect(banner.textContent).toMatch(/Couldn’t load tokens: the database did not answer\./);
  expect(document.querySelector("[data-settings-skeleton]"), "an error replaces the skeleton").toBe(null);
  expect(queryAll("button").find(button => button.textContent === "New token"), "nothing to add to until the list loads").toBe(undefined);
  fail = false;
  await click(buttonNamed("Retry", banner));
  await eventually(() => expect(rows().length).toBe(2));
  expect(document.querySelector("[data-slot=error-banner]")).toBe(null);
});

test("a failed regenerate keeps the question open and says why; revoking a token puts its secret away", async () => {
  let regenerateFails = true;
  const api = mockApi()
    .on(TokenService.method.listTokens, () => ({ tokens }))
    .on(TokenService.method.regenerateToken, () => (regenerateFails
      ? connectFailure("internal", "the database did not answer")
      : { secret: "mch_9f9f_secret", token: tokens[0], tokens }))
    .on(TokenService.method.revokeToken, () => ({ tokens: tokens.map(token => (token.name === "build-02" ? create(TokenSchema, { ...token, revokedAt: at("2026-06-01T12:00:00Z") }) : token)) }));
  await mount();
  await eventually(() => expect(rows().length).toBe(2));
  await click(query('[aria-label="Regenerate build-02"]'));
  const question = () => query('[aria-label="Regenerate build-02?"]');
  await click(buttonNamed("Regenerate token", question()));
  await eventually(() => expect(document.querySelector("[data-slot=error-banner]")?.textContent || "").toMatch(/The database did not answer\./));
  expect(question(), "the question stays, so it can be asked again").toBeTruthy();

  regenerateFails = false;
  await click(buttonNamed("Regenerate token", question()));
  await eventually(() => expect(document.querySelector("[data-token-secret]")).toBeTruthy());
  expect(document.querySelector("[data-slot=error-banner]"), "a later success clears the error").toBe(null);
  expect(query<HTMLInputElement>('[data-token-secret] input').value).toBe("mch_9f9f_secret");
  expect(document.querySelector('[data-token-secret] [data-slot="copy-status"]'), "the secret has a CopyButton").toBeTruthy();

  await click(query('[aria-label="Revoke build-02"]'));
  await click(buttonNamed("Revoke token", query('[aria-label="Revoke build-02?"]')));
  await eventually(() => expect(rows().length).toBe(1));
  expect(document.querySelector("[data-token-secret]"), "a revoked token's secret is no use, so it goes").toBe(null);
  expect(api.writes()).toStrictEqual([["RegenerateToken", { name: "build-02" }], ["RegenerateToken", { name: "build-02" }], ["RevokeToken", { name: "build-02" }]]);
});

test("Tokens draws on the tokens alone: no legacy class, colour literal or length in its JSX", () => {
  const sources = import.meta.glob<string>("./settings/tokens/*.{ts,tsx}", { query: "?raw", import: "default", eager: true });
  const legacy = /\b(?:pill|list|empty|page-note|page-sub|ticket-meta|form-error|panel|field-label|field-control|skeleton|skeleton-[\w-]+|settings-[\w-]+|token-[\w-]+|state-working|text-danger)\b/;
  for (const [file, source] of Object.entries(sources)) {
    const code = source.replace(/\/\/.*$/gm, "").replace(/\{\/\*[\s\S]*?\*\/\}/g, "");
    for (const [, classes] of code.matchAll(/className="([^"]*)"/g)) expect(classes, `${file} uses a legacy class: ${classes}`).not.toMatch(legacy);
    expect(code, `${file} has a colour literal`).not.toMatch(/#[0-9a-f]{3,8}\b|\b(?:rgba?|hsla?|oklch)\(/i);
    expect(code, `${file} has a raw length or an inline style`).not.toMatch(/\d(?:px|rem)\b|style=\{/);
    expect(code, `${file} imports a legacy component`).not.toMatch(/components\/legacy/);
  }
  expect(appStyles, "the screen's styles.css block is gone").not.toMatch(/\.token-/);
});
