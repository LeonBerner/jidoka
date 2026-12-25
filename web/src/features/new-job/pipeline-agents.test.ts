import { expect, test } from "vitest";
import { pipelineAgents } from "./pipeline-agents";
import { AgentRefSchema, create, pipelineSpec } from "@/testing/fixtures";

const agentRef = (name: string, harness: string, model = "") => create(AgentRefSchema, { name, options: { harness, model } });

test("a pipeline's agents are listed once each, in the order steps run them", () => {
  const review = agentRef("review", "agy", "gemini-4-neon-high");
  const revise = agentRef("revise", "claude");
  const pipeline = pipelineSpec({ steps: [{ name: "checkout", agents: [] }, { name: "review", agents: [review] }, { name: "revise", agents: [revise, review] }] });
  expect(pipelineAgents(pipeline)).toStrictEqual([review, revise]);
  expect(pipelineAgents(undefined)).toStrictEqual([]);
});
