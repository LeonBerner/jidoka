import { useEffect, useRef, useState } from "react";
import { JobService } from "@/gen/jidoka/v1/jobs_pb";
import { onlineHarnessSet } from "@/shared/automations";
import { canStart, createJobRequest, fieldErrors, formStart, initialInputValues, keyFor, pipelineInputs, type DraftFields } from "@/shared/new-job";
import { harnessOptions, modelPlaceholder, useHarnesses } from "@/shared/harnesses";
import { errorText, useWrite } from "@/api/query";
import { jobHref } from "@/routes";
import type { RunOptions } from "./use-run-options";

export function useJobDraft(options: RunOptions, fields?: DraftFields) {
  const harnesses = useHarnesses();
  const [opened] = useState(() => formStart(options, harnesses, fields));
  const [pipeline, setPipeline] = useState(opened.pipeline);
  const [repo, setRepo] = useState(opened.repo);
  const [baseBranch, setBaseBranch] = useState(opened.baseBranch);
  const [inputs, setInputs] = useState(opened.inputs);
  const [harness, setHarness] = useState(opened.harness);
  const [model, setModel] = useState(opened.model);
  const [effort, setEffort] = useState(opened.effort);
  const [advisor, setAdvisor] = useState(opened.advisor);
  const [prompt, setPrompt] = useState(opened.prompt);
  const [checked, setChecked] = useState(false);
  const [error, setError] = useState("");
  const [pending, setPending] = useState(false);
  const lastKey = useRef<{ key: string; fields: string } | null>(null);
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
    if (next === harness) return;
    setModel("");
    setEffort("");
    setAdvisor("");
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
    const fields = { pipeline, repo, prompt, ...(declaredInputs.length > 0 && { inputs }), baseBranch, harness, model, effort, advisor };
    lastKey.current = keyFor(lastKey.current, fields);
    try {
      const { job } = await createJob.mutateAsync(createJobRequest({ key: lastKey.current.key, pipeline, repo, baseBranch, prompt, inputs, pipelineInputs: declaredInputs, harness, model, effort, advisor }));
      if (mounted.current && job) window.location.hash = jobHref(job.id);
    } catch (failure) {
      if (!mounted.current) return "";
      setError(errorText(failure));
      setPending(false);
    }
    return "";
  }

  return {
    pipeline, repo, baseBranch, inputs, harness, model, effort, advisor, prompt,
    chosen,
    declaredInputs,
    harnessOptions: harnessOptions(harnesses, harness, onlineHarnessSet(options.runners)),
    modelPlaceholder: modelPlaceholder(harnesses, harness),
    errors: checked ? errors : {},
    pending,
    error,
    setRepo, setBaseBranch, setModel, setEffort, setAdvisor, setPrompt,
    setInput: (name: string, value: string) => setInputs(current => ({ ...current, [name]: value })),
    changePipeline,
    changeHarness,
    check,
    start,
  };
}

export type JobDraft = ReturnType<typeof useJobDraft>;
