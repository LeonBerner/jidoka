import assert from "node:assert/strict";
import test from "node:test";
import { agentFrontMatter, agentOverridden, agentUses, checkLink, dayLabel, durationShort, factoryUpdateLine, groupAgents, pipelinesLine, pollLabel, regenerateConsequence, resolveSettingsPage, revokeConsequence, roleLabel, scopeLabel, sentence, settingsPageOnTokens, settingsPages, sortedEntries, stepKind, stepNodePreview, stepShellPreview, tokenKind, tokenKinds, tokenLine, tokenPrefixLabel, validateTokenName } from "./settings.js";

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

test("factory updates read as a sentence", () => {
  assert.equal(factoryUpdateLine([]), "");
  assert.equal(factoryUpdateLine([{ path: "scripts/publish.sh", status: "outdated" }]), "1 factory file is out of date.");
  assert.equal(factoryUpdateLine([{ path: "a", status: "outdated" }, { path: "b", status: "missing" }]), "2 factory files are out of date.");
});

test("preset steps distinguish gate, trigger, direct agent, script+agent, and shell steps", () => {
  const shell = { name: "checkout", run: "checkout.sh\n# comment", agents: [] };
  const agent = { name: "implement", run: "jidoka agent implement", agents: [{ name: "implement", harness: "claude" }] };
  const scriptAgent = { name: "review", run: "review.sh", scripts: [{ path: "scripts/review.sh", content: "jidoka agent review" }], agents: [{ name: "review", harness: "claude" }] };
  const gate = { name: "approve-prod", gate: { message: "Promote to production?\nSecond line", timeout_millis: 86400000, details: "smoke.md" }, agents: [] };
  const trigger = { name: "deploy-staging", trigger: { pipeline: "deploy", vars: { env: "staging", region: "us" } }, agents: [] };
  
  assert.equal(stepKind(shell), "shell");
  assert.equal(stepShellPreview(shell), "checkout.sh");
  assert.equal(stepNodePreview(shell), "checkout.sh");

  assert.equal(stepKind(agent), "agent");
  assert.equal(stepShellPreview(agent), "");
  assert.equal(stepNodePreview(agent), "");

  assert.equal(stepKind(scriptAgent), "script_agent");
  assert.equal(stepShellPreview(scriptAgent), "");
  assert.equal(stepNodePreview(scriptAgent), "");

  assert.equal(stepKind(gate), "gate");
  assert.equal(stepShellPreview(gate), "");
  assert.equal(stepNodePreview(gate), "Promote to production?");

  assert.equal(stepKind(trigger), "trigger");
  assert.equal(stepShellPreview(trigger), "");
  assert.equal(stepNodePreview(trigger), "→ deploy");

  assert.deepEqual(sortedEntries({ z: "1", a: "2" }), [["a", "2"], ["z", "1"]]);
  assert.deepEqual(sortedEntries(null), []);
});

test("durations, front matter, and override detection format cleanly", () => {
  assert.equal(durationShort(0), "");
  assert.equal(durationShort(45000), "45s");
  assert.equal(durationShort(5 * 60 * 1000), "5m");
  assert.equal(durationShort(90 * 60 * 1000), "1h 30m");
  assert.equal(durationShort(60 * 60 * 1000), "1h");
  assert.equal(agentFrontMatter({ harness: "codex", model: "gpt-5", command: "/opt/codex" }), "harness: codex\nmodel: gpt-5\ncommand: /opt/codex");
  assert.equal(agentFrontMatter({ harness: "claude" }), "harness: claude");
  assert.equal(agentOverridden({ harness: "claude", model: "" }, { harness: "claude", model: "" }), false);
  assert.equal(agentOverridden({ harness: "agy", model: "gemini-4-neon-high" }, { harness: "claude", model: "" }), true);
  assert.equal(agentOverridden({ harness: "claude", model: "opus" }, { harness: "claude", model: "sonnet" }), true);
});

test("groupAgents separates reusable roles, collapses identical prompts, groups pipeline-specific agents, and isolates unused agents", () => {
  // Single pipeline keeps active agents flat and separates unused ones.
  const single = groupAgents([
    { name: "implement", harness: "claude", prompt: "Implement.", pipelines: ["default"] },
    { name: "unused", harness: "codex", prompt: "Unused.", pipelines: [] },
  ]);
  assert.equal(single.hasShared, false);
  assert.deepEqual(single.primary.map(group => group.key), ["implement"]);
  assert.deepEqual(single.pipelineGroups, []);
  assert.deepEqual(single.unused.map(group => group.key), ["unused"]);

  // Shared roles, duplicate-prompt variants, pipeline-specific agents, and unused agents .
  const mixed = groupAgents([
    { name: "implement", harness: "claude", prompt: "Implement the task.", pipelines: ["default"] },
    { name: "implement-neon", harness: "agy", model: "gemini-4-neon-high", prompt: "  Implement the task.\n", pipelines: ["neon"] },
    { name: "review", harness: "claude", prompt: "Review the diff.", pipelines: ["default", "neon"] },
    { name: "writer", harness: "claude", prompt: "Write a spec.", pipelines: ["spec"] },
    { name: "scratch", harness: "pi", prompt: "Old prompt.", pipelines: [] },
  ]);
  assert.equal(mixed.hasShared, true);
  assert.deepEqual(mixed.primary.map(group => group.key), ["implement", "review"]);
  assert.deepEqual(mixed.primary[0].variants.map(v => v.name), ["implement", "implement-neon"]);
  assert.deepEqual(mixed.primary[0].pipelines, ["default", "neon"]);
  assert.deepEqual(mixed.primary[0].harnesses, ["claude", "agy"]);
  assert.equal(mixed.pipelineGroups.length, 1);
  assert.equal(mixed.pipelineGroups[0].pipeline, "spec");
  assert.deepEqual(mixed.pipelineGroups[0].groups.map(group => group.key), ["writer"]);
  assert.deepEqual(mixed.unused.map(group => group.key), ["scratch"]);

  // Multiple pipelines with completely disjoint agents group by pipeline.
  const disjoint = groupAgents([
    { name: "coder", harness: "claude", prompt: "Code.", pipelines: ["coding"] },
    { name: "writer", harness: "agy", prompt: "Write.", pipelines: ["spec"] },
  ]);
  assert.equal(disjoint.hasShared, false);
  assert.deepEqual(disjoint.primary, []);
  assert.deepEqual(disjoint.pipelineGroups.map(entry => entry.pipeline), ["coding", "spec"]);
});

test("an agent's uses are its own, or one per pipeline it is in when the server sent none", () => {
  const sent = { name: "review", harness: "claude", uses: [{ pipeline: "reviewed", step: "review", harness: "codex", model: "gpt-5" }], pipelines: ["reviewed"] };
  assert.deepEqual(agentUses(sent), sent.uses);
  assert.deepEqual(agentUses({ name: "write", harness: "agy", pipelines: ["spec"] }), [{ pipeline: "spec", step: "", harness: "agy", model: "" }]);
  assert.deepEqual(agentUses({ name: "idle", harness: "pi" }), []);
});

test("the pipelines line counts both, singular and plural", () => {
  assert.equal(pipelinesLine([{}, {}], [{}, {}, {}]), "2 pipelines and 3 agents.");
  assert.equal(pipelinesLine([{}], [{}]), "1 pipeline and 1 agent.");
  assert.equal(pipelinesLine(), "0 pipelines and 0 agents.");
});

test("a Settings address resolves to a page the role may see, and which pages are on the tokens", () => {
  assert.equal(resolveSettingsPage("projects", "admin"), "projects");
  assert.equal(resolveSettingsPage("projects", "viewer"), "account");
  assert.equal(resolveSettingsPage("nonsense", "admin"), "overview");
  assert.equal(resolveSettingsPage("pipelines", "member"), "pipelines");
  assert.equal(settingsPageOnTokens("overview"), true);
  assert.equal(settingsPageOnTokens("projects", "admin"), true);
  assert.equal(settingsPageOnTokens("projects", "viewer"), true, "a viewer lands on My Account, which is on the tokens");
  assert.equal(settingsPageOnTokens("team"), true);
  assert.equal(settingsPageOnTokens("team", "member"), true, "a member lands on My Account");
  assert.equal(settingsPageOnTokens("github"), true);
  assert.equal(settingsPageOnTokens("linear"), true);
  assert.equal(settingsPageOnTokens("tokens"), true);
  assert.equal(settingsPageOnTokens(undefined, "admin"), true, "the default admin page is the overview");
});

test("sentence capitalises a server message and ends it with a stop", () => {
  assert.equal(sentence("github rate limit exceeded"), "Github rate limit exceeded.");
  assert.equal(sentence("Already done."), "Already done.");
});
