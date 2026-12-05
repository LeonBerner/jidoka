import React from "react";
import { RotateCcw } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Code } from "@/components/ui/code";
import { Field } from "@/components/ui/field";
import { Input, Textarea } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { harnessLabel } from "../agents.js";
import { automationHarnesses } from "../automations.js";
import { withCurrent } from "./automation-form.js";
import { describeCron } from "./schedule.js";

function harnessOptionLabel(name, onlineHarnesses) {
  const label = harnessLabel(name);
  return onlineHarnesses.size > 0 && !onlineHarnesses.has(name) ? `${label} (no online runner)` : label;
}

// Choice is a select of the values on offer, and a placeholder where they have
// yet to arrive.
function Choice({ values, loading, disabled, ...props }) {
  if (loading && !values.length) return <Skeleton shape="control" />;
  return <Select disabled={disabled || !values.length} {...props}>
    {values.map(item => <option key={item} value={item}>{item}</option>)}
  </Select>;
}

// PipelineInputs are the values the chosen pipeline asks for, one field each.
// One that has no default is required.
function PipelineInputs({ prefix, inputs, vars, onChange, onShortcut, pending }) {
  if (!inputs.length) return null;
  return <fieldset className="m-0 flex min-w-0 flex-col gap-3 border-0 p-0">
    <legend className="mb-3 p-0 text-sm font-medium text-text-primary">Pipeline inputs</legend>
    <div className="grid gap-3 sm:grid-cols-2">
      {inputs.map(item => <Field key={item.name} label={<Code>{item.name}</Code>} hint={item.description || undefined} optional={!item.required}>
        <Input
          id={`${prefix}-var-${item.name}`}
          value={vars[item.name] ?? ""}
          onChange={event => onChange(item.name, event.target.value)}
          onKeyDown={onShortcut}
          placeholder={item.default !== undefined ? item.default : ""}
          required={item.required}
          disabled={pending}
        />
      </Field>)}
    </div>
  </fieldset>;
}

// EditedForThisRun is what a run's prompt says once it is not the saved one:
// that it differs, and the way back.
function EditedForThisRun({ onReset, pending }) {
  return <span className="inline-flex items-center gap-2">
    <Badge>Edited for this run</Badge>
    <Button variant="ghost" size="sm" onClick={onReset} disabled={pending}><RotateCcw aria-hidden="true" />Reset to saved</Button>
  </span>;
}

// scheduleHint says the schedule back in words when it can, so a person sees
// what they typed mean what they meant.
function scheduleHint(schedule) {
  if (!schedule.trim()) return "Leave blank to run it by hand";
  return describeCron(schedule) || "Five fields: minute, hour, day of month, month, day of week";
}

// AutomationFields are the fields the editor and the run dialog share: where
// the job works, what runs, which agent, and what to tell it. The mode is what
// differs. An editor names a new automation and sets its schedule; a run says
// when its prompt is not the saved one, and offers to put it back. flow is
// from useAutomationForm.
/** @param {{ mode: string, creating?: boolean, flow: any, onlineHarnesses: Set<string>, pending: boolean, onShortcut: (event: any) => void, nameRef?: any, promptRef?: any, edited?: boolean }} props */
export function AutomationFields({ mode, creating = false, flow, onlineHarnesses, pending, onShortcut, nameRef, promptRef, edited = false }) {
  const { form, options, loading, set, setVar, choosePipeline, chooseHarness, inputs, reset } = flow;
  const prefix = `automation-${mode}`;
  const editor = mode === "edit";
  const repositories = withCurrent(options?.repositories ?? [], form.repo);
  const pipelines = withCurrent((options?.pipelines ?? []).map(item => item.name), form.pipeline);

  return <>
    {creating && <Field label="Name" hint="Letters, digits, hyphens and underscores">
      <Input ref={nameRef} id={`${prefix}-name`} value={form.name} onChange={event => set("name")(event.target.value)} placeholder="nightly-review" disabled={pending} />
    </Field>}
    <div className="grid gap-3 sm:grid-cols-2">
      <Field label="Repository">
        <Choice id={`${prefix}-repo`} values={repositories} loading={loading} value={form.repo} onChange={event => set("repo")(event.target.value)} disabled={pending} />
      </Field>
      <Field label="Pipeline">
        <Choice id={`${prefix}-pipeline`} values={pipelines} loading={loading} value={form.pipeline} onChange={event => choosePipeline(event.target.value)} disabled={pending} />
      </Field>
    </div>
    {loading && <span className="sr-only" role="status">Loading repositories and pipelines</span>}
    <Field label="Base branch" optional>
      <Input id={`${prefix}-base-branch`} value={form.base_branch} onChange={event => set("base_branch")(event.target.value)} onKeyDown={onShortcut} placeholder="Repository default branch" disabled={pending} />
    </Field>
    <PipelineInputs prefix={prefix} inputs={inputs} vars={form.vars} onChange={setVar} onShortcut={onShortcut} pending={pending} />
    <div className="grid gap-3 sm:grid-cols-2">
      <Field label="Harness" optional>
        <Select id={`${prefix}-harness`} value={form.harness} onChange={event => chooseHarness(event.target.value)} disabled={pending}>
          <option value="">Pipeline default</option>
          {automationHarnesses.map(item => <option key={item} value={item}>{harnessOptionLabel(item, onlineHarnesses)}</option>)}
        </Select>
      </Field>
      <Field label="Model" optional>
        <Input id={`${prefix}-model`} value={form.model} onChange={event => set("model")(event.target.value)} placeholder="Harness default" disabled={pending} />
      </Field>
    </div>
    {editor && <div className="grid gap-3 sm:grid-cols-2">
      <Field label="Schedule" optional hint={scheduleHint(form.schedule)}>
        <Input id={`${prefix}-schedule`} value={form.schedule} onChange={event => set("schedule")(event.target.value)} placeholder="0 9 * * 1-5" disabled={pending} className="font-mono" />
      </Field>
      <Field label="Timezone">
        <Input id={`${prefix}-timezone`} value={form.timezone} onChange={event => set("timezone")(event.target.value)} placeholder="UTC" disabled={pending || !form.schedule.trim()} />
      </Field>
    </div>}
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
        onChange={event => set("prompt")(event.target.value)}
        onKeyDown={onShortcut}
        placeholder={editor ? "Describe what the agent should do when this automation runs" : undefined}
        disabled={pending}
      />
    </Field>
  </>;
}
