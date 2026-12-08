import { expect, test } from "vitest";
import { agentSummary, agentTitle, harnessLabel, harnessList, isolationLabel, labelList, pipelineAgents, waitingForRunner } from "./agents";
import { AgentRefSchema, create, Isolation, pipelineSpec } from "./test-fixtures";

const agentRef = (name: string, harness: string, model = "") => create(AgentRefSchema, { name, harness, model });

test("an agent is summed up by its model, or its harness's default", () => {
  expect(agentSummary(agentRef("review", "agy", "gemini-4-neon-high"))).toBe("gemini-4-neon-high");
  expect(agentSummary(agentRef("implement", "claude"))).toBe("Claude Code default");
  expect(harnessLabel("mystery")).toBe("mystery");
  expect(agentTitle(agentRef("review", "codex"))).toBe("Agent review, on Codex, model the harness default");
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
  expect(waitingForRunner()).toBe("Waiting for a runner");
  expect(waitingForRunner(["codex"])).toBe("Waiting for a runner with Codex");
  expect(waitingForRunner([], ["macos"])).toBe("Waiting for a runner with label macos");
  expect(waitingForRunner(["codex"], ["arm64", "macos"])).toBe("Waiting for a runner with Codex and labels arm64 and macos");
});

test("a queued job says which isolation it waits for, and a runner which it gives", () => {
  expect(waitingForRunner([], [], Isolation.GVISOR)).toBe("Waiting for a runner with at least gVisor isolation");
  expect(waitingForRunner(["codex"], ["gpu"], Isolation.MICROVM)).toBe("Waiting for a runner with Codex and label gpu and at least microVM isolation");
  expect(waitingForRunner([], [], Isolation.NONE), "every runner gives none").toBe("Waiting for a runner");
  expect(waitingForRunner([], [], Isolation.UNSPECIFIED)).toBe("Waiting for a runner");
  expect([Isolation.NONE, Isolation.PROCESS, Isolation.CONTAINER, Isolation.GVISOR, Isolation.MICROVM].map(level => isolationLabel(level))).toStrictEqual([
    "No isolation", "Process isolation", "Container isolation", "gVisor isolation", "MicroVM isolation",
  ]);
  expect(isolationLabel(Isolation.UNSPECIFIED)).toBe("");
});
