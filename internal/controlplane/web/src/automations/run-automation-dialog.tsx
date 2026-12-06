import { useRef, type FormEvent, type KeyboardEvent } from "react";
import { LoaderCircle, Play } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Notice } from "@/components/ui/notice";
import { AutomationService, type Automation } from "@/gen/jidoka/v1/automations_pb";
import { JobService, type Job } from "@/gen/jidoka/v1/jobs_pb";
import { canRunAutomation, isRunEdited, runAutomationRequest } from "../automations";
import { jobState } from "../jobs";
import { useWrite } from "../query";
import { jobHref } from "../routes";
import { AutomationFields } from "./automation-fields";
import { useAutomationForm, useSubmit } from "./use-automation-form";

const formId = "automation-run-form";

// ActiveRun says the automation already has a run going, which starting it now
// opens instead of queuing a second.
function ActiveRun({ job }: { job: Job }) {
  const state = jobState(job);
  return <Notice state={state === "running" ? "running" : "queued"}>
    This automation already has an active run (<a href={jobHref(job.id)}>{state === "running" ? "running" : "queued"}</a>). Starting now will open it instead of queuing a duplicate.
  </Notice>;
}

type RunAutomationDialogProps = {
  automation: Automation;
  onlineHarnesses: Set<string>;
  onClose: () => void;
};

// RunAutomationDialog starts one run of an automation, with any field changed
// for that run alone. The saved automation is never modified. Closing is
// blocked while the run is starting, and a started run opens in Jobs.
export function RunAutomationDialog({ automation, onlineHarnesses, onClose }: RunAutomationDialogProps) {
  const flow = useAutomationForm(automation);
  const { pending, error, submit } = useSubmit();
  // A run is a job, so the lists of jobs change with the automation's last run.
  const runAutomation = useWrite(AutomationService.method.runAutomation, { invalidates: [AutomationService, JobService] });
  const promptRef = useRef<HTMLTextAreaElement>(null);
  const { form, inputs, loadError, retrying, retry } = flow;

  // A run sends no inputs of its own until its pipeline is known to declare some.
  const current = { ...form, inputs: inputs.length > 0 ? form.inputs : undefined };
  const edited = isRunEdited(current, automation.spec, inputs);
  const ready = canRunAutomation(form.prompt, form.inputs, inputs) && Boolean(form.repository && form.pipeline) && !pending;
  const lastJob = automation.lastJob?.job;
  const active = lastJob && ["running", "queued"].includes(jobState(lastJob)) ? lastJob : null;

  function start(event: FormEvent | KeyboardEvent) {
    event.preventDefault();
    if (!ready) return;
    submit(
      async () => (await runAutomation.mutateAsync(runAutomationRequest(automation.name, current, automation.spec, inputs))).job,
      job => {
        onClose();
        if (job) window.location.hash = jobHref(job.id);
      },
    );
  }

  function startOnShortcut(event: KeyboardEvent) {
    if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) start(event);
  }

  return <Dialog open onOpenChange={(open: boolean) => { if (!open && !pending) onClose(); }}>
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
        {active && <ActiveRun job={active} />}
        <AutomationFields mode="run" flow={flow} onlineHarnesses={onlineHarnesses} pending={pending} onShortcut={startOnShortcut} promptRef={promptRef} edited={edited} />
        {error && <ErrorBanner message={error} />}
      </form>
    </DialogContent>
  </Dialog>;
}
