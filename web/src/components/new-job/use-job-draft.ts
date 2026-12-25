import { useEffect, useRef, useState } from "react";
import { JobService } from "@/gen/jidoka/v1/jobs_pb";
import { onlineHarnessSet } from "@/shared/runners";
import { canStart, createJobRequest, fieldErrors, formStart, initialInputValues, keyFor, pipelineInputs, type DraftFields } from "@/shared/new-job";
import { withHarness } from "@/shared/agent-options";
import { harnessOptions, modelPlaceholder, useHarnesses } from "@/shared/harnesses";
import { errorText, useWrite } from "@/api/query";
import { jobHref } from "@/routes";
import type { RunOptions } from "./use-run-options";

export function useJobDraft(run: RunOptions, fields?: DraftFields) {
  const harnesses = useHarnesses();
  const [opened] = useState(() => formStart(run, harnesses, fields));
  const [pipeline, setPipeline] = useState(opened.pipeline);
  const [repo, setRepo] = useState(opened.repo);
  const [baseBranch, setBaseBranch] = useState(opened.baseBranch);
  const [inputs, setInputs] = useState(opened.inputs);
  const [options, setOptions] = useState(opened.options);
  const [prompt, setPrompt] = useState(opened.prompt);
  const [checked, setChecked] = useState(false);
  const [error, setError] = useState("");
  const [pending, setPending] = useState(false);
  const lastKey = useRef<{ key: string; fields: string } | null>(null);
  const createJob = useWrite(JobService.method.createJob);
  const mounted = useRef(true);
  useEffect(() => () => { mounted.current = false; }, []);

  const chosen = run.pipelines.find(item => item.name === pipeline);
  const declaredInputs = pipelineInputs(chosen);
  const errors = fieldErrors({ prompt, inputs, pipelineInputs: declaredInputs });

  function changePipeline(next: string) {
    setPipeline(next);
    setChecked(false);
    setInputs(initialInputValues(run.pipelines.find(item => item.name === next)));
  }

  function check(): string {
    setChecked(true);
    return canStart({ pipeline, repo, prompt, inputs, pipelineInputs: declaredInputs }) ? "" : Object.keys(errors)[0] ?? "";
  }

  async function start(): Promise<string> {
    if (pending) return "";
    const fix = check();
    if (fix || !pipeline || !repo) return fix;
    setPending(true);
    setError("");
    const fields = { pipeline, repo, prompt, ...(declaredInputs.length > 0 && { inputs }), baseBranch, ...options };
    lastKey.current = keyFor(lastKey.current, fields);
    try {
      const { job } = await createJob.mutateAsync(createJobRequest({ key: lastKey.current.key, pipeline, repo, baseBranch, prompt, inputs, pipelineInputs: declaredInputs, options }));
      if (mounted.current && job) window.location.hash = jobHref(job.id);
    } catch (failure) {
      if (!mounted.current) return "";
      setError(errorText(failure));
      setPending(false);
    }
    return "";
  }

  return {
    pipeline, repo, baseBranch, inputs, options, prompt,
    chosen,
    declaredInputs,
    harnessOptions: harnessOptions(harnesses, options.harness, onlineHarnessSet(run.runners)),
    modelPlaceholder: modelPlaceholder(harnesses, options.harness),
    errors: checked ? errors : {},
    pending,
    error,
    setRepo, setBaseBranch, setOptions, setPrompt,
    setInput: (name: string, value: string) => setInputs(current => ({ ...current, [name]: value })),
    changePipeline,
    changeHarness: (harness: string) => setOptions(current => withHarness(current, harness)),
    check,
    start,
  };
}

export type JobDraft = ReturnType<typeof useJobDraft>;
