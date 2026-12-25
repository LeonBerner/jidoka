import type { AgentRef } from "@/gen/jidoka/v1/runners_pb";
import { fileKey, optionNames, readOptions, type AgentOptions } from "./agent-options";
import { harnessLabel, type Harnesses } from "./harnesses";

export type AgentChoice = { options?: Partial<AgentOptions> };

const furtherOptions = optionNames.filter(name => name !== "harness" && name !== "model");

const words = (name: string) => fileKey(name).replaceAll("_", " ");

export function agentOptions(options: Partial<AgentOptions> = {}): string[] {
  return furtherOptions.flatMap(name => options[name] ? [name === "effort" ? options[name] : `${words(name)} ${options[name]}`] : []);
}

export function agentSummary(harnesses: Harnesses, { options }: AgentChoice, unnamed = `${harnessLabel(harnesses, options?.harness)} default`): string {
  return [options?.model || unnamed, ...agentOptions(options)].join(" · ");
}

export function agentTitle(harnesses: Harnesses, { name, options = {} }: AgentChoice & Pick<AgentRef, "name">): string {
  return [`Agent ${name}`, `on ${harnessLabel(harnesses, options.harness)}`, `model ${options.model || "the harness default"}`, ...furtherOptions.filter(option => options[option]).map(option => `${words(option)} ${options[option]}`)].join(", ");
}

export function agentKey({ name, options }: AgentChoice & Pick<AgentRef, "name">): string {
  return [name, ...Object.values(readOptions(options))].join("\u0000");
}
