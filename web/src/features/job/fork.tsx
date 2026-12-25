import React, { useRef, useState, type FormEvent } from "react";
import { GitFork, LoaderCircle } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogTrigger } from "@/components/ui/dialog";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Field } from "@/components/ui/field";
import { Textarea } from "@/components/ui/input";
import { JobService, type Job } from "@/gen/jidoka/v1/jobs_pb";
import { AgentOptionFields } from "@/components/agent-option-fields";
import { noOptions, optionNames, optionsMessage, readOptions, type AgentOptions } from "@/shared/agent-options";
import { harnessLabel, harnessOptions, useHarnesses, type Harnesses } from "@/shared/harnesses";
import { keyFor } from "@/shared/new-job";
import { errorText, useWrite } from "@/api/query";
import { jobHref } from "@/routes";
import { sentence } from "@/shared/sentence";

const formId = "fork-form";

// Another harness clears the first job's model, effort and advisor, so an empty
// field then keeps nothing.
export function emptyMeans(harnesses: Harnesses, first: AgentOptions, harness: string): Partial<AgentOptions> {
  const keeps = !harness || harness === first.harness;
  const same = keeps ? Object.fromEntries(optionNames.filter(name => first[name]).map(name => [name, `Same (${first[name]})`])) : {};
  const unset = keeps ? "Pipeline default" : "Harness default";
  return { model: unset, effort: unset, ...same, harness: first.harness ? `Same (${harnessLabel(harnesses, first.harness)})` : "Pipeline default" };
}

function ForkDialog({ job, prompt: first }: { job: Job; prompt: string }) {
  const [prompt, setPrompt] = useState(first);
  const [options, setOptions] = useState(noOptions);
  const key = useRef<ReturnType<typeof keyFor>>(undefined);
  const fork = useWrite(JobService.method.forkJob);
  const harnesses = useHarnesses();
  const kept = readOptions(job.options);
  const pending = fork.isPending;
  const failure = errorText(fork.error);

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!prompt.trim() || pending) return;
    const fields = { jobId: job.id, prompt: prompt.trim(), options: optionsMessage(options) };
    key.current = keyFor(key.current, fields);
    const answer = await fork.mutateAsync({ ...fields, key: key.current.key }).catch(() => undefined);
    if (answer?.job) window.location.hash = jobHref(answer.job.id);
  }

  return <DialogContent
    title="Fork this job"
    description="Try the same work another way, from the commit this job started from"
    data-fork-dialog
    footer={<>
      <DialogClose asChild><Button disabled={pending}>Cancel</Button></DialogClose>
      <Button type="submit" form={formId} variant="primary" disabled={!prompt.trim() || pending} aria-busy={pending || undefined}>
        {pending ? <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" /> : <GitFork aria-hidden="true" />}
        {pending ? "Starting" : "Start fork"}
      </Button>
    </>}
  >
    <form id={formId} onSubmit={submit} className="flex flex-col gap-4">
      <Field label="Prompt" error={prompt.trim() ? undefined : "Say what the agent should do"}>
        <Textarea id="fork-prompt" rows={6} value={prompt} onChange={event => setPrompt(event.target.value)} disabled={pending} />
      </Field>
      <AgentOptionFields id="fork" options={options} onOptions={setOptions} offered={harnessOptions(harnesses).filter(item => item.name !== kept.harness)} keptHarness={kept.harness} unset={emptyMeans(harnesses, kept, options.harness)} disabled={pending} />
      <p className="text-sm text-pretty text-text-secondary">The fork has its own branch, budget and pull request. This job keeps its own. Jidoka never merges a fork’s pull request by itself.</p>
      {failure && <ErrorBanner message={`Couldn’t fork the job. ${sentence(failure)}`} />}
    </form>
  </DialogContent>;
}

export function Fork({ job, prompt }: { job: Job; prompt: string }) {
  return <Dialog>
    <DialogTrigger asChild><Button variant="secondary" size="sm" data-fork><GitFork aria-hidden="true" />Fork</Button></DialogTrigger>
    <ForkDialog key={job.id} job={job} prompt={prompt} />
  </Dialog>;
}
