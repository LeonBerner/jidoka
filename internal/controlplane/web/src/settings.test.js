import assert from "node:assert/strict";
import test from "node:test";
import { contract } from "./test-fixtures.js";
import { testVite } from "./test-vite.js";

const { TokenRole, TokenScope, UserRole, at, apiToken } = await contract();
const { checkLink, dayLabel, pollLabel, regenerateConsequence, resolveSettingsPage, revokeConsequence, roleLabel, scopeLabel, sentence, settingsPages, tokenKind, tokenKinds, tokenLine, tokenPrefixLabel, validateTokenName, visibleSettingsPages } = await (await testVite()).ssrLoadModule("/src/settings.ts");

const seconds = count => ({ seconds: BigInt(count), nanos: 0 });

test("the side nav lists one page per topic, overview first", () => {
  assert.deepEqual(settingsPages.map(([page]) => page), ["overview", "projects", "github", "linear", "tokens", "team", "pipelines", "account"]);
});

test("a person who is not an admin sees only the pages that are theirs", () => {
  assert.equal(visibleSettingsPages(UserRole.ADMIN), settingsPages);
  for (const role of [UserRole.MEMBER, UserRole.VIEWER]) assert.deepEqual(visibleSettingsPages(role).map(([page]) => page), ["pipelines", "account"]);
});

test("a setup check links to the page that holds more about it", () => {
  assert.deepEqual(checkLink("GitHub"), ["#/settings/github", "Open GitHub settings"]);
  assert.deepEqual(checkLink("GitHub Issues"), ["#/settings/github", "Open GitHub settings"]);
  assert.deepEqual(checkLink("Projects"), ["#/settings/projects", "Open Projects settings"]);
  assert.deepEqual(checkLink("Agents"), ["#/settings/pipelines", "Open Agents settings"]);
  assert.deepEqual(checkLink("Factory"), ["#/settings/pipelines", "Open Pipelines and agents"]);
  assert.deepEqual(checkLink("Runner"), ["#/runners", "Open Runners"], "runners have a page of their own");
  assert.deepEqual(checkLink("Unknown"), ["", ""]);
});

test("the poll interval reads in minutes and seconds", () => {
  assert.equal(pollLabel(seconds(60)), "Every 1m");
  assert.equal(pollLabel(seconds(90)), "Every 1m 30s");
  assert.equal(pollLabel(seconds(15)), "Every 15s");
  assert.equal(pollLabel(seconds(0)), "");
  assert.equal(pollLabel(undefined), "");
});

test("regenerating and revoking a token each say what stops working", () => {
  const { OPERATOR, RUNNER } = TokenRole;
  assert.equal(regenerateConsequence(apiToken({ name: "alice", role: OPERATOR, current: true })), "Your old token stops working. This browser stays signed in.");
  assert.equal(regenerateConsequence(apiToken({ name: "mac-mini", role: RUNNER })), "Its old token stops working, so the runner stops until it has the new one");
  assert.equal(regenerateConsequence(apiToken({ name: "grafana", role: OPERATOR, scope: TokenScope.READ })), "Its old token stops working. Whatever uses it needs the new one.");
  assert.equal(revokeConsequence(apiToken({ name: "alice", role: OPERATOR, current: true })), "This signs you out, and the token can’t be brought back");
  assert.equal(revokeConsequence(apiToken({ name: "mac-mini", role: RUNNER })), "Its runner stops taking jobs, and the token can’t be brought back");
  assert.equal(revokeConsequence(apiToken({ name: "deploy-bot", role: OPERATOR, scope: TokenScope.RUN })), "Its API and MCP access ends, and the token can’t be brought back");
  assert.equal(revokeConsequence(apiToken({ name: "octo", role: OPERATOR })), "Its sign-ins end, and the token can’t be brought back");
});

test("roles, scopes and token counts read as words", () => {
  // The server gives every non-runner token a scope, and full access is FULL.
  assert.equal(roleLabel(TokenRole.OPERATOR, TokenScope.FULL)[0], "Person");
  assert.equal(roleLabel(TokenRole.OPERATOR, TokenScope.RUN)[0], "Bot");
  assert.equal(roleLabel(TokenRole.OPERATOR, TokenScope.READ)[0], "Bot");
  assert.equal(roleLabel(TokenRole.RUNNER)[0], "Runner");
  assert.equal(roleLabel(TokenRole.ANY, TokenScope.FULL)[0], "Person and runner");
  assert.equal(scopeLabel(TokenScope.FULL), null);
  assert.equal(scopeLabel(TokenScope.UNSPECIFIED), null);
  assert.equal(scopeLabel(TokenScope.RUN)[0], "Runs jobs");
  assert.equal(scopeLabel(TokenScope.READ)[0], "Read only");
  assert.deepEqual(tokenKinds.map(k => k.label), [
    "Person (full access)",
    "Bot that runs jobs (MCP and API)",
    "Bot that reads (MCP and API)",
    "Runner",
  ]);
  for (const kind of tokenKinds) assert.doesNotMatch(`${kind.label} ${kind.hint}`, /[—–]/, "no em or en dashes in copy");
  assert.deepEqual(tokenKinds.map(kind => [kind.role, kind.scope]), [
    [TokenRole.OPERATOR, TokenScope.FULL],
    [TokenRole.OPERATOR, TokenScope.RUN],
    [TokenRole.OPERATOR, TokenScope.READ],
    [TokenRole.RUNNER, TokenScope.UNSPECIFIED],
  ]);
  assert.deepEqual(tokenKind("operator:run"), tokenKinds[1]);
  assert.deepEqual(tokenKind("operator:read"), tokenKinds[2]);
  assert.deepEqual(tokenKind("unknown"), tokenKinds[0]);
  assert.equal(tokenLine([apiToken(), apiToken()]), "2 active tokens.");
  assert.equal(tokenLine([apiToken(), apiToken({ revokedAt: "2026-11-20T00:00:00Z" })]), "1 active token, 1 revoked.");
  assert.equal(tokenPrefixLabel("mch_ab12"), "mch_ab12…");
  assert.equal(tokenPrefixLabel(""), "No prefix");
  assert.deepEqual(validateTokenName("  octo  "), { name: "octo", error: "" });
  assert.deepEqual(validateTokenName("   "), { name: "", error: "" });
  assert.deepEqual(validateTokenName("a/b"), { name: "a/b", error: "Token names cannot contain /." });
  assert.equal(dayLabel(at("2026-11-20T12:00:00Z")), "Nov 20, 2026");
  assert.equal(dayLabel(undefined), "");
});

test("a Settings address resolves to a page the role may see", () => {
  assert.equal(resolveSettingsPage("projects", UserRole.ADMIN), "projects");
  assert.equal(resolveSettingsPage("projects", UserRole.VIEWER), "account");
  assert.equal(resolveSettingsPage("nonsense", UserRole.ADMIN), "overview");
  assert.equal(resolveSettingsPage("pipelines", UserRole.MEMBER), "pipelines");
});

test("sentence capitalises a server message and ends it with a stop", () => {
  assert.equal(sentence("github rate limit exceeded"), "Github rate limit exceeded.");
  assert.equal(sentence("Already done."), "Already done.");
});
