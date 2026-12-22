import type { ChangeEvent, ComponentProps } from "react";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { effortLevels, takesAdvisor } from "./new-job";

export function EffortSelect({ harness, value, onValue, unset = "Pipeline default", disabled, ...props }: Omit<ComponentProps<"select">, "value" | "onChange"> & {
  harness: string;
  value: string;
  onValue: (value: string) => void;
  unset?: string;
}) {
  const levels = effortLevels(harness);
  const offered = value && !levels.includes(value) ? [value, ...levels] : levels;
  return <Select {...props} value={value} onChange={(event: ChangeEvent<HTMLSelectElement>) => onValue(event.target.value)} disabled={disabled || offered.length === 0}>
    <option value="">{offered.length ? unset : "Not available"}</option>
    {offered.map(level => <option key={level} value={level}>{level}</option>)}
  </Select>;
}

export function AdvisorInput({ harness, value, onValue, unset = "None, or a model such as opus", disabled, ...props }: Omit<ComponentProps<"input">, "value" | "onChange"> & {
  harness: string;
  value: string;
  onValue: (value: string) => void;
  unset?: string;
}) {
  const offered = takesAdvisor(harness) || value !== "";
  return <Input {...props} value={value} onChange={(event: ChangeEvent<HTMLInputElement>) => onValue(event.target.value)} placeholder={offered ? unset : "Claude Code only"} autoComplete="off" spellCheck={false} disabled={disabled || !offered} />;
}
