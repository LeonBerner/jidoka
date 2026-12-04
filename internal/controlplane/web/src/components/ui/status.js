import { Ban, Check, Clock3, Hand, LoaderCircle, OctagonX } from "lucide-react";

// andon is the design system's palette of job states: each a word, an icon
// that no other state uses, and a token family (--status-<state>, -tint, -fg).
// running is the one state whose icon moves.
export const andon = {
  stopped: { label: "Failed", icon: OctagonX },
  attention: { label: "Needs you", icon: Hand },
  running: { label: "Running", icon: LoaderCircle, spins: true },
  queued: { label: "Queued", icon: Clock3 },
  done: { label: "Done", icon: Check },
  cancelled: { label: "Cancelled", icon: Ban },
};

export const andonStates = Object.keys(andon);
