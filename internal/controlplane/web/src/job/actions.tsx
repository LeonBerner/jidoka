import React, { useEffect, useRef, useState, type ComponentType } from "react";
import { Ban, LoaderCircle, Play, RotateCcw, Trash2 } from "lucide-react";
import { createConnectQueryKey } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { Button } from "@/components/ui/button";
import { ConfirmInline } from "@/components/ui/confirm-inline";
import { JobService } from "@/gen/jidoka/v1/jobs_pb";
import { errorText, keyOf, useWrite } from "../query";

// useAction runs one request at a time for a header action: it names what is
// busy and keeps the error to show. A sign-out shows no error, since the app
// is already on its way to the sign-in screen.
function useAction() {
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");
  async function run(name: string, request: () => Promise<unknown>) {
    setBusy(name);
    setError("");
    try {
      await request();
      return true;
    } catch (failure) {
      setError(errorText(failure));
      return false;
    } finally {
      setBusy("");
    }
  }
  return { busy, error, run };
}

function ActionError({ message }: { message: string }) {
  if (!message) return null;
  return <p role="alert" className="basis-full text-sm text-pretty text-(--status-stopped-fg) sm:text-right">{message}</p>;
}

// Confirmable is a destructive action's button, which asks in place before it
// acts. Escape, Keep, or the action finishing puts the button back with focus
// on it, so the keyboard never drops to the page.
function Confirmable({ icon: Icon, label, question, message, confirmLabel, busyLabel, busy, onConfirm }: {
  icon: ComponentType<{ "aria-hidden": "true" }>;
  label: string;
  question: string;
  message: string;
  confirmLabel: string;
  busyLabel: string;
  busy: boolean;
  onConfirm: () => Promise<boolean>;
}) {
  const [confirming, setConfirming] = useState(false);
  const group = useRef<HTMLSpanElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const backedOut = useRef(false);
  useEffect(() => {
    if (confirming) group.current?.querySelector("button")?.focus();
    else if (backedOut.current) trigger.current?.focus();
  }, [confirming]);

  function back() {
    backedOut.current = true;
    setConfirming(false);
  }
  async function confirm() {
    if (busy) return;
    await onConfirm();
    backedOut.current = true;
    setConfirming(false);
  }

  if (!confirming) {
    return <Button ref={trigger} variant="destructive" size="sm" onClick={() => { backedOut.current = false; setConfirming(true); }}>
      <Icon aria-hidden="true" />{label}
    </Button>;
  }
  return <span ref={group} className="contents" onKeyDown={event => { if (event.key === "Escape" && !busy) back(); }}>
    <ConfirmInline label={question} message={message} confirmLabel={confirmLabel} busyLabel={busyLabel} busy={busy} onConfirm={confirm} onCancel={back} />
  </span>;
}

// RunAgain starts the pipeline again from its first step, or, when the
// failed attempt saved a checkpoint, from the step that failed. Every screen
// that shows the job reads it again once it has started.
export function RunAgain({ jobId, fromStep = "" }: { jobId: string; fromStep?: string }) {
  const { busy, error, run } = useAction();
  const rerunJob = useWrite(JobService.method.rerunJob);
  async function rerun(step: string) {
    await run(step ? "resume" : "full", () => rerunJob.mutateAsync({ jobId, fromStep: step }));
  }
  const spinner = <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" />;
  return <>
    {fromStep && <Button variant="primary" size="sm" onClick={() => rerun(fromStep)} disabled={Boolean(busy)} aria-busy={busy === "resume" || undefined}>
      {busy === "resume" ? spinner : <Play aria-hidden="true" />}
      {busy === "resume" ? "Starting" : `Retry from ${fromStep}`}
    </Button>}
    <Button variant={fromStep ? "secondary" : "primary"} size="sm" onClick={() => rerun("")} disabled={Boolean(busy)} aria-busy={busy === "full" || undefined}>
      {busy === "full" ? spinner : <RotateCcw aria-hidden="true" />}
      {busy === "full" ? "Starting" : "Run again"}
    </Button>
    <ActionError message={error} />
  </>;
}

// CancelJob stops a job that is running, queued, at a gate or holding its
// pull request for review.
export function CancelJob({ jobId }: { jobId: string }) {
  const { busy, error, run } = useAction();
  const cancelJob = useWrite(JobService.method.cancelJob);
  async function cancel() {
    return run("cancel", () => cancelJob.mutateAsync({ jobId }));
  }
  return <>
    <Confirmable icon={Ban} label="Cancel job" question="Cancel this job?" message="Its runner stops the work" confirmLabel="Cancel job" busyLabel="Cancelling" busy={busy === "cancel"} onConfirm={cancel} />
    <ActionError message={error} />
  </>;
}

// DeleteJob removes an ended job for good, then goes back to the jobs list.
// The job is forgotten, not read again, since there is nothing left to read,
// and the lists that held it are asked again as the list opens.
export function DeleteJob({ jobId }: { jobId: string }) {
  const { busy, error, run } = useAction();
  const client = useQueryClient();
  const deleteJob = useWrite(JobService.method.deleteJob, { invalidates: [] });
  async function remove() {
    const done = await run("delete", () => deleteJob.mutateAsync({ jobId }));
    if (done) {
      client.removeQueries({ queryKey: createConnectQueryKey({ schema: JobService.method.getJob, input: { jobId }, cardinality: "finite" }) });
      client.invalidateQueries({ queryKey: keyOf(JobService.method.listJobs) });
      window.location.hash = "#/jobs";
    }
    return done;
  }
  return <>
    <Confirmable icon={Trash2} label="Delete job" question="Delete this job?" message="Its attempts, logs and history go for good" confirmLabel="Delete job" busyLabel="Deleting" busy={busy === "delete"} onConfirm={remove} />
    <ActionError message={error} />
  </>;
}
