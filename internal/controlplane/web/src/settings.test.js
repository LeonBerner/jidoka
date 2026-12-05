import assert from "node:assert/strict";
import test from "node:test";
import { checkLink, dayLabel, pollLabel, regenerateConsequence, resolveSettingsPage, revokeConsequence, roleLabel, scopeLabel, sentence, settingsPages, tokenKind, tokenKinds, tokenLine, tokenPrefixLabel, validateTokenName } from "./settings.js";

test("the side nav lists one page per topic, overview first", () => {
  assert.deepEqual(settingsPages.map(([page]) => page), ["overview", "projects", "github", "linear", "tokens", "team", "pipelines", "account"]);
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
  assert.equal(pollLabel(60), "Every 1m");
  assert.equal(pollLabel(90), "Every 1m 30s");
  assert.equal(pollLabel(15), "Every 15s");
  assert.equal(pollLabel(0), "");
});

test("regenerating and revoking a token each say what stops working", () => {
  assert.equal(regenerateConsequence({ name: "alice", role: "operator", current: true }), "Your old token stops working. This browser stays signed in.");
  assert.equal(regenerateConsequence({ name: "mac-mini", role: "runner" }), "Its old token stops working, so the runner stops until it has the new one");
  assert.equal(regenerateConsequence({ name: "grafana", role: "operator", scope: "read" }), "Its old token stops working. Whatever uses it needs the new one.");
  assert.equal(revokeConsequence({ name: "alice", role: "operator", current: true }), "This signs you out, and the token can’t be brought back");
  assert.equal(revokeConsequence({ name: "mac-mini", role: "runner" }), "Its runner stops taking jobs, and the token can’t be brought back");
  assert.equal(revokeConsequence({ name: "deploy-bot", role: "operator", scope: "run" }), "Its API and MCP access ends, and the token can’t be brought back");
  assert.equal(revokeConsequence({ name: "octo", role: "operator" }), "Its sign-ins end, and the token can’t be brought back");
});

test("roles, scopes and token counts read as words", () => {
  assert.equal(roleLabel("operator")[0], "Person");
  assert.equal(roleLabel("operator", "run")[0], "Bot");
  assert.equal(roleLabel("operator", "read")[0], "Bot");
  assert.equal(roleLabel("runner")[0], "Runner");
  assert.equal(roleLabel("all")[0], "Person and runner");
  assert.equal(scopeLabel(""), null);
  assert.equal(scopeLabel("run")[0], "Runs jobs");
  assert.equal(scopeLabel("read")[0], "Read only");
  assert.deepEqual(tokenKinds.map(k => k.label), [
    "Person (full access)",
    "Bot that runs jobs (MCP and API)",
    "Bot that reads (MCP and API)",
    "Runner",
  ]);
  for (const kind of tokenKinds) assert.doesNotMatch(`${kind.label} ${kind.hint}`, /[—–]/, "no em or en dashes in copy");
  assert.deepEqual(tokenKind("operator:run"), tokenKinds[1]);
  assert.deepEqual(tokenKind("operator:read"), tokenKinds[2]);
  assert.deepEqual(tokenKind("unknown"), tokenKinds[0]);
  assert.equal(tokenLine([{}, {}]), "2 active tokens.");
  assert.equal(tokenLine([{}, { revoked_at: "2026-11-20T00:00:00Z" }]), "1 active token, 1 revoked.");
  assert.equal(tokenPrefixLabel("mch_ab12"), "mch_ab12…");
  assert.equal(tokenPrefixLabel(""), "No prefix");
  assert.equal(tokenPrefixLabel(undefined), "No prefix");
  assert.deepEqual(validateTokenName("  octo  "), { name: "octo", error: "" });
  assert.deepEqual(validateTokenName("   "), { name: "", error: "" });
  assert.deepEqual(validateTokenName("a/b"), { name: "a/b", error: "Token names cannot contain /." });
  assert.equal(dayLabel("2026-11-20T12:00:00Z"), "Nov 20, 2026");
  assert.equal(dayLabel("nope"), "");
});

test("a Settings address resolves to a page the role may see", () => {
  assert.equal(resolveSettingsPage("projects", "admin"), "projects");
  assert.equal(resolveSettingsPage("projects", "viewer"), "account");
  assert.equal(resolveSettingsPage("nonsense", "admin"), "overview");
  assert.equal(resolveSettingsPage("pipelines", "member"), "pipelines");
});

test("sentence capitalises a server message and ends it with a stop", () => {
  assert.equal(sentence("github rate limit exceeded"), "Github rate limit exceeded.");
  assert.equal(sentence("Already done."), "Already done.");
});
