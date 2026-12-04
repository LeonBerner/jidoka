import React, { useEffect, useRef, useState } from "react";
import { Ban, LoaderCircle, Play, RotateCcw, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { ConfirmInline } from "@/components/ui/confirm-inline";
import { api, SignedOutError } from "../api.js";

const ticketPath = id => `/api/v1/tickets/${encodeURIComponent(id)}`;

// useAction runs one request at a time for a header action: it names what is
// busy, keeps the error to show, and signs out on a 401 instead of showing it.
function useAction(onSignedOut) {
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");
  async function run(name, request) {
    setBusy(name);
    setError("");
    try {
      await request();
      return true;
    } catch (failure) {
      if (failure instanceof SignedOutError) onSignedOut?.();
      else setError(failure.message);
      return false;
    } finally {
      setBusy("");
    }
  }
  return { busy, error, run };
}

function ActionError({ message }) {
  if (!message) return null;
  return <p role="alert" className="basis-full text-sm text-pretty text-(--status-stopped-fg) sm:text-right">{message}</p>;
}

// Confirmable is a destructive action's button, which asks in place before it
// acts. Escape, Keep, or the action finishing puts the button back with focus
// on it, so the keyboard never drops to the page.
function Confirmable({ icon: Icon, label, question, message, confirmLabel, busyLabel, busy, onConfirm }) {
  const [confirming, setConfirming] = useState(false);
  const group = useRef(null);
  const trigger = useRef(null);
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
export function RunAgain({ ticketID, fromStep = "", onDone, onSignedOut }) {
  const { busy, error, run } = useAction(onSignedOut);
  async function rerun(step) {
    const options = step ? { method: "POST", body: { from_step: step } } : { method: "POST" };
    if (await run(step ? "resume" : "full", () => api(`${ticketPath(ticketID)}/rerun`, options))) await onDone?.();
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
export function CancelJob({ ticketID, onDone, onSignedOut }) {
  const { busy, error, run } = useAction(onSignedOut);
  async function cancel() {
    const done = await run("cancel", () => api(`${ticketPath(ticketID)}/cancel`, { method: "POST" }));
    if (done) await onDone?.();
    return done;
  }
  return <>
    <Confirmable icon={Ban} label="Cancel job" question="Cancel this job?" message="Its runner stops the work" confirmLabel="Cancel job" busyLabel="Cancelling" busy={busy === "cancel"} onConfirm={cancel} />
    <ActionError message={error} />
  </>;
}

// DeleteJob removes an ended job for good, then goes back to the jobs list.
export function DeleteJob({ ticketID, onSignedOut }) {
  const { busy, error, run } = useAction(onSignedOut);
  async function remove() {
    const done = await run("delete", () => api(ticketPath(ticketID), { method: "DELETE" }));
    if (done) window.location.hash = "#/jobs";
    return done;
  }
  return <>
    <Confirmable icon={Trash2} label="Delete job" question="Delete this job?" message="Its attempts, logs and history go for good" confirmLabel="Delete job" busyLabel="Deleting" busy={busy === "delete"} onConfirm={remove} />
    <ActionError message={error} />
  </>;
}
