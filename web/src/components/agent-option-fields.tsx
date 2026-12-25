import type { ChangeEvent, ComponentProps } from "react";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { advisedHarnesses, effortLevels, harnessList, takesAdvisor, useHarnesses } from "@/shared/harnesses";

export function EffortSelect({ harness, value, onValue, unset = "Pipeline default", disabled, ...props }: Omit<ComponentProps<"select">, "value" | "onChange"> & {
  harness: string;
  value: string;
  onValue: (value: string) => void;
  unset?: string;
}) {
  const harnesses = useHarnesses();
  const levels = effortLevels(harnesses, harness);
  const offered = value && !levels.includes(value) ? [value, ...levels] : levels;
  const refused = harnesses.length > 0 && offered.length === 0;
  return <Select {...props} value={value} onChange={(event: ChangeEvent<HTMLSelectElement>) => onValue(event.target.value)} disabled={disabled || refused}>
    <option value="">{refused ? "Not available" : unset}</option>
    {offered.map(level => <option key={level} value={level}>{level}</option>)}
  </Select>;
}

export function AdvisorInput({ harness, value, onValue, unset = "None, or a model such as opus", disabled, ...props }: Omit<ComponentProps<"input">, "value" | "onChange"> & {
  harness: string;
  value: string;
  onValue: (value: string) => void;
  unset?: string;
}) {
  const harnesses = useHarnesses();
  const offered = takesAdvisor(harnesses, harness) || value !== "";
  const advised = harnessList(harnesses, advisedHarnesses(harnesses));
  return <Input {...props} value={value} onChange={(event: ChangeEvent<HTMLInputElement>) => onValue(event.target.value)} placeholder={offered ? unset : advised ? `${advised} only` : "Not available"} autoComplete="off" spellCheck={false} disabled={disabled || !offered} />;
}
