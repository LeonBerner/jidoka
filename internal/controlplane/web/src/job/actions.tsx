import React, { useEffect, useRef, useState, type ComponentType } from "react";
import { Ban, LoaderCircle, Play, RotateCcw, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { ConfirmInline } from "@/components/ui/confirm-inline";
import { describeError, jobs, SignedOutError } from "../client";

type Done = () => Promise<void> | void;

// useAction runs one request at a time for a header action: it names what is
// busy, keeps the error to show, and signs out on a 401 instead of showing it.
function useAction(onSignedOut?: () => void) {
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");
  async function run(name: string, request: () => Promise<unknown>) {
    setBusy(name);
    setError("");
    try {
      await request();
      return true;
    } catch (failure) {
      if (failure instanceof SignedOutError) onSignedOut?.();
      else setError(describeError(failure));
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
// failed attempt saved a checkpoint, from the step that failed.
export function RunAgain({ jobId, fromStep = "", onDone, onSignedOut }: { jobId: string; fromStep?: string; onDone?: Done; onSignedOut?: () => void }) {
  const { busy, error, run } = useAction(onSignedOut);
  async function rerun(step: string) {
    if (await run(step ? "resume" : "full", () => jobs.rerunJob({ jobId, fromStep: step }))) await onDone?.();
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
export function CancelJob({ jobId, onDone, onSignedOut }: { jobId: string; onDone?: Done; onSignedOut?: () => void }) {
  const { busy, error, run } = useAction(onSignedOut);
  async function cancel() {
    const done = await run("cancel", () => jobs.cancelJob({ jobId }));
    if (done) await onDone?.();
    return done;
  }
  return <>
    <Confirmable icon={Ban} label="Cancel job" question="Cancel this job?" message="Its runner stops the work" confirmLabel="Cancel job" busyLabel="Cancelling" busy={busy === "cancel"} onConfirm={cancel} />
    <ActionError message={error} />
  </>;
}

// DeleteJob removes an ended job for good, then goes back to the jobs list.
export function DeleteJob({ jobId, onSignedOut }: { jobId: string; onSignedOut?: () => void }) {
  const { busy, error, run } = useAction(onSignedOut);
  async function remove() {
    const done = await run("delete", () => jobs.deleteJob({ jobId }));
    if (done) window.location.hash = "#/jobs";
    return done;
  }
  return <>
    <Confirmable icon={Trash2} label="Delete job" question="Delete this job?" message="Its attempts, logs and history go for good" confirmLabel="Delete job" busyLabel="Deleting" busy={busy === "delete"} onConfirm={remove} />
    <ActionError message={error} />
  </>;
}
