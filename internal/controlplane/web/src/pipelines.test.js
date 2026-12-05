import assert from "node:assert/strict";
import test from "node:test";
import { testVite } from "./test-vite.js";

// pipelines.ts and the generated enums are TypeScript, so they load through Vite.
const server = await testVite();
const { FactoryFileStatus } = await server.ssrLoadModule("/src/gen/jidoka/v1/pipelines_pb.ts");
const { agentFrontMatter, agentOverridden, durationShort, factoryUpdateLine, groupAgents, pipelinesLine, sortedEntries, stepKind, stepNodePreview } = await server.ssrLoadModule("/src/settings/pipelines/pipelines.ts");

test("factory updates read as a sentence", () => {
  assert.equal(factoryUpdateLine([]), "");
  assert.equal(factoryUpdateLine([{ path: "scripts/publish.sh", status: FactoryFileStatus.OUTDATED }]), "1 factory file is out of date.");
  assert.equal(factoryUpdateLine([{ path: "a", status: FactoryFileStatus.OUTDATED }, { path: "b", status: FactoryFileStatus.MISSING }]), "2 factory files are out of date.");
});

test("pipeline steps distinguish gate, trigger, direct agent, script+agent, and shell steps", () => {
  const step = fields => ({ run: "", scripts: [], agents: [], ...fields });
  const shell = step({ name: "checkout", run: "checkout.sh\n# comment" });
  const agent = step({ name: "implement", run: "jidoka agent implement", agents: [{ name: "implement", harness: "claude" }] });
  const scriptAgent = step({ name: "review", run: "review.sh", scripts: [{ path: "scripts/review.sh", content: "jidoka agent review" }], agents: [{ name: "review", harness: "claude" }] });
  const gate = step({ name: "approve-prod", gate: { message: "Promote to production?\nSecond line", details: "smoke.md" } });
  const trigger = step({ name: "deploy-staging", trigger: { pipeline: "deploy", inputs: { env: "staging", region: "us" } } });

  assert.equal(stepKind(shell), "shell");
  assert.equal(stepNodePreview(shell), "checkout.sh");

  assert.equal(stepKind(agent), "agent");
  assert.equal(stepNodePreview(agent), "");

  assert.equal(stepKind(scriptAgent), "script_agent");
  assert.equal(stepNodePreview(scriptAgent), "");

  assert.equal(stepKind(gate), "gate");
  assert.equal(stepNodePreview(gate), "Promote to production?");

  assert.equal(stepKind(trigger), "trigger");
  assert.equal(stepNodePreview(trigger), "→ deploy");

  assert.deepEqual(sortedEntries({ z: "1", a: "2" }), [["a", "2"], ["z", "1"]]);
  assert.deepEqual(sortedEntries(undefined), []);
});

test("durations, front matter, and override detection format cleanly", () => {
  assert.equal(durationShort(0), "");
  assert.equal(durationShort(undefined), "");
  assert.equal(durationShort(45000), "45s");
  assert.equal(durationShort(5 * 60 * 1000), "5m");
  assert.equal(durationShort(90 * 60 * 1000), "1h 30m");
  assert.equal(durationShort(60 * 60 * 1000), "1h");
  assert.equal(agentFrontMatter({ harness: "codex", model: "gpt-5", command: "/opt/codex" }), "harness: codex\nmodel: gpt-5\ncommand: /opt/codex");
  assert.equal(agentFrontMatter({ harness: "claude", model: "", command: "" }), "harness: claude");
  assert.equal(agentOverridden({ harness: "claude", model: "" }, { harness: "claude", model: "" }), false);
  assert.equal(agentOverridden({ harness: "agy", model: "gemini-4-neon-high" }, { harness: "claude", model: "" }), true);
  assert.equal(agentOverridden({ harness: "claude", model: "opus" }, { harness: "claude", model: "sonnet" }), true);
});

test("groupAgents separates reusable roles, collapses identical prompts, groups pipeline-specific agents, and isolates unused agents", () => {
  const agent = (name, harness, prompt, pipelines, model = "") => ({ name, harness, model, prompt, uses: pipelines.map(pipeline => ({ pipeline, step: "work", harness, model })) });

  // Single pipeline keeps active agents flat and separates unused ones.
  const single = groupAgents([
    agent("implement", "claude", "Implement.", ["default"]),
    agent("unused", "codex", "Unused.", []),
  ]);
  assert.equal(single.hasShared, false);
  assert.deepEqual(single.primary.map(group => group.key), ["implement"]);
  assert.deepEqual(single.pipelineGroups, []);
  assert.deepEqual(single.unused.map(group => group.key), ["unused"]);

  const mixed = groupAgents([
    agent("implement", "claude", "Implement the task.", ["default"]),
    agent("implement-neon", "agy", "  Implement the task.\n", ["neon"], "gemini-4-neon-high"),
    agent("review", "claude", "Review the diff.", ["default", "neon"]),
    agent("writer", "claude", "Write a spec.", ["spec"]),
    agent("scratch", "pi", "Old prompt.", []),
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
    agent("coder", "claude", "Code.", ["coding"]),
    agent("writer", "agy", "Write.", ["spec"]),
  ]);
  assert.equal(disjoint.hasShared, false);
  assert.deepEqual(disjoint.primary, []);
  assert.deepEqual(disjoint.pipelineGroups.map(entry => entry.pipeline), ["coding", "spec"]);
});

test("the pipelines line counts both, singular and plural", () => {
  assert.equal(pipelinesLine([{}, {}], [{}, {}, {}]), "2 pipelines and 3 agents.");
  assert.equal(pipelinesLine([{}], [{}]), "1 pipeline and 1 agent.");
  assert.equal(pipelinesLine([], []), "0 pipelines and 0 agents.");
});
