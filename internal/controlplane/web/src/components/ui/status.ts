import { Ban, Check, Clock3, Hand, LoaderCircle, OctagonX, type LucideIcon } from "lucide-react";

export type AndonState = "stopped" | "attention" | "running" | "queued" | "done" | "cancelled";

type Andon = { label: string; icon: LucideIcon; spins?: boolean };

export const andon: Record<AndonState, Andon> = {
  stopped: { label: "Failed", icon: OctagonX },
  attention: { label: "Needs you", icon: Hand },
  running: { label: "Running", icon: LoaderCircle, spins: true },
  queued: { label: "Queued", icon: Clock3 },
  done: { label: "Done", icon: Check },
  cancelled: { label: "Cancelled", icon: Ban },
};

export const andonStates = Object.keys(andon) as AndonState[];
