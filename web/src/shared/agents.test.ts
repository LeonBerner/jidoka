import { expect, test } from "vitest";
import { agentSummary, agentTitle } from "./agents";
import { runnerNeeds } from "./runner-needs";
import { AgentRefSchema, create, knownHarnesses } from "@/testing/fixtures";

const agentRef = (name: string, harness: string, model = "") => create(AgentRefSchema, { name, options: { harness, model } });

test("an agent is summed up by its model, or its harness's default", () => {
  expect(agentSummary(knownHarnesses, agentRef("review", "agy", "gemini-4-neon-high"))).toBe("gemini-4-neon-high");
  expect(agentSummary(knownHarnesses, agentRef("implement", "claude"))).toBe("Claude Code default");
  expect(agentTitle(knownHarnesses, agentRef("review", "codex"))).toBe("Agent review, on Codex, model the harness default");
});

test("an agent's effort and advisor follow its model", () => {
  const agent = create(AgentRefSchema, { name: "implement", options: { harness: "claude", model: "claude-opus-5-5", effort: "high", advisor: "opus" } });
  expect(agentSummary(knownHarnesses, agent)).toBe("claude-opus-5-5 · high · advisor opus");
  expect(agentTitle(knownHarnesses, agent)).toBe("Agent implement, on Claude Code, model claude-opus-5-5, effort high, advisor opus");
  expect(agentSummary(knownHarnesses, { options: { harness: "codex", model: "", effort: "low" } })).toBe("Codex default · low");
  expect(agentSummary(knownHarnesses, { options: { harness: "codex", model: "", effort: "low" } }, "default")).toBe("default · low");
});

test("an acp agent is named by its program", () => {
  expect(agentSummary(knownHarnesses, agentRef("review", "acp:opencode"))).toBe("opencode (ACP) default");
  expect(agentTitle(knownHarnesses, agentRef("review", "acp:gemini", "gemini-3-pro"))).toBe("Agent review, on gemini (ACP), model gemini-3-pro");
  expect(runnerNeeds(knownHarnesses, ["acp:opencode", "claude"])).toBe("opencode (ACP) and Claude Code");
});
