import { useRef, type FormEvent, type KeyboardEvent } from "react";
import { LoaderCircle } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { ErrorBanner } from "@/components/ui/error-banner";
import { AutomationService, type Automation } from "@/gen/jidoka/v1/automations_pb";
import { automationSpec, canSaveAutomation } from "../automations";
import { useWrite } from "../query";
import { AutomationFields } from "./automation-fields";
import { useAutomationForm, useSubmit } from "./use-automation-form";

const formId = "automation-edit-form";

type AutomationEditorDialogProps = {
  automation: Automation | null;
  onlineHarnesses: Set<string>;
  onClose: () => void;
};

// AutomationEditorDialog creates an automation, or edits one saved in Jidoka.
// The dialog traps focus, Escape closes it, and focus goes back to the button
// that opened it. While the request is out it cannot be closed, so the save
// is not abandoned half seen.
export function AutomationEditorDialog({ automation, onlineHarnesses, onClose }: AutomationEditorDialogProps) {
  const flow = useAutomationForm(automation);
  const { pending, error, submit } = useSubmit();
  // A saved automation refreshes the list behind the dialog before it closes.
  const createAutomation = useWrite(AutomationService.method.createAutomation);
  const updateAutomation = useWrite(AutomationService.method.updateAutomation);
  const nameRef = useRef<HTMLInputElement>(null);
  const promptRef = useRef<HTMLTextAreaElement>(null);
  const { form, inputs, selectedPipeline, loadError, retrying, retry } = flow;
  const ready = canSaveAutomation(form, { requireName: !automation, pipelineInputs: inputs }) && !pending;

  function save(event: FormEvent | KeyboardEvent) {
    event.preventDefault();
    if (!ready) return;
    // runs_on is not edited here, but saving must not drop it.
    const spec = automationSpec(form, { pipelineInputs: selectedPipeline ? inputs : undefined, runsOn: automation?.spec?.runsOn });
    submit(
      async () => {
        if (automation) await updateAutomation.mutateAsync({ name: automation.name, spec });
        else await createAutomation.mutateAsync({ name: form.name.trim(), spec });
      },
      onClose,
    );
  }

  function saveOnShortcut(event: KeyboardEvent) {
    if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) save(event);
  }

  return <Dialog open onOpenChange={(open: boolean) => { if (!open && !pending) onClose(); }}>
    <DialogContent
      title={automation ? `Edit ${automation.name}` : "New automation"}
      description={automation ? "Changes apply to future runs" : "Save a reusable job template you can run by hand or on a schedule"}
      onOpenAutoFocus={(event: Event) => {
        event.preventDefault();
        (automation ? promptRef : nameRef).current?.focus();
      }}
      footer={<>
        <span className="mr-auto text-xs text-text-tertiary max-sm:hidden">Ctrl or ⌘ + Enter</span>
        <Button onClick={onClose} disabled={pending}>Cancel</Button>
        <Button type="submit" form={formId} variant="primary" disabled={!ready} aria-busy={pending || undefined}>
          {pending && <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" />}
          {pending ? "Saving" : automation ? "Save changes" : "Create automation"}
        </Button>
      </>}
    >
      <form id={formId} onSubmit={save} className="flex flex-col gap-4">
        {loadError && <ErrorBanner message={loadError} onRetry={retry} retrying={retrying} />}
        <AutomationFields mode="edit" creating={!automation} flow={flow} onlineHarnesses={onlineHarnesses} pending={pending} onShortcut={saveOnShortcut} nameRef={nameRef} promptRef={promptRef} />
        {error && <ErrorBanner message={error} />}
      </form>
    </DialogContent>
  </Dialog>;
}
