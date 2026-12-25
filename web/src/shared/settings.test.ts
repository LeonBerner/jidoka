import { expect, test } from "vitest";
import { durationFromMs } from "@bufbuild/protobuf/wkt";
import { apiToken, at, TokenRole, TokenScope, UserRole } from "@/testing/fixtures";

import { checkLink, dayLabel, defaultSettingsPage, openSettingsPages, pollLabel, regenerateConsequence, resolveSettingsPage, revokeConsequence, roleLabel, scopeLabel, sentence, settingsPages, settingsTopic, tokenKind, tokenKinds, tokenLine, tokenPrefixLabel, validateTokenName, visibleSettingsPages } from "./settings";

const seconds = (count: number) => durationFromMs(count * 1000);

test("Settings has five pages, and an admin opens it on Projects", () => {
  expect(settingsPages.map(({ label }) => label)).toStrictEqual(["Projects", "Integrations", "Team", "Tokens", "My account"]);
  expect(defaultSettingsPage(UserRole.ADMIN)).toBe("projects");
});

test("a person who is not an admin sees only My account, and opens Settings on it", () => {
  expect(visibleSettingsPages(UserRole.ADMIN)).toStrictEqual(settingsPages);
  for (const role of [UserRole.MEMBER, UserRole.VIEWER]) {
    expect(visibleSettingsPages(role).map(({ page }) => page)).toStrictEqual(["account"]);
    expect(openSettingsPages(role).map(({ page }) => page), "nor the pages under Integrations").toStrictEqual(["account"]);
    expect(defaultSettingsPage(role)).toBe("account");
  }
});

test("GitHub and Linear are pages under Integrations", () => {
  expect(openSettingsPages(UserRole.ADMIN).filter(({ page }) => settingsTopic(page) !== page).map(({ page, label }) => [page, label])).toStrictEqual([
    ["integrations/github", "GitHub"],
    ["integrations/linear", "Linear"],
  ]);
  expect(settingsTopic("integrations/github")).toBe("integrations");
  expect(settingsTopic("team")).toBe("team");
});

test("a setup check links to the page that holds more about it", () => {
  expect(checkLink("GitHub")).toStrictEqual(["#/settings/integrations/github", "Open GitHub settings"]);
  expect(checkLink("GitHub Issues")).toStrictEqual(["#/settings/integrations/github", "Open GitHub settings"]);
  expect(checkLink("Linear")).toStrictEqual(["#/settings/integrations/linear", "Open Linear settings"]);
  expect(checkLink("git.acme.dev"), "a Forgejo's check is named for its host, and its card is on Integrations").toStrictEqual(["#/settings/integrations", "Open Integrations"]);
  expect(checkLink("OpenTelemetry")).toStrictEqual(["#/settings/integrations", "Open Integrations"]);
  expect(checkLink("Projects")).toStrictEqual(["#/settings/projects", "Open Projects settings"]);
  expect(checkLink("Agents"), "the factory has pages of its own").toStrictEqual(["#/agents", "Open Agents"]);
  expect(checkLink("Factory"), "out-of-date factory files are a notice on Pipelines").toStrictEqual(["#/pipelines", "Open Pipelines"]);
  expect(checkLink("Runner"), "runners have a page of their own").toStrictEqual(["#/runners", "Open Runners"]);
  expect(checkLink("Unknown")).toStrictEqual(["", ""]);
});

test("the poll interval reads in minutes and seconds", () => {
  expect(pollLabel(seconds(60))).toBe("Every 1m");
  expect(pollLabel(seconds(90))).toBe("Every 1m 30s");
  expect(pollLabel(seconds(15))).toBe("Every 15s");
  expect(pollLabel(seconds(0))).toBe("");
  expect(pollLabel(undefined)).toBe("");
});

test("regenerating and revoking a token each say what stops working", () => {
  const { OPERATOR, RUNNER } = TokenRole;
  expect(regenerateConsequence(apiToken({ name: "alice", role: OPERATOR, current: true }))).toBe("Your old token stops working. This browser stays signed in.");
  expect(regenerateConsequence(apiToken({ name: "mac-mini", role: RUNNER }))).toBe("Its old token stops working, so the runner stops until it has the new one");
  expect(regenerateConsequence(apiToken({ name: "grafana", role: OPERATOR, scope: TokenScope.READ }))).toBe("Its old token stops working. Whatever uses it needs the new one.");
  expect(revokeConsequence(apiToken({ name: "alice", role: OPERATOR, current: true }))).toBe("This signs you out, and the token can’t be brought back");
  expect(revokeConsequence(apiToken({ name: "mac-mini", role: RUNNER }))).toBe("Its runner stops taking jobs, and the token can’t be brought back");
  expect(revokeConsequence(apiToken({ name: "deploy-bot", role: OPERATOR, scope: TokenScope.RUN }))).toBe("Its API and MCP access ends, and the token can’t be brought back");
  expect(revokeConsequence(apiToken({ name: "helper", role: TokenRole.FORGE }))).toBe("Its agent can’t read repositories any more, and the token can’t be brought back");
  expect(revokeConsequence(apiToken({ name: "octo", role: OPERATOR }))).toBe("Its sign-ins end, and the token can’t be brought back");
});

test("roles, scopes and token counts read as words", () => {
  expect(roleLabel(TokenRole.OPERATOR, TokenScope.FULL)[0]).toBe("Person");
  expect(roleLabel(TokenRole.OPERATOR, TokenScope.RUN)[0]).toBe("Bot");
  expect(roleLabel(TokenRole.OPERATOR, TokenScope.READ)[0]).toBe("Bot");
  expect(roleLabel(TokenRole.RUNNER)[0]).toBe("Runner");
  expect(roleLabel(TokenRole.FORGE)[0]).toBe("Forge access");
  expect(roleLabel(TokenRole.ANY, TokenScope.FULL)[0]).toBe("Person and runner");
  expect(scopeLabel(TokenScope.FULL)).toBe(null);
  expect(scopeLabel(TokenScope.UNSPECIFIED)).toBe(null);
  expect(scopeLabel(TokenScope.RUN)?.[0]).toBe("Runs jobs");
  expect(scopeLabel(TokenScope.READ)?.[0]).toBe("Read only");
  expect(tokenKinds.map(k => k.label)).toStrictEqual([
    "Person (full access)",
    "Bot that runs jobs (MCP and API)",
    "Bot that reads (MCP and API)",
    "Runner",
  ]);
  for (const kind of tokenKinds) expect(`${kind.label} ${kind.hint}`, "no em or en dashes in copy").not.toMatch(/[—–]/);
  expect(tokenKinds.map(kind => [kind.role, kind.scope])).toStrictEqual([
    [TokenRole.OPERATOR, TokenScope.FULL],
    [TokenRole.OPERATOR, TokenScope.RUN],
    [TokenRole.OPERATOR, TokenScope.READ],
    [TokenRole.RUNNER, TokenScope.UNSPECIFIED],
  ]);
  expect(tokenKind("operator:run")).toStrictEqual(tokenKinds[1]);
  expect(tokenKind("operator:read")).toStrictEqual(tokenKinds[2]);
  expect(tokenKind("unknown")).toStrictEqual(tokenKinds[0]);
  expect(tokenLine([apiToken(), apiToken()])).toBe("2 active tokens.");
  expect(tokenLine([apiToken(), apiToken({ revokedAt: "2026-11-20T00:00:00Z" })])).toBe("1 active token, 1 revoked.");
  expect(tokenPrefixLabel("mch_ab12")).toBe("mch_ab12…");
  expect(tokenPrefixLabel("")).toBe("No prefix");
  expect(validateTokenName("  octo  ")).toStrictEqual({ name: "octo", error: "" });
  expect(validateTokenName("   ")).toStrictEqual({ name: "", error: "" });
  expect(validateTokenName("a/b")).toStrictEqual({ name: "a/b", error: "Token names cannot contain /." });
  expect(dayLabel(at("2026-11-20T12:00:00Z"))).toBe("Nov 20, 2026");
  expect(dayLabel(undefined)).toBe("");
});

test("a Settings address resolves to a page the role may open", () => {
  expect(resolveSettingsPage("projects", UserRole.ADMIN)).toBe("projects");
  expect(resolveSettingsPage("integrations/github", UserRole.ADMIN)).toBe("integrations/github");
  expect(resolveSettingsPage("integrations/github", UserRole.MEMBER)).toBe("account");
  expect(resolveSettingsPage("projects", UserRole.VIEWER)).toBe("account");
  expect(resolveSettingsPage("nonsense", UserRole.ADMIN)).toBe("projects");
  expect(resolveSettingsPage("account", UserRole.MEMBER)).toBe("account");
  for (const gone of ["overview", "github", "linear", "pipelines"]) expect(resolveSettingsPage(gone, UserRole.ADMIN), `${gone} is no page of Settings`).toBe("projects");
});

test("sentence capitalises a server message and ends it with a stop", () => {
  expect(sentence("github rate limit exceeded")).toBe("Github rate limit exceeded.");
  expect(sentence("Already done.")).toBe("Already done.");
});
