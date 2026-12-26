import { expect, test } from "vitest";
import React, { act } from "react";
import { TokensPage } from "./tokens-page";
import * as c from "@/testing/fixtures";
import { at, apiToken, create, TokenRole, TokenSchema, TokenScope, TokenService } from "@/testing/fixtures";
import { connectFailure, mockApi } from "@/testing/api";
import { buttonNamed, click, eventually, query, queryAll, render, active, deferred, setValue, signedOut, unmount, visit } from "@/testing/dom";

const mount = () => render(React.createElement(TokensPage));
const rows = () => queryAll('table[aria-label="Tokens"] tbody tr[data-token]');

const tokens = [
  apiToken({ name: "build-02", role: TokenRole.RUNNER, prefix: "mch_8d3f", createdAt: "2026-04-02T09:14:00Z", lastUsedAt: "2026-06-01T11:59:53Z" }),
  apiToken({ name: "deploy-bot", role: TokenRole.OPERATOR, scope: TokenScope.RUN, prefix: "mch_c52a", createdAt: "2026-03-11T16:02:00Z" }),
  apiToken({ name: "old-ci", role: TokenRole.OPERATOR, prefix: "mch_0a1c", createdAt: "2025-11-03T12:00:00Z", revokedAt: "2026-02-20T10:15:00Z" }),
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

test("a forge access token names its repositories and its owner, and can only be revoked", async () => {
  mockApi().on(TokenService.method.listTokens, () => ({ tokens: [apiToken({ name: "helper", role: TokenRole.FORGE, owner: "octo", forgeRead: ["acme/api", "acme/web"] }), tokens[0]] }));
  await mount();
  await eventually(() => expect(rows().length).toBe(2));
  const [helper, runner] = rows();
  expect(queryAll("[data-slot=badge]", helper).map(badge => badge.textContent)).toStrictEqual(["Forge access"]);
  expect(helper.textContent).toContain("Reads acme/api, acme/web as octo");
  expect(runner.textContent).not.toContain("Reads");
  expect(queryAll("button", helper).map(button => button.getAttribute("aria-label")), "nobody regenerates a token that acts as its owner").toStrictEqual(["Revoke helper"]);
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
  expect(api.writes()).toStrictEqual([["TokenService/RegenerateToken", { name: "build-02" }], ["TokenService/RegenerateToken", { name: "build-02" }], ["TokenService/RevokeToken", { name: "build-02" }]]);
});

test("TokensPage disables sibling inputs and shows spinners during create, regenerate, and revoke", async () => {
  const createToken = deferred<c.CreateTokenResponse>();
  const regenerateToken = deferred<c.RegenerateTokenResponse>();
  const revokeToken = deferred<c.RevokeTokenResponse>();
  const baseToken = c.apiToken({ name: "bot", role: c.TokenRole.OPERATOR, prefix: "mch_abc", createdAt: "2026-11-20T00:00:00Z" });
  let tokens = [baseToken];
  mockApi()
    .on(c.TokenService.method.listTokens, () => ({ tokens }))
    .on(c.TokenService.method.createToken, () => createToken.promise)
    .on(c.TokenService.method.regenerateToken, () => regenerateToken.promise)
    .on(c.TokenService.method.revokeToken, () => revokeToken.promise);

  visit("#/settings/tokens");
  await render(React.createElement(TokensPage));
  await eventually(() => expect(document.querySelectorAll("tr[data-token]").length).toBe(1));

  await click(buttonNamed("New token"));
  await setValue(query<HTMLInputElement>("#token-name"), "ci-bot");
  const createBtn = query<HTMLButtonElement>('[data-token-form] button[type="submit"]');
  await click(createBtn);
  expect(query<HTMLInputElement>("#token-name").disabled, "token name input disabled while creating").toBe(true);
  expect(query<HTMLSelectElement>("#token-role").disabled, "token role select disabled while creating").toBe(true);
  expect(buttonNamed("Cancel", query("[data-token-form]")).disabled).toBe(true);
  expect(query<HTMLButtonElement>('[aria-label="Regenerate bot"]').disabled, "row actions wait while a token is made").toBe(true);
  expect(createBtn.textContent).toMatch(/Creating/);
  expect(createBtn.getAttribute("aria-busy")).toBe("true");
  expect(createBtn.querySelector(".lucide-loader-circle"), "expected spinner on Create token button").toBeTruthy();

  const nextToken = c.apiToken({ name: "ci-bot", role: c.TokenRole.OPERATOR, prefix: "mch_def", createdAt: "2026-11-28T00:00:00Z" });
  tokens = [baseToken, nextToken];
  createToken.resolve(c.create(c.CreateTokenResponseSchema, { secret: "mch_def_secret", token: nextToken, tokens }));
  await eventually(() => expect(document.querySelectorAll("tr[data-token]").length).toBe(2));

  await click(query('[aria-label="Regenerate bot"]'));
  const regenGroup = query('[aria-label="Regenerate bot?"]');
  const regenConfirmBtn = buttonNamed("Regenerate token", regenGroup);
  const regenCancelBtn = buttonNamed("Keep", regenGroup);
  await click(regenConfirmBtn);
  expect(regenCancelBtn.disabled).toBe(true);
  expect(regenConfirmBtn.textContent).toMatch(/Regenerating/);
  expect(regenConfirmBtn.querySelector(".lucide-loader-circle"), "expected spinner on Regenerate confirm button").toBeTruthy();
  regenerateToken.resolve(c.create(c.RegenerateTokenResponseSchema, { secret: "mch_abc2_secret", token: baseToken, tokens }));
  await eventually(() => expect(document.querySelector('[aria-label="Regenerate bot?"]')).toBe(null));

  await click(query('[aria-label="Revoke bot"]'));
  const revokeGroup = query('[aria-label="Revoke bot?"]');
  const revokeConfirmBtn = buttonNamed("Revoke token", revokeGroup);
  const revokeKeepBtn = buttonNamed("Keep", revokeGroup);
  await click(revokeConfirmBtn);
  expect(revokeKeepBtn.disabled).toBe(true);
  expect(revokeConfirmBtn.textContent).toMatch(/Revoking/);
  expect(revokeConfirmBtn.querySelector(".lucide-loader-circle"), "expected spinner on Revoke confirm button").toBeTruthy();
  tokens = [nextToken];
  revokeToken.resolve(c.create(c.RevokeTokenResponseSchema, { tokens }));
  await eventually(() => expect(document.querySelectorAll("tr[data-token]").length).toBe(1));
});

async function tokensWithAFailedRefresh(retry: ReturnType<typeof deferred<c.ListTokensResponse | Response>>) {
  const baseToken = c.apiToken({ name: "bot", role: c.TokenRole.OPERATOR, prefix: "mch_abc", createdAt: "2026-11-20T00:00:00Z" });
  let tokenGetCalls = 0;
  mockApi()
    .on(c.TokenService.method.listTokens, () => {
      tokenGetCalls += 1;
      if (tokenGetCalls === 1) return { tokens: [baseToken] };
      if (tokenGetCalls === 2) return connectFailure("internal", "tokens refresh failed");
      return retry.promise;
    })
    .on(c.TokenService.method.regenerateToken, () => ({ secret: "mch_new_secret", token: baseToken, tokens: [baseToken] }));

  visit("#/settings/tokens");
  await render(React.createElement(TokensPage));
  await eventually(() => expect(document.querySelectorAll("tr[data-token]").length).toBe(1));
  await unmount();

  await render(React.createElement(TokensPage));
  await eventually(() => expect(document.querySelector('[data-slot="error-banner"][role="alert"]')?.textContent || "").toMatch(/Tokens refresh failed\./));
  return query<HTMLButtonElement>('[data-slot="error-banner"] button');
}

test("a write that answers with the list settles a Retry in flight, and the stale error goes with it", async () => {
  const retry = deferred<c.ListTokensResponse | Response>();
  const retryBtn = await tokensWithAFailedRefresh(retry);
  await click(retryBtn);
  expect(retryBtn.disabled).toBe(true);
  expect(retryBtn.textContent).toMatch(/Retrying/);

  await click(query('[aria-label="Regenerate bot"]'));
  const regenGroup = query('[aria-label="Regenerate bot?"]');
  await click(buttonNamed("Regenerate token", regenGroup));
  await eventually(() => expect(document.querySelector("[data-token-secret]")).toBeTruthy());
  await eventually(() => expect(document.querySelector('[data-slot="error-banner"]'), "the list is fresh, so there is nothing left to retry").toBe(null));

  retry.resolve(c.create(c.ListTokensResponseSchema, { tokens: [] }));
  await act(async () => { await Promise.resolve(); });
  expect(document.querySelectorAll("tr[data-token]").length, "the late answer does not replace the list the write returned").toBe(1);
  expect(document.querySelector(".lucide-loader-circle"), "nothing is left spinning").toBe(null);
});

test("a Retry in flight when the person is signed out settles, and shows no error for it", async () => {
  const retry = deferred<c.ListTokensResponse | Response>();
  const retryBtn = await tokensWithAFailedRefresh(retry);
  await click(retryBtn);
  expect(retryBtn.disabled).toBe(true);

  retry.resolve(connectFailure("unauthenticated", "a token is required"));
  await eventually(() => expect(signedOut).toHaveBeenCalledTimes(1));
  await eventually(() => expect(document.querySelector('[data-slot="error-banner"]'), "a sign-out is for the sign-in screen to say").toBe(null));
});
