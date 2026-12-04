import React, { useState } from "react";
import { Check, LoaderCircle, X } from "lucide-react";
import { StatusBadge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Code } from "@/components/ui/code";
import { EmptyState } from "@/components/ui/empty-state";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Input } from "@/components/ui/input";
import { Panel, PanelSection } from "@/components/ui/panel";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { cn, focusRing } from "@/lib/utils";
import { SignedOutError } from "./api.js";
import { relativeTime } from "./display.jsx";
import { canDecideGates, decideGate } from "./inbox.js";
import { formatCountdown } from "./job/gate-panel.jsx";
import { jobHref } from "./routes.js";

const titleLink = cn("font-medium text-text-primary underline-offset-2 hover:underline", focusRing);

// GateItem is one job paused at a gate, with its question and the decision.
function GateItem({ ticket, now, onDecided, onSignedOut }) {
  const gate = ticket.gate || {};
  const [reason, setReason] = useState("");
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");
  const countdown = gate.timeout_at ? formatCountdown(gate.timeout_at, now) : "";

  async function decide(action) {
    setBusy(action);
    setError("");
    try {
      await decideGate(ticket.id, action, reason);
      await onDecided?.();
    } catch (failure) {
      if (failure instanceof SignedOutError) onSignedOut?.();
      else setError(failure.message);
    } finally {
      setBusy("");
    }
  }

  const reasonID = `inbox-reason-${ticket.id}`;
  return <PanelSection role="group" data-inbox-gate={ticket.id} aria-labelledby={`inbox-gate-${ticket.id}`}>
    <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
      <StatusBadge state="attention">Needs approval</StatusBadge>
      <a id={`inbox-gate-${ticket.id}`} href={jobHref(ticket.id)} className={cn(titleLink, "min-w-0 text-base text-pretty")}>{ticket.title || ticket.id}</a>
    </div>
    <dl className="flex flex-wrap gap-x-6 gap-y-1 text-sm text-text-secondary">
      <div className="flex gap-2"><dt>Repository</dt><dd className="text-text-primary">{ticket.repo}</dd></div>
      {gate.step && <div className="flex gap-2"><dt>Step</dt><dd><Code>{gate.step}</Code></dd></div>}
      {gate.waiting_since && <div className="flex gap-2"><dt>Paused</dt><dd className="text-text-primary"><time dateTime={gate.waiting_since} title={gate.waiting_since}>{relativeTime(gate.waiting_since, now)}</time></dd></div>}
      {countdown && <div className="flex gap-2"><dt>Times out</dt><dd className="text-text-primary">{countdown === "Timed out" ? countdown : <>in <time dateTime={gate.timeout_at} title={gate.timeout_at}>{countdown}</time></>}</dd></div>}
    </dl>
    {gate.message && <p className="max-w-(--size-prose) text-base text-pretty text-text-primary">{gate.message}</p>}
    <div className="flex flex-col gap-2 sm:flex-row sm:items-center">
      <label htmlFor={reasonID} className="sr-only">Reason for {ticket.title || ticket.id}</label>
      <Input id={reasonID} className="h-(--size-element-sm) text-sm sm:max-w-80" value={reason} onChange={event => setReason(event.target.value)} placeholder="Optional reason" disabled={Boolean(busy)} />
      <div className="flex gap-2">
        <Button variant="primary" size="sm" onClick={() => decide("approve")} disabled={Boolean(busy)} aria-busy={busy === "approve" || undefined} aria-describedby={`inbox-gate-${ticket.id}`}>
          {busy === "approve" ? <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" /> : <Check aria-hidden="true" />}
          {busy === "approve" ? "Approving" : "Approve"}
        </Button>
        <Button variant="destructive" size="sm" onClick={() => decide("deny")} disabled={Boolean(busy)} aria-busy={busy === "deny" || undefined} aria-describedby={`inbox-gate-${ticket.id}`}>
          {busy === "deny" ? <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" /> : <X aria-hidden="true" />}
          {busy === "deny" ? "Denying" : "Deny"}
        </Button>
      </div>
    </div>
    {error && <p role="alert" className="text-sm text-(--status-stopped-fg)">{error}</p>}
  </PanelSection>;
}

function FailedJobs({ items, now }) {
  return <section aria-labelledby="inbox-failed" className="flex flex-col gap-3">
    <h2 id="inbox-failed" className="text-md font-semibold text-balance">Failed jobs you started</h2>
    <Table label="Failed jobs you started">
      {/* A week of one person's failures is short; the head need not stick. */}
      <TableHeader className="static">
        <TableRow>
          <TableHead className="w-28">State</TableHead>
          <TableHead>Job</TableHead>
          <TableHead className="max-sm:hidden">Repository</TableHead>
          <TableHead className="w-24 text-right">Failed</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map(({ ticket, since }) => <TableRow key={ticket.id} data-inbox-failed={ticket.id}>
          <TableCell><StatusBadge state="stopped" /></TableCell>
          <TableCell className="max-w-0 truncate"><a href={jobHref(ticket.id)} className={titleLink}>{ticket.title || ticket.id}</a></TableCell>
          <TableCell className="text-text-secondary max-sm:hidden">{ticket.repo}</TableCell>
          <TableCell className="text-right text-text-secondary"><time dateTime={since} title={since}>{relativeTime(since, now)}</time></TableCell>
        </TableRow>)}
      </TableBody>
    </Table>
  </section>;
}

function InboxSkeleton() {
  return <div aria-busy="true" className="flex flex-col gap-2">
    <span className="sr-only">Loading the inbox</span>
    {[0, 1, 2].map(row => <Skeleton key={row} shape="row" />)}
  </div>;
}

function Empty({ role }) {
  const action = <Button asChild><a href="#/jobs">Open jobs</a></Button>;
  if (!canDecideGates(role)) {
    return <EmptyState title="Nothing waits on you" action={action}>
      Gates wait for an operator or an admin to decide them, and a viewer reads jobs without starting them. Jobs lists everything that runs.
    </EmptyState>;
  }
  return <EmptyState title="Nothing waits on you" action={action}>
    Jobs paused at a gate you can approve, and jobs you started that failed this week, show up here.
  </EmptyState>;
}

// InboxPage is what waits on the person signed in: gates to decide inline,
// then their failed jobs. The app shell loads the inbox, so the nav count and
// this page never disagree.
export function InboxPage({ inbox, role, now = Date.now(), onRefresh, onSignedOut }) {
  const { items, loaded, error, retrying } = inbox;
  const gates = items.filter(item => item.kind === "gate");
  const failed = items.filter(item => item.kind === "failed");
  return <div className="flex flex-col gap-6 px-4 pt-6 pb-12 md:px-8">
    <header className="flex flex-col gap-1">
      <h1 className="text-lg font-semibold text-balance">Inbox</h1>
      <p className="text-sm text-text-secondary">What waits on you: gates to decide, then jobs you started that failed</p>
    </header>
    {error && <ErrorBanner message={error} onRetry={onRefresh} retrying={retrying} />}
    {!loaded && !error && <InboxSkeleton />}
    {loaded && !items.length && !error && <Empty role={role} />}
    {gates.length > 0 && <Panel title="Gates">
      {gates.map(({ ticket }) => <GateItem key={ticket.id} ticket={ticket} now={now} onDecided={onRefresh} onSignedOut={onSignedOut} />)}
    </Panel>}
    {failed.length > 0 && <FailedJobs items={failed} now={now} />}
  </div>;
}
