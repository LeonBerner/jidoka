import type { AgentRef } from "@/gen/jidoka/v1/runners_pb";
import { fileKey, optionNames, type AgentOptions } from "./agent-options";
import { harnessLabel, type Harnesses } from "./harnesses";

export type AgentChoice = Pick<AgentOptions, "harness" | "model"> & Partial<AgentOptions>;

const furtherOptions = optionNames.filter(name => name !== "harness" && name !== "model");

const words = (name: string) => fileKey(name).replaceAll("_", " ");

export function agentOptions(options: Partial<AgentOptions>): string[] {
  return furtherOptions.flatMap(name => options[name] ? [name === "effort" ? options[name] : `${words(name)} ${options[name]}`] : []);
}

export function agentSummary(harnesses: Harnesses, agent: AgentChoice, unnamed = `${harnessLabel(harnesses, agent.harness)} default`): string {
  return [agent.model || unnamed, ...agentOptions(agent)].join(" · ");
}

export function agentTitle(harnesses: Harnesses, agent: AgentChoice & Pick<AgentRef, "name">): string {
  return [`Agent ${agent.name}`, `on ${harnessLabel(harnesses, agent.harness)}`, `model ${agent.model || "the harness default"}`, ...furtherOptions.filter(name => agent[name]).map(name => `${words(name)} ${agent[name]}`)].join(", ");
}

export function agentKey(agent: AgentChoice & Pick<AgentRef, "name">): string {
  return [agent.name, ...optionNames.map(name => agent[name])].join("\u0000");
}
