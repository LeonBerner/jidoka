import { Isolation } from "@/gen/jidoka/v1/runners_pb";
import { harnessList, type Harnesses } from "./harnesses";

export function labelList(labels: readonly string[] = []): string {
  if (!labels.length) return "";
  const joined = labels.length < 2 ? labels[0] : `${labels.slice(0, -1).join(", ")} and ${labels.at(-1)}`;
  return `${labels.length === 1 ? "label" : "labels"} ${joined}`;
}

// Every runner gives none, so no run waits for it.
const isolations: Partial<Record<Isolation, { name: string; inSentence: string }>> = {
  [Isolation.NONE]: { name: "none", inSentence: "" },
  [Isolation.PROCESS]: { name: "process", inSentence: "process isolation" },
  [Isolation.CONTAINER]: { name: "container", inSentence: "container isolation" },
  [Isolation.GVISOR]: { name: "gvisor", inSentence: "gVisor isolation" },
  [Isolation.MICROVM]: { name: "microvm", inSentence: "microVM isolation" },
};

export function isolationName(isolation: Isolation): string {
  return isolations[isolation]?.name ?? "";
}

export function isolationNeed(isolation = Isolation.UNSPECIFIED): string {
  const name = isolations[isolation]?.inSentence;
  return name ? `at least ${name}` : "";
}

export function runnerNeeds(harnesses: Harnesses, names: readonly string[] = [], labels: readonly string[] = [], isolation = Isolation.UNSPECIFIED): string {
  return [harnessList(harnesses, names), labelList(labels), isolationNeed(isolation)].filter(Boolean).join(" and ");
}
