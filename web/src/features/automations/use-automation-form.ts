import { useEffect, useRef, useState } from "react";
import type { Automation } from "@/gen/jidoka/v1/automations_pb";
import type { AutomationForm } from "@/shared/automations";
import { changeHarness, changePipeline, declaredInputs, findPipeline, formFromAutomation, resetToSaved, withOptions } from "./automation-form";
import { useEditorOptions } from "./use-automation-options";

export function useAutomationForm(saved: Automation | null | undefined) {
  const loaded = useEditorOptions();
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

export type AutomationFlow = ReturnType<typeof useAutomationForm>;
