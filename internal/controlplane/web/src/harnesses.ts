import { createContext, useContext, useState } from "react";
import { equals } from "@bufbuild/protobuf";
import { HarnessSchema, type Harness } from "@/gen/jidoka/v1/runners_pb";

export type Harnesses = readonly Harness[];

const KnownHarnesses = createContext<Harnesses>([]);

export const HarnessesProvider = KnownHarnesses.Provider;

const none: Harnesses = [];

const same = (a: Harnesses, b: Harnesses) => a.length === b.length && a.every((harness, i) => equals(HarnessSchema, harness, b[i]!));

// Each poll of the runners gives a new array, and a new one here renders every reader again.
export function useLoadedHarnesses(loaded: Harnesses = none): Harnesses {
  const [kept, setKept] = useState(loaded);
  if (same(kept, loaded)) return kept;
  setKept(loaded);
  return loaded;
}

export const useHarnesses = () => useContext(KnownHarnesses);

export function harnessLabel(harnesses: Harnesses, name = ""): string {
  const program = /^acp:(.+)$/.exec(name)?.[1];
  if (program) return `${program} (ACP)`;
  return harnesses.find(harness => harness.name === name)?.title || name;
}

export function harnessList(harnesses: Harnesses, names: readonly string[] = []): string {
  const labels = names.map(name => harnessLabel(harnesses, name));
  if (labels.length < 2) return labels.join("");
  return `${labels.slice(0, -1).join(", ")} and ${labels.at(-1)}`;
}

export type HarnessOption = { name: string; label: string };

// chosen stays an option when the harnesses did not load, so a form shows what it sends.
export function harnessOptions(harnesses: Harnesses, chosen = "", online: ReadonlySet<string> = new Set()): HarnessOption[] {
  const names = harnesses.map(harness => harness.name);
  if (chosen && !names.includes(chosen)) names.unshift(chosen);
  return names.map(name => {
    const label = harnessLabel(harnesses, name);
    return { name, label: online.size > 0 && !online.has(name) ? `${label} (no online runner)` : label };
  });
}

// Without a name, the pipeline picks the harness, so this offers the levels that all of them take.
export function effortLevels(harnesses: Harnesses, name = ""): string[] {
  if (name) return harnesses.find(harness => harness.name === name)?.efforts ?? [];
  const [first, ...others] = harnesses.map(harness => harness.efforts).filter(efforts => efforts.length > 0);
  return (first ?? []).filter(effort => others.every(efforts => efforts.includes(effort)));
}

export function advisedHarnesses(harnesses: Harnesses): string[] {
  return harnesses.filter(harness => harness.advisor).map(harness => harness.name);
}

export function takesAdvisor(harnesses: Harnesses, name = ""): boolean {
  return name === "" || harnesses.length === 0 || advisedHarnesses(harnesses).includes(name);
}

export function modelPlaceholder(harnesses: Harnesses, name = ""): string {
  const examples = harnesses.find(harness => harness.name === name)?.modelExamples ?? [];
  return examples.length ? `Harness default (e.g. ${examples.join(", ")})` : "Pipeline / harness default";
}
