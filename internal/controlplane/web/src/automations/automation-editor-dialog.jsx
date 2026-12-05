import React, { useRef } from "react";
import { LoaderCircle } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { ErrorBanner } from "@/components/ui/error-banner";
import { api } from "../api.js";
import { automationPath, automationPayload, canSaveAutomation } from "../automations.js";
import { AutomationFields } from "./automation-fields.jsx";
import { useAutomationForm, useSubmit } from "./use-automation-form.js";

const formId = "automation-edit-form";

// AutomationEditorDialog creates an automation, or edits one saved in Jidoka.
// The dialog traps focus, Escape closes it, and focus goes back to the button
// that opened it. While the request is out it cannot be closed, so the save
// is not abandoned half seen.
export function AutomationEditorDialog({ automation, onlineHarnesses, onClose, onSaved, onSignedOut }) {
  const editing = Boolean(automation);
  const flow = useAutomationForm(automation, onSignedOut);
  const { pending, error, submit } = useSubmit(onSignedOut);
  const nameRef = useRef(null);
  const promptRef = useRef(null);
  const { form, inputs, selectedPipeline, loadError, retrying, retry } = flow;

  // runs_on is not edited here, but saving must not drop it.
  const saving = { ...form, runs_on: automation?.runs_on };
  const ready = canSaveAutomation(saving, { requireName: !editing, pipelineInputs: inputs }) && !pending;

  function save(event) {
    event.preventDefault();
    if (!ready) return;
    const body = automationPayload(saving, { includeName: !editing, pipelineInputs: selectedPipeline ? inputs : undefined });
    submit(
      () => api(editing ? automationPath(automation.name) : "/api/v1/automations", { method: editing ? "PUT" : "POST", body }),
      () => {
        onSaved?.();
        onClose();
      },
    );
  }

  function saveOnShortcut(event) {
    if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) save(event);
  }

  return <Dialog open onOpenChange={open => { if (!open && !pending) onClose(); }}>
    <DialogContent
      title={editing ? `Edit ${automation.name}` : "New automation"}
      description={editing ? "Changes apply to future runs" : "Save a reusable job template you can run by hand or on a schedule"}
      onOpenAutoFocus={event => {
        event.preventDefault();
        (editing ? promptRef : nameRef).current?.focus();
      }}
      footer={<>
        <span className="mr-auto text-xs text-text-tertiary max-sm:hidden">Ctrl or ⌘ + Enter</span>
        <Button onClick={onClose} disabled={pending}>Cancel</Button>
        <Button type="submit" form={formId} variant="primary" disabled={!ready} aria-busy={pending || undefined}>
          {pending && <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" />}
          {pending ? "Saving" : editing ? "Save changes" : "Create automation"}
        </Button>
      </>}
    >
      <form id={formId} onSubmit={save} className="flex flex-col gap-4">
        {loadError && <ErrorBanner message={loadError} onRetry={retry} retrying={retrying} />}
        <AutomationFields mode="edit" creating={!editing} flow={flow} onlineHarnesses={onlineHarnesses} pending={pending} onShortcut={saveOnShortcut} nameRef={nameRef} promptRef={promptRef} />
        {error && <ErrorBanner message={error} />}
      </form>
    </DialogContent>
  </Dialog>;
}
