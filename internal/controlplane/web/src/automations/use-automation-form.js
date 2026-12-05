import { useEffect, useRef, useState } from "react";
import { SignedOutError } from "../api.js";
import { changeHarness, changePipeline, declaredInputs, findPipeline, formFromAutomation, resetToSaved, withOptions } from "./automation-form.js";
import { useEditorOptions } from "./use-automation-options.js";

// useAutomationForm holds the form a dialog edits and the options it chooses
// from. The options fill the gaps the form left once, when they first arrive,
// and never overwrite a choice after that. saved is the automation the form
// started from, or null for a new one.
export function useAutomationForm(saved, onSignedOut) {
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
    set: field => value => setForm(current => ({ ...current, [field]: value })),
    setVar: (name, value) => setForm(current => ({ ...current, vars: { ...current.vars, [name]: value } })),
    choosePipeline: name => setForm(current => changePipeline(current, name, pipelines, saved)),
    chooseHarness: harness => setForm(current => changeHarness(current, harness)),
    reset: () => setForm(resetToSaved(saved, pipelines)),
  };
}

// useSubmit runs a dialog's request: it is pending until it fails, and a
// failure shows its message in the dialog. A request that works leaves the
// dialog pending, since the caller closes it. Signing out is the shell's to
// handle.
export function useSubmit(onSignedOut) {
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  async function submit(request) {
    setPending(true);
    setError("");
    try {
      await request();
    } catch (failure) {
      if (failure instanceof SignedOutError) onSignedOut?.();
      else setError(failure.message);
      setPending(false);
    }
  }
  return { pending, error, submit };
}
