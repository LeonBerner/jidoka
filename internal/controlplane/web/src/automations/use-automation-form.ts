import { useEffect, useRef, useState } from "react";
import type { Automation } from "@/gen/jidoka/v1/automations_pb";
import type { AutomationForm } from "../automations";
import { describeError, SignedOutError } from "../client";
import { changeHarness, changePipeline, declaredInputs, findPipeline, formFromAutomation, resetToSaved, withOptions } from "./automation-form";
import { useEditorOptions } from "./use-automation-options";

// useAutomationForm holds the form a dialog edits and the options it chooses
// from. The options fill the gaps the form left once, when they first arrive,
// and never overwrite a choice after that. saved is the automation the form
// started from, or null for a new one.
export function useAutomationForm(saved: Automation | null | undefined, onSignedOut?: () => void) {
  const loaded = useEditorOptions(onSignedOut);
  const { options } = loaded;
  const [form, setForm] = useState(() => formFromAutomation(saved));
  const filled = useRef(false);

  useEffect(() => {
    if (!options || filled.current) return;
    filled.current = true;
    setForm(current => withOptions(current, options, saved));
  }, [options, saved]);

  const pipelines = options?.pipelines ?? [];
  const selectedPipeline = findPipeline(pipelines, form.pipeline);
  return {
    ...loaded,
    form,
    selectedPipeline,
    inputs: declaredInputs(form, pipelines),
    set: <Field extends keyof AutomationForm>(field: Field) => (value: AutomationForm[Field]) => setForm(current => ({ ...current, [field]: value })),
    setInput: (name: string, value: string) => setForm(current => ({ ...current, inputs: { ...current.inputs, [name]: value } })),
    choosePipeline: (name: string) => setForm(current => changePipeline(current, name, pipelines, saved)),
    chooseHarness: (harness: string) => setForm(current => changeHarness(current, harness)),
    reset: () => setForm(resetToSaved(saved, pipelines)),
  };
}

// AutomationFlow is what useAutomationForm hands the dialog and its fields.
export type AutomationFlow = ReturnType<typeof useAutomationForm>;

// useSubmit runs a dialog's request: it is pending until it fails, and a
// failure shows its message in the dialog. A request that works leaves the
// dialog pending and hands its result to done, which closes it. If the dialog
// went away while the request was out, done never runs, so a run that starts
// late does not pull the person back from wherever they went. Signing out is
// the shell's to handle.
export function useSubmit(onSignedOut?: () => void) {
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => { mounted.current = false; };
  }, []);
  async function submit<Result>(request: () => Promise<Result>, done: (result: Result) => void) {
    setPending(true);
    setError("");
    try {
      const result = await request();
      if (mounted.current) done(result);
    } catch (failure) {
      if (!mounted.current) return;
      if (failure instanceof SignedOutError) onSignedOut?.();
      else setError(describeError(failure));
      setPending(false);
    }
  }
  return { pending, error, submit };
}
