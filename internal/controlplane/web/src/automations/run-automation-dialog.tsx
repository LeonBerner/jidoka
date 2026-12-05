import { useRef, type FormEvent, type KeyboardEvent } from "react";
import { LoaderCircle, Play } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Notice } from "@/components/ui/notice";
import { api } from "../api.js";
import { automationRunPath, canRunAutomation, isRunEdited, runAutomationBody } from "../automations.js";
import { jobState } from "../jobs";
import { jobHref } from "../routes";
import { AutomationFields } from "./automation-fields.jsx";
import { ticketAsJob, type LegacyTicket } from "./ticket-job";
import { useAutomationForm, useSubmit } from "./use-automation-form.js";

const formId = "automation-run-form";

// ActiveRun says the automation already has a run going, which starting it now
// opens instead of queuing a second.
function ActiveRun({ ticket, running }: { ticket: LegacyTicket; running: boolean }) {
  const state = jobState(ticketAsJob(ticket, running));
  return <Notice state={state === "running" ? "running" : "queued"}>
    This automation already has an active run (<a href={jobHref(ticket.id)}>{state === "running" ? "running" : "queued"}</a>). Starting now will open it instead of queuing a duplicate.
  </Notice>;
}

// RunAutomationDialog starts one run of an automation, with any field changed
// for that run alone. The saved automation is never modified. Closing is
// blocked while the run is starting, and a started run opens in Jobs.
type RunAutomationDialogProps = {
  automation: { name: string; last_ticket?: LegacyTicket | null; [field: string]: unknown };
  running: Set<string>;
  onlineHarnesses: Set<string>;
  onClose: () => void;
  onSignedOut?: () => void;
};

export function RunAutomationDialog({ automation, running, onlineHarnesses, onClose, onSignedOut }: RunAutomationDialogProps) {
  const flow = useAutomationForm(automation, onSignedOut);
  const { pending, error, submit } = useSubmit(onSignedOut);
  const promptRef = useRef<HTMLTextAreaElement>(null);
  const { form, inputs, loadError, retrying, retry } = flow;

  // A run sends no inputs of its own until its pipeline is known to declare some.
  const current = inputs.length > 0 ? form : { ...form, vars: undefined };
  const edited = isRunEdited(current, automation, inputs);
  const ready = canRunAutomation(form.prompt, form.vars, inputs) && Boolean(form.repo && form.pipeline) && !pending;
  const active = automation.last_ticket?.state === "working" ? automation.last_ticket : null;

  function start(event: FormEvent | KeyboardEvent) {
    event.preventDefault();
    if (!ready) return;
    submit(
      () => api(automationRunPath(automation.name), { method: "POST", body: runAutomationBody(current, automation, inputs) }),
      (ticket: LegacyTicket) => {
        onClose();
        window.location.hash = jobHref(ticket.id);
      },
    );
  }

  function startOnShortcut(event: KeyboardEvent) {
    if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) start(event);
  }

  return <Dialog open onOpenChange={open => { if (!open && !pending) onClose(); }}>
    <DialogContent
      title={`Run ${automation.name}`}
      description="Starts a normal job in Jobs"
      onOpenAutoFocus={(event: Event) => {
        event.preventDefault();
        promptRef.current?.focus();
      }}
      footer={<>
        <span className="mr-auto text-xs text-text-tertiary max-sm:hidden">Ctrl or ⌘ + Enter</span>
        <Button onClick={onClose} disabled={pending}>Cancel</Button>
        <Button type="submit" form={formId} variant="primary" disabled={!ready} aria-busy={pending || undefined}>
          {pending ? <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" /> : <Play aria-hidden="true" />}
          {pending ? "Starting" : "Run now"}
        </Button>
      </>}
    >
      <form id={formId} onSubmit={start} className="flex flex-col gap-4">
        {loadError && <ErrorBanner message={loadError} onRetry={retry} retrying={retrying} />}
        {active && <ActiveRun ticket={active} running={running.has(active.id)} />}
        <AutomationFields mode="run" flow={flow} onlineHarnesses={onlineHarnesses} pending={pending} onShortcut={startOnShortcut} promptRef={promptRef} edited={edited} />
        {error && <ErrorBanner message={error} />}
      </form>
    </DialogContent>
  </Dialog>;
}
