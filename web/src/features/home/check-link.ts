import { isForgeCheck } from "@/shared/setup";

const checkLinks: Record<string, [string, string]> = {
  GitHub: ["#/settings/integrations/github", "Open GitHub settings"],
  "GitHub Issues": ["#/settings/integrations/github", "Open GitHub settings"],
  Linear: ["#/settings/integrations/linear", "Open Linear settings"],
  OpenTelemetry: ["#/settings/integrations", "Open Integrations"],
  Projects: ["#/settings/projects", "Open Projects settings"],
  Agents: ["#/agents", "Open Agents"],
  Factory: ["#/pipelines", "Open Pipelines"],
  Runner: ["#/runners", "Open Runners"],
};

export function checkLink(name: string): [string, string] {
  if (isForgeCheck({ name })) return ["#/settings/integrations", "Open Integrations"];
  return checkLinks[name] ?? ["", ""];
}
