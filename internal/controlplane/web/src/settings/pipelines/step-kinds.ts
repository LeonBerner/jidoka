import { Bot, CirclePause, FileCode2, Terminal, Zap } from "lucide-react";
import type { StepDefinition } from "@/gen/jidoka/v1/pipelines_pb";
import { stepKind, type StepKind } from "./pipelines";

export const stepKinds = {
  agent: { label: "Agent", icon: Bot },
  script_agent: { label: "Script and agent", icon: FileCode2 },
  shell: { label: "Shell", icon: Terminal },
  gate: { label: "Gate", icon: CirclePause },
  trigger: { label: "Trigger", icon: Zap },
} satisfies Record<StepKind, { label: string; icon: unknown }>;

export const kindOf = (step: StepDefinition) => stepKinds[stepKind(step)];
