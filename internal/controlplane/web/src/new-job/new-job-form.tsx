import { useEffect, useRef, useState, type ChangeEvent, type FormEvent, type KeyboardEvent } from "react";
import { LoaderCircle, Play } from "lucide-react";
import { Button } from "@/components/ui/button";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Field } from "@/components/ui/field";
import { Input, Textarea } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { JobService } from "@/gen/jidoka/v1/jobs_pb";
import { Kbd } from "../app-shell";
import { errorText, useWrite } from "../query";
import { onlineHarnessSet } from "../automations";
import { canStart, createJobRequest, fieldErrors, harnessOptionLabel, initialInputValues, initialPipeline, keyFor, modelPlaceholder, pipelineInputs, supportedHarnesses, titleOf } from "../new-job";
import { jobHref } from "../routes";
import { isApplePlatform } from "../shortcuts";
import { PipelineInputs } from "./pipeline-inputs";
import { PipelineSummary } from "./pipeline-summary";
import type { RunOptions } from "./use-run-options";

// fieldID is the control an error is about, so a failed start can focus the
// first one to fix.
const fieldID = (key: string) => key === "prompt" ? "new-job-prompt" : `new-job-input-${key.slice("input:".length)}`;

// promptHint is the line under the prompt: the title the job will get, or how
// it gets one.
function promptHint(prompt: string) {
  const title = titleOf(prompt);
  if (!title) return "The first line becomes the job’s title";
  return <span data-job-title>Title: <span className="font-medium text-text-secondary">{title}</span></span>;
}

// NewJobForm starts a job through CreateJob, as a script or a tracker would.
// Start job checks the form first: each field it cannot start without says so
// under itself, and focus goes to the first.
export function NewJobForm({ options }: { options: RunOptions }) {
  const [pipeline, setPipeline] = useState(() => initialPipeline(options.pipelines, options.defaultPipeline));
  const [repo, setRepo] = useState(options.repositories[0] || "");
  const [baseBranch, setBaseBranch] = useState("");
  const [inputs, setInputs] = useState(() => initialInputValues(options.pipelines.find(item => item.name === pipeline)));
  const [harness, setHarness] = useState("");
  const [model, setModel] = useState("");
  const [prompt, setPrompt] = useState("");
  const [checked, setChecked] = useState(false);
  const [error, setError] = useState("");
  const [pending, setPending] = useState(false);
  const lastKey = useRef<{ key: string; fields: string } | null>(null);
  // A started job shows in every list of jobs, so they are asked again.
  const createJob = useWrite(JobService.method.createJob);
  const mounted = useRef(true);
  useEffect(() => () => { mounted.current = false; }, []);

  const chosen = options.pipelines.find(item => item.name === pipeline);
  const declaredInputs = pipelineInputs(chosen);
  const onlineHarnesses = onlineHarnessSet(options.runners);
  const errors = fieldErrors({ prompt, inputs, pipelineInputs: declaredInputs });
  const shown = checked ? errors : {};

  function changePipeline(next: string) {
    setPipeline(next);
    setChecked(false);
    setInputs(initialInputValues(options.pipelines.find(item => item.name === next)));
  }

  function changeHarness(next: string) {
    setHarness(next);
    if (next !== harness) setModel("");
  }

  async function submit(event: FormEvent | KeyboardEvent) {
    event.preventDefault();
    if (pending) return;
    if (!canStart({ pipeline, repo, prompt, inputs, pipelineInputs: declaredInputs })) {
      setChecked(true);
      const firstError = Object.keys(errors)[0];
      if (firstError) document.getElementById(fieldID(firstError))?.focus();
      return;
    }
    setPending(true);
    setError("");
    const fields = { pipeline, repo, prompt, ...(declaredInputs.length > 0 && { inputs }), baseBranch, harness, model };
    lastKey.current = keyFor(lastKey.current, fields);
    try {
      const { job } = await createJob.mutateAsync(createJobRequest({ key: lastKey.current.key, pipeline, repo, baseBranch, prompt, inputs, pipelineInputs: declaredInputs, harness, model }));
      if (mounted.current && job) window.location.hash = jobHref(job.id);
    } catch (failure) {
      if (!mounted.current) return;
      setError(errorText(failure));
      setPending(false);
    }
  }

  function submitOnShortcut(event: KeyboardEvent) {
    if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) submit(event);
  }

  return <form data-new-job onSubmit={submit} noValidate aria-labelledby="new-job-heading" className="flex w-full max-w-(--size-form) min-w-0 flex-col gap-6">
    <div className="grid min-w-0 gap-3 sm:grid-cols-2">
      <Field label="Repository">
        <Select id="new-job-repo" value={repo} onChange={(event: ChangeEvent<HTMLSelectElement>) => setRepo(event.target.value)} disabled={pending}>
          {options.repositories.map(name => <option key={name} value={name}>{name}</option>)}
        </Select>
      </Field>
      <Field label="Base branch" optional>
        <Input id="new-job-base-branch" value={baseBranch} onChange={(event: ChangeEvent<HTMLInputElement>) => setBaseBranch(event.target.value)} onKeyDown={submitOnShortcut} placeholder="Repository default branch" autoComplete="off" spellCheck={false} disabled={pending} />
      </Field>
    </div>
    <div className="grid min-w-0 gap-x-3 gap-y-2 sm:grid-cols-2">
      <Field label="Pipeline">
        <Select id="new-job-pipeline" value={pipeline} onChange={(event: ChangeEvent<HTMLSelectElement>) => changePipeline(event.target.value)} disabled={pending} aria-describedby={chosen ? "new-job-pipeline-about" : undefined}>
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
      onChange={(name, value) => setInputs(current => ({ ...current, [name]: value }))}
      onKeyDown={submitOnShortcut}
    />}
    <Field label="Prompt" hint={promptHint(prompt)} error={shown.prompt}>
      <Textarea id="new-job-prompt" rows={8} value={prompt} onChange={(event: ChangeEvent<HTMLTextAreaElement>) => setPrompt(event.target.value)} onKeyDown={submitOnShortcut} placeholder="What should the agent do? Paste a spec or describe the change." disabled={pending} />
    </Field>
    <div className="grid min-w-0 gap-3 sm:grid-cols-2">
      <Field label="Harness" optional>
        <Select id="new-job-harness" value={harness} onChange={(event: ChangeEvent<HTMLSelectElement>) => changeHarness(event.target.value)} disabled={pending}>
          <option value="">Pipeline default</option>
          {supportedHarnesses.map(item => <option key={item} value={item}>{harnessOptionLabel(item, onlineHarnesses)}</option>)}
        </Select>
      </Field>
      <Field label="Model" optional>
        <Input id="new-job-model" value={model} onChange={(event: ChangeEvent<HTMLInputElement>) => setModel(event.target.value)} onKeyDown={submitOnShortcut} placeholder={modelPlaceholder(harness)} autoComplete="off" spellCheck={false} disabled={pending} />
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
