import { expect, test } from "vitest";
import { durationFromMs } from "@bufbuild/protobuf/wkt";
import { apiToken, at, TokenRole, TokenScope, UserRole } from "./test-fixtures";

import { checkLink, dayLabel, pollLabel, regenerateConsequence, resolveSettingsPage, revokeConsequence, roleLabel, scopeLabel, sentence, settingsPages, tokenKind, tokenKinds, tokenLine, tokenPrefixLabel, validateTokenName, visibleSettingsPages } from "@/settings";

const seconds = (count: number) => durationFromMs(count * 1000);

test("the side nav lists one page per topic, overview first", () => {
  expect(settingsPages.map(([page]) => page)).toStrictEqual(["overview", "projects", "github", "linear", "tokens", "team", "account"]);
});

test("a person who is not an admin sees only the pages that are theirs", () => {
  expect(visibleSettingsPages(UserRole.ADMIN)).toBe(settingsPages);
  for (const role of [UserRole.MEMBER, UserRole.VIEWER]) expect(visibleSettingsPages(role).map(([page]) => page)).toStrictEqual(["account"]);
});

test("a setup check links to the page that holds more about it", () => {
  expect(checkLink("GitHub")).toStrictEqual(["#/settings/github", "Open GitHub settings"]);
  expect(checkLink("GitHub Issues")).toStrictEqual(["#/settings/github", "Open GitHub settings"]);
  expect(checkLink("Projects")).toStrictEqual(["#/settings/projects", "Open Projects settings"]);
  expect(checkLink("Agents"), "the factory has pages of its own").toStrictEqual(["#/agents", "Open Agents"]);
  expect(checkLink("Factory")).toStrictEqual(["#/pipelines", "Open Pipelines"]);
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
  expect(revokeConsequence(apiToken({ name: "octo", role: OPERATOR }))).toBe("Its sign-ins end, and the token can’t be brought back");
});

test("roles, scopes and token counts read as words", () => {
  // The server gives every non-runner token a scope, and full access is FULL.
  expect(roleLabel(TokenRole.OPERATOR, TokenScope.FULL)[0]).toBe("Person");
  expect(roleLabel(TokenRole.OPERATOR, TokenScope.RUN)[0]).toBe("Bot");
  expect(roleLabel(TokenRole.OPERATOR, TokenScope.READ)[0]).toBe("Bot");
  expect(roleLabel(TokenRole.RUNNER)[0]).toBe("Runner");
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

test("a Settings address resolves to a page the role may see", () => {
  expect(resolveSettingsPage("projects", UserRole.ADMIN)).toBe("projects");
  expect(resolveSettingsPage("projects", UserRole.VIEWER)).toBe("account");
  expect(resolveSettingsPage("nonsense", UserRole.ADMIN)).toBe("overview");
  expect(resolveSettingsPage("account", UserRole.MEMBER)).toBe("account");
  expect(resolveSettingsPage("pipelines", UserRole.ADMIN), "pipelines moved to the Factory").toBe("overview");
});

test("sentence capitalises a server message and ends it with a stop", () => {
  expect(sentence("github rate limit exceeded")).toBe("Github rate limit exceeded.");
  expect(sentence("Already done.")).toBe("Already done.");
});
