import { useState, type ChangeEvent } from "react";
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
import type { UserRole } from "@/gen/jidoka/v1/identity_pb";
import type { Job } from "@/gen/jidoka/v1/jobs_pb";
import { timestampISO } from "@/lib/timestamp";
import { cn, focusRing } from "@/lib/utils";
import { SignedOutError } from "./client";
import { relativeTime } from "./display";
import { canDecideGates, decideGate, type InboxItem } from "./inbox";
import { formatCountdown } from "./job/gate-panel";
import { jobHref } from "./routes";

const titleLink = cn("font-medium text-text-primary underline-offset-2 hover:underline", focusRing);

// GateItem is one job paused at a gate, with its question and the decision.
function GateItem({ job, now, onDecided, onSignedOut }: { job: Job; now: number; onDecided?: () => unknown; onSignedOut?: () => void }) {
  const gate = job.gate;
  const [reason, setReason] = useState("");
  const [busy, setBusy] = useState<"" | "approve" | "deny">("");
  const [error, setError] = useState("");
  const timeoutAt = timestampISO(gate?.timeoutAt);
  const waitingSince = timestampISO(gate?.waitingSince);
  const countdown = formatCountdown(gate?.timeoutAt, now);

  async function decide(action: "approve" | "deny") {
    setBusy(action);
    setError("");
    try {
      await decideGate(job.id, action, reason);
      await onDecided?.();
    } catch (failure) {
      if (failure instanceof SignedOutError) onSignedOut?.();
      else setError(failure instanceof Error ? failure.message : String(failure));
    } finally {
      setBusy("");
    }
  }

  const reasonID = `inbox-reason-${job.id}`;
  return <PanelSection role="group" data-inbox-gate={job.id} aria-labelledby={`inbox-gate-${job.id}`}>
    <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
      <StatusBadge state="attention">Needs approval</StatusBadge>
      <a id={`inbox-gate-${job.id}`} href={jobHref(job.id)} className={cn(titleLink, "min-w-0 text-base text-pretty")}>{job.title || job.id}</a>
    </div>
    <dl className="flex flex-wrap gap-x-6 gap-y-1 text-sm text-text-secondary">
      <div className="flex gap-2"><dt>Repository</dt><dd className="text-text-primary">{job.repository}</dd></div>
      {gate?.step && <div className="flex gap-2"><dt>Step</dt><dd><Code>{gate.step}</Code></dd></div>}
      {waitingSince && <div className="flex gap-2"><dt>Paused</dt><dd className="text-text-primary"><time dateTime={waitingSince} title={waitingSince}>{relativeTime(gate?.waitingSince, now)}</time></dd></div>}
      {countdown && <div className="flex gap-2"><dt>Times out</dt><dd className="text-text-primary">{countdown === "Timed out" ? countdown : <>in <time dateTime={timeoutAt} title={timeoutAt}>{countdown}</time></>}</dd></div>}
    </dl>
    {gate?.message && <p className="max-w-(--size-prose) text-base text-pretty text-text-primary">{gate.message}</p>}
    <div className="flex flex-col gap-2 sm:flex-row sm:items-center">
      <label htmlFor={reasonID} className="sr-only">Reason for {job.title || job.id}</label>
      <Input id={reasonID} className="h-(--size-element-sm) text-sm sm:max-w-80" value={reason} onChange={(event: ChangeEvent<HTMLInputElement>) => setReason(event.target.value)} placeholder="Optional reason" disabled={Boolean(busy)} />
      <div className="flex gap-2">
        <Button variant="primary" size="sm" onClick={() => decide("approve")} disabled={Boolean(busy)} aria-busy={busy === "approve" || undefined} aria-describedby={`inbox-gate-${job.id}`}>
          {busy === "approve" ? <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" /> : <Check aria-hidden="true" />}
          {busy === "approve" ? "Approving" : "Approve"}
        </Button>
        <Button variant="destructive" size="sm" onClick={() => decide("deny")} disabled={Boolean(busy)} aria-busy={busy === "deny" || undefined} aria-describedby={`inbox-gate-${job.id}`}>
          {busy === "deny" ? <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" /> : <X aria-hidden="true" />}
          {busy === "deny" ? "Denying" : "Deny"}
        </Button>
      </div>
    </div>
    {error && <p role="alert" className="text-sm text-(--status-stopped-fg)">{error}</p>}
  </PanelSection>;
}

function FailedJobs({ items, now }: { items: InboxItem[]; now: number }) {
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
        {items.map(({ job, since }) => <TableRow key={job.id} data-inbox-failed={job.id}>
          <TableCell><StatusBadge state="stopped" /></TableCell>
          <TableCell className="max-w-0 truncate"><a href={jobHref(job.id)} className={titleLink}>{job.title || job.id}</a></TableCell>
          <TableCell className="text-text-secondary max-sm:hidden">{job.repository}</TableCell>
          <TableCell className="text-right text-text-secondary"><time dateTime={timestampISO(since)} title={timestampISO(since)}>{relativeTime(since, now)}</time></TableCell>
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

function Empty({ role }: { role?: UserRole }) {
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
type InboxPageProps = {
  inbox: { items: InboxItem[]; loaded: boolean; error: string; retrying: boolean };
  role?: UserRole;
  now?: number;
  onRefresh?: () => unknown;
  onSignedOut?: () => void;
};

export function InboxPage({ inbox, role, now = Date.now(), onRefresh, onSignedOut }: InboxPageProps) {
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
      {gates.map(({ job }) => <GateItem key={job.id} job={job} now={now} onDecided={onRefresh} onSignedOut={onSignedOut} />)}
    </Panel>}
    {failed.length > 0 && <FailedJobs items={failed} now={now} />}
  </div>;
}
