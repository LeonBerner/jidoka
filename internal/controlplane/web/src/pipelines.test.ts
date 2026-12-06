import { expect, test } from "vitest";
import type { MessageInitShape } from "@bufbuild/protobuf";

import { agent as agentFile, create, FactoryFileStatus, StepDefinitionSchema } from "./test-fixtures";
import { agentFrontMatter, agentOverridden, durationShort, factoryUpdateLine, groupAgents, pipelinesLine, sortedEntries, stepKind, stepNodePreview } from "@/settings/pipelines/pipelines";

test("factory updates read as a sentence", () => {
  expect(factoryUpdateLine([])).toBe("");
  expect(factoryUpdateLine([{ path: "scripts/publish.sh", status: FactoryFileStatus.OUTDATED }])).toBe("1 factory file is out of date.");
  expect(factoryUpdateLine([{ path: "a", status: FactoryFileStatus.OUTDATED }, { path: "b", status: FactoryFileStatus.MISSING }])).toBe("2 factory files are out of date.");
});

test("pipeline steps distinguish gate, trigger, direct agent, script+agent, and shell steps", () => {
  const step = (fields: MessageInitShape<typeof StepDefinitionSchema>) => create(StepDefinitionSchema, fields);
  const shell = step({ name: "checkout", run: "checkout.sh\n# comment" });
  const agent = step({ name: "implement", run: "jidoka agent implement", agents: [{ name: "implement", harness: "claude" }] });
  const scriptAgent = step({ name: "review", run: "review.sh", scripts: [{ path: "scripts/review.sh", content: "jidoka agent review" }], agents: [{ name: "review", harness: "claude" }] });
  const gate = step({ name: "approve-prod", gate: { message: "Promote to production?\nSecond line", details: "smoke.md" } });
  const trigger = step({ name: "deploy-staging", trigger: { pipeline: "deploy", inputs: { env: "staging", region: "us" } } });

  expect(stepKind(shell)).toBe("shell");
  expect(stepNodePreview(shell)).toBe("checkout.sh");

  expect(stepKind(agent)).toBe("agent");
  expect(stepNodePreview(agent)).toBe("");

  expect(stepKind(scriptAgent)).toBe("script_agent");
  expect(stepNodePreview(scriptAgent)).toBe("");

  expect(stepKind(gate)).toBe("gate");
  expect(stepNodePreview(gate)).toBe("Promote to production?");

  expect(stepKind(trigger)).toBe("trigger");
  expect(stepNodePreview(trigger)).toBe("→ deploy");

  expect(sortedEntries({ z: "1", a: "2" })).toStrictEqual([["a", "2"], ["z", "1"]]);
  expect(sortedEntries(undefined)).toStrictEqual([]);
});

test("durations, front matter, and override detection format cleanly", () => {
  expect(durationShort(0)).toBe("");
  expect(durationShort(undefined)).toBe("");
  expect(durationShort(45000)).toBe("45s");
  expect(durationShort(5 * 60 * 1000)).toBe("5m");
  expect(durationShort(90 * 60 * 1000)).toBe("1h 30m");
  expect(durationShort(60 * 60 * 1000)).toBe("1h");
  expect(agentFrontMatter({ harness: "codex", model: "gpt-5", command: "/opt/codex" })).toBe("harness: codex\nmodel: gpt-5\ncommand: /opt/codex");
  expect(agentFrontMatter({ harness: "claude", model: "", command: "" })).toBe("harness: claude");
  expect(agentOverridden({ harness: "claude", model: "" }, { harness: "claude", model: "" })).toBe(false);
  expect(agentOverridden({ harness: "agy", model: "gemini-4-neon-high" }, { harness: "claude", model: "" })).toBe(true);
  expect(agentOverridden({ harness: "claude", model: "opus" }, { harness: "claude", model: "sonnet" })).toBe(true);
});

test("groupAgents separates reusable roles, collapses identical prompts, groups pipeline-specific agents, and isolates unused agents", () => {
  const agent = (name: string, harness: string, prompt: string, pipelines: string[], model = "") => agentFile({ name, harness, model, prompt, uses: pipelines.map(pipeline => ({ pipeline, step: "work", harness, model })) });

  // Single pipeline keeps active agents flat and separates unused ones.
  const single = groupAgents([
    agent("implement", "claude", "Implement.", ["default"]),
    agent("unused", "codex", "Unused.", []),
  ]);
  expect(single.hasShared).toBe(false);
  expect(single.primary.map(group => group.key)).toStrictEqual(["implement"]);
  expect(single.pipelineGroups).toStrictEqual([]);
  expect(single.unused.map(group => group.key)).toStrictEqual(["unused"]);

  const mixed = groupAgents([
    agent("implement", "claude", "Implement the task.", ["default"]),
    agent("implement-neon", "agy", "  Implement the task.\n", ["neon"], "gemini-4-neon-high"),
    agent("review", "claude", "Review the diff.", ["default", "neon"]),
    agent("writer", "claude", "Write a spec.", ["spec"]),
    agent("scratch", "pi", "Old prompt.", []),
  ]);
  expect(mixed.hasShared).toBe(true);
  expect(mixed.primary.map(group => group.key)).toStrictEqual(["implement", "review"]);
  expect(mixed.primary[0].variants.map(v => v.name)).toStrictEqual(["implement", "implement-neon"]);
  expect(mixed.primary[0].pipelines).toStrictEqual(["default", "neon"]);
  expect(mixed.primary[0].harnesses).toStrictEqual(["claude", "agy"]);
  expect(mixed.pipelineGroups.length).toBe(1);
  expect(mixed.pipelineGroups[0].pipeline).toBe("spec");
  expect(mixed.pipelineGroups[0].groups.map(group => group.key)).toStrictEqual(["writer"]);
  expect(mixed.unused.map(group => group.key)).toStrictEqual(["scratch"]);

  // Multiple pipelines with completely disjoint agents group by pipeline.
  const disjoint = groupAgents([
    agent("coder", "claude", "Code.", ["coding"]),
    agent("writer", "agy", "Write.", ["spec"]),
  ]);
  expect(disjoint.hasShared).toBe(false);
  expect(disjoint.primary).toStrictEqual([]);
  expect(disjoint.pipelineGroups.map(entry => entry.pipeline)).toStrictEqual(["coding", "spec"]);
});

test("the pipelines line counts both, singular and plural", () => {
  expect(pipelinesLine([{}, {}], [{}, {}, {}])).toBe("2 pipelines and 3 agents.");
  expect(pipelinesLine([{}], [{}])).toBe("1 pipeline and 1 agent.");
  expect(pipelinesLine([], [])).toBe("0 pipelines and 0 agents.");
});
