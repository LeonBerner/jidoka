import { useEffect, useRef, useState } from "react";
import { JobService } from "@/gen/jidoka/v1/jobs_pb";
import { onlineHarnessSet } from "../automations";
import { canStart, createJobRequest, fieldErrors, formStart, initialInputValues, keyFor, pipelineInputs, type DraftFields } from "../new-job";
import { errorText, useWrite } from "../query";
import { jobHref } from "../routes";
import type { RunOptions } from "./use-run-options";

// useJobDraft holds a job a person is about to start, from the New job form or
// Home's composer: its repository, pipeline, inputs, harness, model and prompt,
// and the CreateJob request that starts it. Given fields, as from Start one
// like this, it opens with them. A field it cannot start without says so once
// check or start has been tried.
export function useJobDraft(options: RunOptions, fields?: DraftFields) {
  const [opened] = useState(() => formStart(options, fields));
  const [pipeline, setPipeline] = useState(opened.pipeline);
  const [repo, setRepo] = useState(opened.repo);
  const [baseBranch, setBaseBranch] = useState(opened.baseBranch);
  const [inputs, setInputs] = useState(opened.inputs);
  const [harness, setHarness] = useState(opened.harness);
  const [model, setModel] = useState(opened.model);
  const [prompt, setPrompt] = useState(opened.prompt);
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
  const errors = fieldErrors({ prompt, inputs, pipelineInputs: declaredInputs });

  function changePipeline(next: string) {
    setPipeline(next);
    setChecked(false);
    setInputs(initialInputValues(options.pipelines.find(item => item.name === next)));
  }

  function changeHarness(next: string) {
    setHarness(next);
    if (next !== harness) setModel("");
  }

  // check shows what the draft cannot start without, and returns the first of
  // it, as a key of fieldErrors, or "" when it can start.
  function check(): string {
    setChecked(true);
    return canStart({ pipeline, repo, prompt, inputs, pipelineInputs: declaredInputs }) ? "" : Object.keys(errors)[0] ?? "";
  }

  // start starts the job and opens it. It returns the first field to fix when
  // the draft cannot start, and "" otherwise.
  async function start(): Promise<string> {
    if (pending) return "";
    const fix = check();
    if (fix || !pipeline || !repo) return fix;
    setPending(true);
    setError("");
    const fields = { pipeline, repo, prompt, ...(declaredInputs.length > 0 && { inputs }), baseBranch, harness, model };
    lastKey.current = keyFor(lastKey.current, fields);
    try {
      const { job } = await createJob.mutateAsync(createJobRequest({ key: lastKey.current.key, pipeline, repo, baseBranch, prompt, inputs, pipelineInputs: declaredInputs, harness, model }));
      if (mounted.current && job) window.location.hash = jobHref(job.id);
    } catch (failure) {
      if (!mounted.current) return "";
      setError(errorText(failure));
      setPending(false);
    }
    return "";
  }

  return {
    pipeline, repo, baseBranch, inputs, harness, model, prompt,
    chosen,
    declaredInputs,
    onlineHarnesses: onlineHarnessSet(options.runners),
    errors: checked ? errors : {},
    pending,
    error,
    setRepo, setBaseBranch, setModel, setPrompt,
    setInput: (name: string, value: string) => setInputs(current => ({ ...current, [name]: value })),
    changePipeline,
    changeHarness,
    check,
    start,
  };
}

// JobDraft is what useJobDraft hands a form.
export type JobDraft = ReturnType<typeof useJobDraft>;
