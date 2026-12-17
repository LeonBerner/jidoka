import { expect, test } from "vitest";
import { agentSummary, agentTitle, harnessLabel, harnessList, isolationName, labelList, pipelineAgents, runnerNeeds } from "./agents";
import { AgentRefSchema, create, Isolation, pipelineSpec } from "./test-fixtures";

const agentRef = (name: string, harness: string, model = "") => create(AgentRefSchema, { name, harness, model });

test("an agent is summed up by its model, or its harness's default", () => {
  expect(agentSummary(agentRef("review", "agy", "gemini-4-neon-high"))).toBe("gemini-4-neon-high");
  expect(agentSummary(agentRef("implement", "claude"))).toBe("Claude Code default");
  expect(harnessLabel("mystery")).toBe("mystery");
  expect(agentTitle(agentRef("review", "codex"))).toBe("Agent review, on Codex, model the harness default");
});

test("an agent's effort and advisor follow its model", () => {
  const agent = create(AgentRefSchema, { name: "implement", harness: "claude", model: "claude-opus-5-5", effort: "high", advisor: "opus" });
  expect(agentSummary(agent)).toBe("claude-opus-5-5 · high · advisor opus");
  expect(agentTitle(agent)).toBe("Agent implement, on Claude Code, model claude-opus-5-5, effort high, advisor opus");
  expect(agentSummary({ harness: "codex", model: "", effort: "low" })).toBe("Codex default · low");
  expect(agentSummary({ harness: "codex", model: "", effort: "low" }, "default")).toBe("default · low");
});

test("an acp agent is named by its program", () => {
  expect(harnessLabel("acp:opencode")).toBe("opencode (ACP)");
  expect(agentSummary(agentRef("review", "acp:opencode"))).toBe("opencode (ACP) default");
  expect(agentTitle(agentRef("review", "acp:gemini", "gemini-3-pro"))).toBe("Agent review, on gemini (ACP), model gemini-3-pro");
  expect(runnerNeeds(["acp:opencode", "claude"])).toBe("opencode (ACP) and Claude Code");
});

test("a pipeline's agents are listed once each, in the order steps run them", () => {
  const review = agentRef("review", "agy", "gemini-4-neon-high");
  const revise = agentRef("revise", "claude");
  const pipeline = pipelineSpec({ steps: [{ name: "checkout", agents: [] }, { name: "review", agents: [review] }, { name: "revise", agents: [revise, review] }] });
  expect(pipelineAgents(pipeline)).toStrictEqual([review, revise]);
  expect(pipelineAgents(undefined)).toStrictEqual([]);
});

test("a queued job says which harnesses and labels it waits for", () => {
  expect(harnessList([])).toBe("");
  expect(harnessList(["codex"])).toBe("Codex");
  expect(harnessList(["agy", "claude", "codex"])).toBe("Antigravity, Claude Code and Codex");
  expect(labelList([])).toBe("");
  expect(labelList(["macos"])).toBe("label macos");
  expect(labelList(["arm64", "gpu", "macos"])).toBe("labels arm64, gpu and macos");
  expect(runnerNeeds()).toBe("");
  expect(runnerNeeds(["codex"])).toBe("Codex");
  expect(runnerNeeds([], ["macos"])).toBe("label macos");
  expect(runnerNeeds(["codex"], ["arm64", "macos"])).toBe("Codex and labels arm64 and macos");
});

test("a queued job says which isolation it waits for, and a runner which it gives", () => {
  expect(runnerNeeds([], [], Isolation.GVISOR)).toBe("at least gVisor isolation");
  expect(runnerNeeds(["codex"], ["gpu"], Isolation.MICROVM)).toBe("Codex and label gpu and at least microVM isolation");
  expect(runnerNeeds([], [], Isolation.NONE), "every runner gives none").toBe("");
  expect(runnerNeeds([], [], Isolation.UNSPECIFIED)).toBe("");
  expect([Isolation.NONE, Isolation.PROCESS, Isolation.CONTAINER, Isolation.GVISOR, Isolation.MICROVM].map(level => isolationName(level))).toStrictEqual([
    "none", "process", "container", "gvisor", "microvm",
  ]);
  expect(isolationName(Isolation.UNSPECIFIED)).toBe("");
});
