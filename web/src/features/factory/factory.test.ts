import { expect, test } from "vitest";
import type { MessageInitShape } from "@bufbuild/protobuf";
import { statsView } from "@/shared/stats";
import { agentFrontMatter, agentOverridden, agentRows, durationShort, factoryUpdateLine, pipelineRows, sortedEntries, stepKind, stepPreview, doneRate } from "./factory";
import * as c from "@/testing/fixtures";
import { agent, create, FactoryFileStatus, listPipelines, pipelineSpec, stats, StepDefinitionSchema } from "@/testing/fixtures";

const totals = (done: number, failed: number, active = 0) => ({ total: done + failed + active, done, failed, active });

test("a pipeline's row is its file, whether it is the default, and how its jobs went", () => {
  const listed = listPipelines({ defaultPipeline: "default", pipelines: [pipelineSpec({ name: "default" }), pipelineSpec({ name: "web" }), pipelineSpec({ name: "docs" }), pipelineSpec({ name: "spike" })] });
  const figures = statsView(stats({
    byPipeline: [
      { name: "default", jobs: totals(85, 12, 4), runTime: 744_000, costUsd: 337.63, hasCost: true, costUnknown: 3 },
      { name: "web", jobs: totals(38, 5), runTime: 61_000, costUsd: 129, hasCost: true },
      { name: "docs", jobs: totals(0, 0, 2), tokens: 9000, costUnknown: 2 },
    ],
  }));
  const rows = pipelineRows(listed, figures);
  expect(rows.map(({ pipeline, file, isDefault, figures: shown }) => [pipeline.name, file, isDefault, shown])).toStrictEqual([
    ["default", "factory/pipelines/default.yaml", true, { jobs: "101", successRate: "88%", costPerJob: "$3.34+", medianRun: "12m 24s" }],
    ["web", "factory/pipelines/web.yaml", false, { jobs: "43", successRate: "88%", costPerJob: "$3.00", medianRun: "1m 1s" }],
    ["docs", "factory/pipelines/docs.yaml", false, { jobs: "2", successRate: "None yet", costPerJob: "Not reported", medianRun: "None yet" }],
    ["spike", "factory/pipelines/spike.yaml", false, { jobs: "0", successRate: "None yet", costPerJob: "None yet", medianRun: "None yet" }],
  ]);
  expect(pipelineRows(listed, undefined).map(row => row.figures), "until GetStats answers a row has no figures").toStrictEqual([undefined, undefined, undefined, undefined]);
});

test("an agent's row names the steps that run it, and adds up how they went on the harness and model each runs it with", () => {
  const implement = agent({ name: "implement", options: { harness: "claude", model: "opus" }, uses: [
    { pipeline: "default", step: "implement", options: { harness: "claude", model: "opus" } },
    { pipeline: "web", step: "implement", options: { harness: "claude", model: "opus" } },
    { pipeline: "neon", step: "implement", options: { harness: "agy", model: "gemini-4-neon-high" } },
    { pipeline: "reviewed", step: "revise", options: { harness: "claude", model: "opus" } },
  ] });
  const review = agent({ name: "review", options: { harness: "codex", model: "gpt-5-codex" }, uses: [{ pipeline: "reviewed", step: "review", options: { harness: "codex", model: "gpt-5-codex" } }] });
  const scratch = agent({ name: "scratch", options: { harness: "pi" } });
  const figures = statsView(stats({
    modelSteps: [
      { step: "implement", harness: "claude", model: "opus", steps: 100, passed: 80, failed: 10, costUsd: 250, hasCost: true },
      { step: "implement", harness: "agy", model: "gemini-4-neon-high", steps: 20, passed: 10, failed: 10, costUsd: 30, hasCost: true, costUnknown: 1 },
      { step: "implement", harness: "codex", model: "gpt-5-codex", steps: 50, passed: 1, failed: 49, costUsd: 999, hasCost: true },
      { step: "review", harness: "codex", model: "gpt-5-codex", steps: 10, passed: 5, failed: 0, costUnknown: 5 },
    ],
  }));
  const rows = agentRows([implement, review, scratch], figures);
  expect(rows.map(({ agent: { name }, file, steps, figures: shown }) => [name, file, steps, shown])).toStrictEqual([
    ["implement", "factory/agents/implement.md", [{ step: "implement", pipelines: ["default", "web", "neon"] }, { step: "revise", pipelines: ["reviewed"] }], { stepSuccess: "82%", costPerStep: "$2.33+" }],
    ["review", "factory/agents/review.md", [{ step: "review", pipelines: ["reviewed"] }], { stepSuccess: "100%", costPerStep: "Not reported" }],
    ["scratch", "factory/agents/scratch.md", [], { stepSuccess: "None yet", costPerStep: "None yet" }],
  ]);
  expect(agentRows([implement], undefined)[0].figures).toBe(undefined);
});

test("factory updates read as a sentence", () => {
  expect(factoryUpdateLine([])).toBe("");
  expect(factoryUpdateLine([{ path: "scripts/publish.sh", status: FactoryFileStatus.OUTDATED }])).toBe("1 factory file is out of date.");
  expect(factoryUpdateLine([{ path: "a", status: FactoryFileStatus.OUTDATED }, { path: "b", status: FactoryFileStatus.MISSING }])).toBe("2 factory files are out of date.");
});

test("pipeline steps distinguish gate, trigger, direct agent, script+agent, and shell steps", () => {
  const step = (fields: MessageInitShape<typeof StepDefinitionSchema>) => create(StepDefinitionSchema, fields);
  const shell = step({ name: "checkout", run: "checkout.sh\n# comment" });
  const direct = step({ name: "implement", run: "jidoka agent implement", agents: [{ name: "implement", options: { harness: "claude" } }] });
  const scriptAgent = step({ name: "review", run: "review.sh", scripts: [{ path: "scripts/review.sh", content: "jidoka agent review" }], agents: [{ name: "review", options: { harness: "claude" } }] });
  const gate = step({ name: "approve-prod", gate: { message: "Promote to production?\nSecond line", details: "smoke.md" } });
  const trigger = step({ name: "deploy-staging", trigger: { pipeline: "deploy", inputs: { env: "staging", region: "us" } } });
  const linked = step({ name: "start-work", trigger: { from: "jobs.json", pipelines: ["default", "careful"], max: 10 } });

  expect([shell, direct, scriptAgent, gate, trigger, linked].map(item => [stepKind(item), stepPreview(item)])).toStrictEqual([
    ["shell", "checkout.sh"],
    ["agent", ""],
    ["script_agent", ""],
    ["gate", "Promote to production?"],
    ["trigger", "→ deploy"],
    ["trigger", "→ default, careful from jobs.json"],
  ]);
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
  expect(agentFrontMatter({ options: { harness: "codex", model: "gpt-5" }, command: "/opt/codex" })).toBe("harness: codex\nmodel: gpt-5\ncommand: /opt/codex");
  expect(agentFrontMatter({ options: { harness: "claude", model: "" }, command: "" })).toBe("harness: claude");
  expect(agentOverridden({ options: { harness: "claude", model: "" } }, { options: { harness: "claude", model: "" } })).toBe(false);
  expect(agentFrontMatter({ options: { harness: "claude", model: "opus", effort: "high", advisor: "fable" }, command: "" })).toBe("harness: claude\nmodel: opus\neffort: high\nadvisor: fable");
  expect(agentOverridden({ options: { harness: "claude", model: "", effort: "low" } }, { options: { harness: "claude", model: "", effort: "high" } })).toBe(true);
  expect(agentOverridden({ options: { harness: "agy", model: "gemini-4-neon-high" } }, { options: { harness: "claude", model: "" } })).toBe(true);
  expect(agentOverridden({ options: { harness: "claude", model: "opus" } }, { options: { harness: "claude", model: "sonnet" } })).toBe(true);
});

test("done rate leaves out jobs still running or waiting at a gate", () => {
  const group = (jobs: NonNullable<Parameters<typeof c.stats>[0]>["jobs"]) => ({ jobs: statsView(c.stats({ jobs })).jobs });
  expect(doneRate(group({ total: 6, active: 2, waiting: 1, done: 2, failed: 1 }))).toBe(2 / 3);
  expect(Number.isNaN(doneRate(group({ total: 2, active: 1, waiting: 1 })))).toBe(true);
});
