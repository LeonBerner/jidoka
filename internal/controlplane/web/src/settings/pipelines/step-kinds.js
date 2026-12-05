import { Bot, CirclePause, FileCode2, Terminal, Zap } from "lucide-react";
import { stepKind } from "../../settings.js";

// stepKinds is what each kind of pipeline step is called and drawn as. A kind
// is a fact about the step's definition, not a state of a job, so none takes
// a colour.
export const stepKinds = {
  agent: { label: "Agent", icon: Bot },
  script_agent: { label: "Script and agent", icon: FileCode2 },
  shell: { label: "Shell", icon: Terminal },
  gate: { label: "Gate", icon: CirclePause },
  trigger: { label: "Trigger", icon: Zap },
};

export const kindOf = step => stepKinds[stepKind(step)];
