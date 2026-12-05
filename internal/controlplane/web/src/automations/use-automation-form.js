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
// dialog pending and hands its result to done, which closes it. If the dialog
// went away while the request was out, done never runs, so a run that starts
// late does not pull the person back from wherever they went. Signing out is
// the shell's to handle.
export function useSubmit(onSignedOut) {
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => { mounted.current = false; };
  }, []);
  async function submit(request, done) {
    setPending(true);
    setError("");
    try {
      const result = await request();
      if (mounted.current) done(result);
    } catch (failure) {
      if (!mounted.current) return;
      if (failure instanceof SignedOutError) onSignedOut?.();
      else setError(failure.message);
      setPending(false);
    }
  }
  return { pending, error, submit };
}
