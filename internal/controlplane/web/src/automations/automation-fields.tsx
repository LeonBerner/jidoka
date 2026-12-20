import type { ChangeEvent, KeyboardEvent, RefObject } from "react";
import { RotateCcw } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Code } from "@/components/ui/code";
import { Field } from "@/components/ui/field";
import { Input, Textarea } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { AdvisorInput, EffortSelect } from "../agent-option-fields";
import { harnessLabel } from "../agents";
import { readOptionalBudget, type BudgetFields } from "../budget";
import { automationHarnesses } from "../automations";
import type { DeclaredInput } from "../new-job";
import { withCurrent } from "./automation-form";
import { describeCron } from "./schedule";
import type { AutomationFlow } from "./use-automation-form";

function harnessOptionLabel(name: string, onlineHarnesses: Set<string>) {
  const label = harnessLabel(name);
  return onlineHarnesses.size > 0 && !onlineHarnesses.has(name) ? `${label} (no online runner)` : label;
}

function Choice({ values, loading, disabled, ...props }: { values: string[]; loading: boolean; disabled: boolean; id: string; value: string; onChange: (event: ChangeEvent<HTMLSelectElement>) => void }) {
  if (loading && !values.length) return <Skeleton shape="control" />;
  return <Select disabled={disabled || !values.length} {...props}>
    {values.map(item => <option key={item} value={item}>{item}</option>)}
  </Select>;
}

type PipelineInputsProps = {
  prefix: string;
  inputs: DeclaredInput[];
  values: Record<string, string>;
  onChange: (name: string, value: string) => void;
  onShortcut: (event: KeyboardEvent) => void;
  pending: boolean;
};

function PipelineInputs({ prefix, inputs, values, onChange, onShortcut, pending }: PipelineInputsProps) {
  if (!inputs.length) return null;
  return <fieldset className="m-0 flex min-w-0 flex-col gap-3 border-0 p-0">
    <legend className="mb-3 p-0 text-sm font-medium text-text-primary">Pipeline inputs</legend>
    <div className="grid gap-3 sm:grid-cols-2">
      {inputs.map(item => <Field key={item.name} label={<Code>{item.name}</Code>} hint={item.description || undefined} optional={!item.required}>
        <Input
          id={`${prefix}-input-${item.name}`}
          value={values[item.name] ?? ""}
          onChange={(event: ChangeEvent<HTMLInputElement>) => onChange(item.name, event.target.value)}
          onKeyDown={onShortcut}
          placeholder={item.default ?? ""}
          required={item.required}
          disabled={pending}
        />
      </Field>)}
    </div>
  </fieldset>;
}

// BudgetInputs edits a budget's two units. Both empty caps nothing.
function BudgetInputs({ id, legend, hint, value, onChange, pending }: { id: string; legend: string; hint: string; value: BudgetFields; onChange: (value: BudgetFields) => void; pending: boolean }) {
  const problem = readOptionalBudget(value).problem;
  return <fieldset className="m-0 flex min-w-0 flex-col gap-3 border-0 p-0" data-budget-fields={id}>
    <legend className="mb-1 p-0 text-sm font-medium text-text-primary">{legend}</legend>
    <p className="text-xs text-pretty text-text-secondary">{problem ?? hint}</p>
    <div className="grid gap-3 sm:grid-cols-2">
      <Field label="Tokens" optional>
        <Input id={`${id}-tokens`} value={value.tokens} onChange={(event: ChangeEvent<HTMLInputElement>) => onChange({ ...value, tokens: event.target.value })} inputMode="numeric" autoComplete="off" placeholder="No cap" aria-invalid={Boolean(problem) || undefined} disabled={pending} />
      </Field>
      <Field label="Dollars" optional>
        <Input id={`${id}-usd`} value={value.usd} onChange={(event: ChangeEvent<HTMLInputElement>) => onChange({ ...value, usd: event.target.value })} inputMode="decimal" autoComplete="off" placeholder="No cap" aria-invalid={Boolean(problem) || undefined} disabled={pending} />
      </Field>
    </div>
  </fieldset>;
}

function EditedForThisRun({ onReset, pending }: { onReset: () => void; pending: boolean }) {
  return <span className="inline-flex items-center gap-2">
    <Badge>Edited for this run</Badge>
    <Button variant="ghost" size="sm" onClick={onReset} disabled={pending}><RotateCcw aria-hidden="true" />Reset to saved</Button>
  </span>;
}

// The hint says the schedule back in words when it can, so a person sees what
// they typed mean what they meant.
function scheduleHint(schedule: string) {
  if (!schedule.trim()) return "Leave blank to run it by hand";
  return describeCron(schedule) || "Five fields: minute, hour, day of month, month, day of week";
}

type AutomationFieldsProps = {
  mode: "edit" | "run";
  creating?: boolean;
  flow: AutomationFlow;
  onlineHarnesses: Set<string>;
  pending: boolean;
  onShortcut: (event: KeyboardEvent) => void;
  nameRef?: RefObject<HTMLInputElement | null>;
  promptRef?: RefObject<HTMLTextAreaElement | null>;
  edited?: boolean;
};

// flow is from useAutomationForm. edited says a run's prompt is not the saved
// one.
export function AutomationFields({ mode, creating = false, flow, onlineHarnesses, pending, onShortcut, nameRef, promptRef, edited = false }: AutomationFieldsProps) {
  const { form, options, loading, set, setInput, choosePipeline, chooseHarness, inputs, reset } = flow;
  const prefix = `automation-${mode}`;
  const editor = mode === "edit";
  const repositories = withCurrent(options?.repositories ?? [], form.repository);
  const pipelines = withCurrent((options?.pipelines ?? []).map(item => item.name), form.pipeline);

  return <>
    {creating && <Field label="Name" hint="Letters, digits, hyphens and underscores">
      <Input ref={nameRef} id={`${prefix}-name`} value={form.name} onChange={(event: ChangeEvent<HTMLInputElement>) => set("name")(event.target.value)} placeholder="nightly-review" disabled={pending} />
    </Field>}
    <div className="grid gap-3 sm:grid-cols-2">
      <Field label="Repository">
        <Choice id={`${prefix}-repo`} values={repositories} loading={loading} value={form.repository} onChange={event => set("repository")(event.target.value)} disabled={pending} />
      </Field>
      <Field label="Pipeline">
        <Choice id={`${prefix}-pipeline`} values={pipelines} loading={loading} value={form.pipeline} onChange={event => choosePipeline(event.target.value)} disabled={pending} />
      </Field>
    </div>
    {loading && <span className="sr-only" role="status">Loading repositories and pipelines</span>}
    <Field label="Base branch" optional>
      <Input id={`${prefix}-base-branch`} value={form.baseBranch} onChange={(event: ChangeEvent<HTMLInputElement>) => set("baseBranch")(event.target.value)} onKeyDown={onShortcut} placeholder="Repository default branch" disabled={pending} />
    </Field>
    <PipelineInputs prefix={prefix} inputs={inputs} values={form.inputs} onChange={setInput} onShortcut={onShortcut} pending={pending} />
    <div className="grid gap-3 sm:grid-cols-2">
      <Field label="Harness" optional>
        <Select id={`${prefix}-harness`} value={form.harness} onChange={(event: ChangeEvent<HTMLSelectElement>) => chooseHarness(event.target.value)} disabled={pending}>
          <option value="">Pipeline default</option>
          {automationHarnesses.map(item => <option key={item} value={item}>{harnessOptionLabel(item, onlineHarnesses)}</option>)}
        </Select>
      </Field>
      <Field label="Model" optional>
        <Input id={`${prefix}-model`} value={form.model} onChange={(event: ChangeEvent<HTMLInputElement>) => set("model")(event.target.value)} placeholder="Harness default" disabled={pending} />
      </Field>
      <Field label="Effort" optional>
        <EffortSelect id={`${prefix}-effort`} harness={form.harness} value={form.effort} onValue={set("effort")} disabled={pending} />
      </Field>
      <Field label="Advisor" optional>
        <AdvisorInput id={`${prefix}-advisor`} harness={form.harness} value={form.advisor} onValue={set("advisor")} onKeyDown={onShortcut} disabled={pending} />
      </Field>
    </div>
    {editor && <div className="grid gap-3 sm:grid-cols-2">
      <Field label="Schedule" optional hint={scheduleHint(form.schedule)}>
        <Input id={`${prefix}-schedule`} value={form.schedule} onChange={(event: ChangeEvent<HTMLInputElement>) => set("schedule")(event.target.value)} placeholder="0 9 * * 1-5" disabled={pending} className="font-mono" />
      </Field>
      <Field label="Timezone">
        <Input id={`${prefix}-timezone`} value={form.timezone} onChange={(event: ChangeEvent<HTMLInputElement>) => set("timezone")(event.target.value)} placeholder="UTC" disabled={pending || !form.schedule.trim()} />
      </Field>
    </div>}
    {editor && <BudgetInputs id={`${prefix}-budget`} legend="Budget per job" hint="Caps each job this automation starts, in place of the pipeline’s budget" value={form.budget} onChange={set("budget")} pending={pending} />}
    {editor && <BudgetInputs id={`${prefix}-daily-budget`} legend="Daily budget" hint="Caps what all of this automation’s runs spend in a UTC day" value={form.dailyBudget} onChange={set("dailyBudget")} pending={pending} />}
    <Field
      label="Prompt"
      action={editor ? undefined : edited ? <EditedForThisRun onReset={reset} pending={pending} /> : null}
      hint={editor ? undefined : edited ? "Changes apply to this run only. The saved automation is not modified." : "Run with the saved configuration, or change any field for this run only"}
    >
      <Textarea
        ref={promptRef}
        id={`${prefix}-prompt`}
        rows={editor ? 7 : 8}
        value={form.prompt}
        onChange={(event: ChangeEvent<HTMLTextAreaElement>) => set("prompt")(event.target.value)}
        onKeyDown={onShortcut}
        placeholder={editor ? "Describe what the agent should do when this automation runs" : undefined}
        disabled={pending}
      />
    </Field>
  </>;
}
