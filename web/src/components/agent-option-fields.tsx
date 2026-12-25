import type { ChangeEvent, ComponentProps, KeyboardEvent } from "react";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { withHarness, type AgentOptions, type OptionName } from "@/shared/agent-options";
import { advisedHarnesses, effortLevels, harnessList, takesAdvisor, useHarnesses, type HarnessOption } from "@/shared/harnesses";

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

function AdvisorInput({ harness, value, onValue, unset = "None, or a model such as opus", disabled, ...props }: Omit<ComponentProps<"input">, "value" | "onChange"> & {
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

export function AgentOptionFields({ id, options, onOptions, offered, keptHarness = "", unset = {}, disabled, onKeyDown }: {
  id: string;
  options: AgentOptions;
  onOptions: (options: AgentOptions) => void;
  offered: HarnessOption[];
  keptHarness?: string;
  unset?: Partial<AgentOptions>;
  disabled: boolean;
  onKeyDown?: (event: KeyboardEvent) => void;
}) {
  const runs = options.harness || keptHarness;
  const set = (name: OptionName) => (value: string) => onOptions({ ...options, [name]: value });
  return <div className="grid min-w-0 gap-3 sm:grid-cols-2">
    <Field label="Harness" optional>
      <Select id={`${id}-harness`} value={options.harness} onChange={(event: ChangeEvent<HTMLSelectElement>) => onOptions(withHarness(options, event.target.value))} disabled={disabled}>
        <option value="">{unset.harness || "Pipeline default"}</option>
        {offered.map(item => <option key={item.name} value={item.name}>{item.label}</option>)}
      </Select>
    </Field>
    <Field label="Model" optional>
      <Input id={`${id}-model`} value={options.model} onChange={(event: ChangeEvent<HTMLInputElement>) => set("model")(event.target.value)} onKeyDown={onKeyDown} placeholder={unset.model || "Harness default"} autoComplete="off" spellCheck={false} disabled={disabled} />
    </Field>
    <Field label="Effort" optional>
      <EffortSelect id={`${id}-effort`} harness={runs} value={options.effort} onValue={set("effort")} unset={unset.effort || undefined} disabled={disabled} />
    </Field>
    <Field label="Advisor" optional>
      <AdvisorInput id={`${id}-advisor`} harness={runs} value={options.advisor} onValue={set("advisor")} onKeyDown={onKeyDown} unset={unset.advisor || undefined} disabled={disabled} />
    </Field>
  </div>;
}
