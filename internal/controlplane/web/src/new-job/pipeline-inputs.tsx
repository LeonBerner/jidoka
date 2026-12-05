import type { ChangeEvent, KeyboardEvent } from "react";
import { Code } from "@/components/ui/code";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import type { DeclaredInput } from "../new-job";

// PipelineInputs are the values the chosen pipeline asks for, each named as
// the pipeline names it. A default fills the field and makes it optional.
type PipelineInputsProps = {
  declared: DeclaredInput[];
  values: Record<string, string>;
  errors: Record<string, string>;
  disabled: boolean;
  onChange: (name: string, value: string) => void;
  onKeyDown: (event: KeyboardEvent) => void;
};

export function PipelineInputs({ declared, values, errors, disabled, onChange, onKeyDown }: PipelineInputsProps) {
  return <fieldset data-pipeline-inputs className="m-0 flex min-w-0 flex-col gap-3 rounded-container border border-border-subtle p-4">
    <legend className="px-1 text-sm font-medium text-text-primary">Pipeline inputs</legend>
    <div className="grid min-w-0 gap-3 sm:grid-cols-2">
      {declared.map(item => <Field key={item.name} label={<Code>{item.name}</Code>} optional={!item.required} hint={item.description} error={errors[`input:${item.name}`]}>
        <Input
          id={`new-job-input-${item.name}`}
          value={values[item.name] ?? ""}
          onChange={(event: ChangeEvent<HTMLInputElement>) => onChange(item.name, event.target.value)}
          onKeyDown={onKeyDown}
          placeholder={item.default ?? ""}
          required={item.required}
          autoComplete="off"
          spellCheck={false}
          disabled={disabled}
        />
      </Field>)}
    </div>
  </fieldset>;
}
