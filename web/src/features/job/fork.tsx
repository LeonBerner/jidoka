import React, { useRef, useState, type FormEvent } from "react";
import { GitFork, LoaderCircle } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogTrigger } from "@/components/ui/dialog";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Field } from "@/components/ui/field";
import { Input, Textarea } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { JobService, type Job } from "@/gen/jidoka/v1/jobs_pb";
import { AdvisorInput, EffortSelect } from "@/components/agent-option-fields";
import { harnessLabel, harnessOptions, useHarnesses, type Harnesses } from "@/shared/harnesses";
import { keyFor } from "@/shared/new-job";
import { errorText, useWrite } from "@/api/query";
import { jobHref } from "@/routes";
import { sentence } from "@/shared/sentence";

const formId = "fork-form";

// Another harness clears the first job's model, effort and advisor, so an empty
// field then keeps nothing.
export function emptyMeans(harnesses: Harnesses, job: Pick<Job, "harness" | "model" | "effort" | "advisor">, harness: string) {
  const keeps = !harness || harness === job.harness;
  const means = (value: string, unset: string) => keeps && value ? `Same (${value})` : keeps ? unset : "Harness default";
  return {
    harness: job.harness ? `Same (${harnessLabel(harnesses, job.harness)})` : "Pipeline default",
    model: means(job.model, "Pipeline default"),
    effort: means(job.effort, "Pipeline default"),
    advisor: keeps && job.advisor ? means(job.advisor, "") : undefined,
  };
}

function ForkDialog({ job, prompt: first }: { job: Job; prompt: string }) {
  const [prompt, setPrompt] = useState(first);
  const [harness, setHarness] = useState("");
  const [model, setModel] = useState("");
  const [effort, setEffort] = useState("");
  const [advisor, setAdvisor] = useState("");
  const key = useRef<ReturnType<typeof keyFor>>(undefined);
  const fork = useWrite(JobService.method.forkJob);
  const harnesses = useHarnesses();
  const empty = emptyMeans(harnesses, job, harness);
  const runs = harness || job.harness;
  const pending = fork.isPending;
  const failure = errorText(fork.error);

  function changeHarness(value: string) {
    setHarness(value);
    setModel("");
    setEffort("");
    setAdvisor("");
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!prompt.trim() || pending) return;
    const fields = { jobId: job.id, prompt: prompt.trim(), harness, model: model.trim(), effort, advisor: advisor.trim() };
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
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label="Harness" optional>
          <Select id="fork-harness" value={harness} onChange={event => changeHarness(event.target.value)} disabled={pending}>
            <option value="">{empty.harness}</option>
            {harnessOptions(harnesses).filter(item => item.name !== job.harness).map(item => <option key={item.name} value={item.name}>{item.label}</option>)}
          </Select>
        </Field>
        <Field label="Model" optional>
          <Input id="fork-model" value={model} onChange={event => setModel(event.target.value)} placeholder={empty.model} autoComplete="off" spellCheck={false} disabled={pending} />
        </Field>
        <Field label="Effort" optional>
          <EffortSelect id="fork-effort" harness={runs} value={effort} onValue={setEffort} unset={empty.effort} disabled={pending} />
        </Field>
        <Field label="Advisor" optional>
          <AdvisorInput id="fork-advisor" harness={runs} value={advisor} onValue={setAdvisor} unset={empty.advisor} disabled={pending} />
        </Field>
      </div>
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
