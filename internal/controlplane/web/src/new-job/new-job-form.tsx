import type { ChangeEvent, FormEvent, KeyboardEvent } from "react";
import { LoaderCircle, Play } from "lucide-react";
import { Button } from "@/components/ui/button";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Field } from "@/components/ui/field";
import { Input, Textarea } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { Kbd } from "../app-shell";
import { AdvisorInput, EffortSelect } from "../agent-option-fields";
import { harnessOptionLabel, modelPlaceholder, supportedHarnesses, titleOf, type DraftFields } from "../new-job";
import { isApplePlatform } from "../shortcuts";
import { PipelineInputs } from "./pipeline-inputs";
import { PipelineSummary } from "./pipeline-summary";
import { useJobDraft } from "./use-job-draft";
import type { RunOptions } from "./use-run-options";

// A failed start focuses the first control with an error.
const fieldID = (key: string) => key === "prompt" ? "new-job-prompt" : `new-job-input-${key.slice("input:".length)}`;

function promptHint(prompt: string) {
  const title = titleOf(prompt);
  if (!title) return "The first line becomes the job’s title";
  return <span data-job-title>Title: <span className="font-medium text-text-secondary">{title}</span></span>;
}

// Start job checks the form first: each field it cannot start without says so
// under itself, and focus goes to the first.
export function NewJobForm({ options, fields }: { options: RunOptions; fields?: DraftFields }) {
  const draft = useJobDraft(options, fields);
  const { pipeline, repo, baseBranch, inputs, harness, model, effort, advisor, prompt, chosen, declaredInputs, onlineHarnesses, errors: shown, pending, error } = draft;

  async function submit(event: FormEvent | KeyboardEvent) {
    event.preventDefault();
    const fix = await draft.start();
    if (fix) document.getElementById(fieldID(fix))?.focus();
  }

  function submitOnShortcut(event: KeyboardEvent) {
    if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) submit(event);
  }

  return <form data-new-job onSubmit={submit} noValidate aria-labelledby="new-job-heading" className="flex w-full max-w-(--size-form) min-w-0 flex-col gap-6">
    <div className="grid min-w-0 gap-3 sm:grid-cols-2">
      <Field label="Repository">
        <Select id="new-job-repo" value={repo} onChange={(event: ChangeEvent<HTMLSelectElement>) => draft.setRepo(event.target.value)} disabled={pending}>
          {options.repositories.map(name => <option key={name} value={name}>{name}</option>)}
        </Select>
      </Field>
      <Field label="Base branch" optional>
        <Input id="new-job-base-branch" value={baseBranch} onChange={(event: ChangeEvent<HTMLInputElement>) => draft.setBaseBranch(event.target.value)} onKeyDown={submitOnShortcut} placeholder="Repository default branch" autoComplete="off" spellCheck={false} disabled={pending} />
      </Field>
    </div>
    <div className="grid min-w-0 gap-x-3 gap-y-2 sm:grid-cols-2">
      <Field label="Pipeline">
        <Select id="new-job-pipeline" value={pipeline} onChange={(event: ChangeEvent<HTMLSelectElement>) => draft.changePipeline(event.target.value)} disabled={pending} aria-describedby={chosen ? "new-job-pipeline-about" : undefined}>
          {options.pipelines.map(item => <option key={item.name} value={item.name}>{item.name}</option>)}
        </Select>
      </Field>
      {chosen && <PipelineSummary id="new-job-pipeline-about" pipeline={chosen} className="sm:col-span-2" />}
    </div>
    {declaredInputs.length > 0 && <PipelineInputs
      declared={declaredInputs}
      values={inputs}
      errors={shown}
      disabled={pending}
      onChange={draft.setInput}
      onKeyDown={submitOnShortcut}
    />}
    <Field label="Prompt" hint={promptHint(prompt)} error={shown.prompt}>
      <Textarea id="new-job-prompt" rows={8} value={prompt} onChange={(event: ChangeEvent<HTMLTextAreaElement>) => draft.setPrompt(event.target.value)} onKeyDown={submitOnShortcut} placeholder="What should the agent do? Paste a spec or describe the change." disabled={pending} />
    </Field>
    <div className="grid min-w-0 gap-3 sm:grid-cols-2">
      <Field label="Harness" optional>
        <Select id="new-job-harness" value={harness} onChange={(event: ChangeEvent<HTMLSelectElement>) => draft.changeHarness(event.target.value)} disabled={pending}>
          <option value="">Pipeline default</option>
          {supportedHarnesses.map(item => <option key={item} value={item}>{harnessOptionLabel(item, onlineHarnesses)}</option>)}
        </Select>
      </Field>
      <Field label="Model" optional>
        <Input id="new-job-model" value={model} onChange={(event: ChangeEvent<HTMLInputElement>) => draft.setModel(event.target.value)} onKeyDown={submitOnShortcut} placeholder={modelPlaceholder(harness)} autoComplete="off" spellCheck={false} disabled={pending} />
      </Field>
      <Field label="Effort" optional>
        <EffortSelect id="new-job-effort" harness={harness} value={effort} onValue={draft.setEffort} disabled={pending} />
      </Field>
      <Field label="Advisor" optional>
        <AdvisorInput id="new-job-advisor" harness={harness} value={advisor} onValue={draft.setAdvisor} onKeyDown={submitOnShortcut} disabled={pending} />
      </Field>
    </div>
    {error && <ErrorBanner message={error} />}
    {/* On a phone the action stays in view above the bottom bar, so Start job
        is never below a long prompt. */}
    <div data-new-job-actions className="flex flex-wrap items-center gap-3 max-md:sticky max-md:bottom-[calc(var(--size-row-touch)+1px+env(safe-area-inset-bottom))] max-md:z-10 max-md:-mx-4 max-md:border-t max-md:border-border-subtle max-md:bg-background-surface max-md:px-4 max-md:py-2">
      <Button type="submit" variant="primary" size="lg" disabled={pending} aria-busy={pending || undefined}>
        {pending ? <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" /> : <Play aria-hidden="true" />}
        {pending ? "Starting" : "Start job"}
      </Button>
      <span className="flex items-center gap-1 text-xs text-text-tertiary max-md:hidden">
        <span className="flex gap-1" aria-hidden="true"><Kbd>{isApplePlatform() ? "⌘" : "Ctrl"}</Kbd><Kbd>Enter</Kbd></span>
        <span className="sr-only">{isApplePlatform() ? "Command" : "Control"} and Enter start the job</span>
        <span aria-hidden="true">starts the job</span>
      </span>
    </div>
  </form>;
}
