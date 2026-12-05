import { Bot, CirclePause, FileCode2, Terminal, Zap } from "lucide-react";
import { stepKind } from "../../settings.js";

export const stepKinds = {
  agent: { label: "Agent", icon: Bot },
  script_agent: { label: "Script and agent", icon: FileCode2 },
  shell: { label: "Shell", icon: Terminal },
  gate: { label: "Gate", icon: CirclePause },
  trigger: { label: "Trigger", icon: Zap },
};

export const kindOf = step => stepKinds[stepKind(step)];
