import React, { useState } from "react";
import { Check, LoaderCircle, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Code, CodeBlock } from "@/components/ui/code";
import { Input } from "@/components/ui/input";
import { PanelSection } from "@/components/ui/panel";
import { StatusIcon } from "@/components/ui/status-icon";
import { cn, focusRing } from "@/lib/utils";
import { SignedOutError } from "../api.js";
import { relativeTime, useNow } from "../display.jsx";
import { decideGate } from "../inbox.js";

// formatCountdown formats the time left until a gate times out.
export function formatCountdown(value, now = Date.now()) {
  const time = Date.parse(value);
  if (!Number.isFinite(time)) return "";
  const remaining = time - now;
  if (remaining <= 0) return "Timed out";
  const seconds = Math.ceil(remaining / 1000);
  if (seconds < 60) return `${seconds}s`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes}m ${seconds % 60}s`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours}h ${minutes % 60}m`;
  const days = Math.floor(hours / 24);
  const remHours = hours % 24;
  return remHours ? `${days}d ${remHours}h` : `${days}d`;
}

const spinner = <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" />;

// GatePanel is the question a paused job asks a person, and the one place on
// the page to answer it. It is the first thing under the title, edged in the
// attention colour, with the question set larger than anything but the title.
// Its details are text in a well, never markup. A viewer reads it and cannot
// decide.
export function GatePanel({ ticket, canRun, onDone, onSignedOut }) {
  const gate = ticket.gate || {};
  const now = useNow(Boolean(gate.waiting_since || gate.timeout_at));
  const [reason, setReason] = useState("");
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");

  async function decide(action) {
    setBusy(action);
    setError("");
    try {
      await decideGate(ticket.id, action, reason);
      setReason("");
      await onDone?.();
    } catch (failure) {
      if (failure instanceof SignedOutError) onSignedOut?.();
      else setError(failure.message);
    } finally {
      setBusy("");
    }
  }

  const countdown = gate.timeout_at ? formatCountdown(gate.timeout_at, now) : "";
  return <section data-gate aria-labelledby="job-gate" className="min-w-0 rounded-container border border-(--status-attention) bg-background-surface shadow-(--shadow-low)">
    <header className="flex min-h-(--size-row-default) flex-wrap items-center justify-between gap-x-4 gap-y-1 border-b border-border-subtle bg-(--status-attention-tint) px-4 py-2">
      <div className="flex min-w-0 flex-wrap items-center gap-2">
        <StatusIcon state="attention" />
        <h2 id="job-gate" className="text-md font-semibold text-(--status-attention-fg)">Gate</h2>
        {gate.step && <Code data-gate-step>{gate.step}</Code>}
      </div>
      {(gate.waiting_since || countdown) && <p className="flex flex-wrap gap-x-4 text-sm text-(--status-attention-fg) tabular-nums">
        {gate.waiting_since && <span>Paused <time dateTime={gate.waiting_since} title={gate.waiting_since}>{relativeTime(gate.waiting_since, now)}</time></span>}
        {countdown && <span className="font-medium">{countdown === "Timed out" ? "Timed out" : <>Times out in <time dateTime={gate.timeout_at} title={gate.timeout_at}>{countdown}</time></>}</span>}
      </p>}
    </header>
    <PanelSection className="gap-4">
      {gate.message && <p className="max-w-(--size-prose) text-md font-medium text-pretty text-text-primary">{gate.message}</p>}
      {gate.details && <CodeBlock data-gate-details tabIndex={0} aria-label="Gate details" className={cn("max-h-96", focusRing)}>{gate.details}</CodeBlock>}
      {canRun && <div className="flex min-w-0 flex-col gap-2 sm:flex-row sm:items-center">
        <Input value={reason} onChange={event => setReason(event.target.value)} placeholder="Optional reason" aria-label="Reason" disabled={Boolean(busy)} className="sm:flex-1" />
        <div className="flex gap-2">
          <Button variant="primary" onClick={() => decide("approve")} disabled={Boolean(busy)} aria-busy={busy === "approve" || undefined}>
            {busy === "approve" ? spinner : <Check aria-hidden="true" />}
            {busy === "approve" ? "Approving" : "Approve"}
          </Button>
          <Button variant="destructive" onClick={() => decide("deny")} disabled={Boolean(busy)} aria-busy={busy === "deny" || undefined}>
            {busy === "deny" ? spinner : <X aria-hidden="true" />}
            {busy === "deny" ? "Denying" : "Deny"}
          </Button>
        </div>
      </div>}
      {error && <p role="alert" className="text-sm text-(--status-stopped-fg)">{error}</p>}
    </PanelSection>
  </section>;
}
