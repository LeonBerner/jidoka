import { useState, type ChangeEvent } from "react";
import { Check, LoaderCircle, Undo2, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Code, CodeBlock } from "@/components/ui/code";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Textarea } from "@/components/ui/input";
import { PanelSection } from "@/components/ui/panel";
import { StatusIcon } from "@/components/ui/status-icon";
import { cn, focusRing } from "@/components/class-names";
import { create } from "@bufbuild/protobuf";
import { GateSchema, type Job } from "@/gen/tsune/v1/jobs_pb";
import { gateKey, useFocusAtNextGate, usePauseAfterReplacement } from "@/shared/next-gate";
import { timestampISO } from "@/shared/timestamp";
import { formatCountdown, relativeTime, useNow } from "@/shared/relative-time";
import { useRetry } from "@/api/query";
import { GateChange, withDraft, written, type Drafts } from "./gate-change";
import { GateJobs } from "./gate-jobs";
import { LogSkeleton } from "./step";
import { useGateDecision } from "@/api/use-gate-decision";
import { useGateChange } from "./use-gate-change";

const spinner = <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" />;

// The gate's details are text in a well, never markup.
export function GatePanel({ job, canRun }: { job: Job; canRun: boolean }) {
  const gate = job.gate ?? create(GateSchema);
  const key = gateKey(gate);
  const paused = usePauseAfterReplacement([key]);
  const panel = useFocusAtNextGate<HTMLElement>(key);
  const now = useNow(Boolean(gate.waitingSince || gate.timeoutAt));
  const [commented, setCommented] = useState<{ gate: string; drafts: Drafts }>({ gate: key, drafts: new Map() });
  const drafts: Drafts = commented.gate === key ? commented.drafts : new Map();
  const { reason, setReason, decide, sendBack, busy, error } = useGateDecision(job.id, gate.runId, paused);
  const { change, failed, refused, refetch } = useGateChange(job.id, gate.runId);
  const { retry, retrying } = useRetry(refetch);
  const comments = written(drafts);
  const off = paused || Boolean(busy);
  const commentable = canRun && !busy && Boolean(gate.sendBackTo);

  const countdown = gate.timeoutAt ? formatCountdown(gate.timeoutAt, now) : "";
  return <section data-gate aria-labelledby="job-gate" className={cn("min-w-0 rounded-container border border-(--status-attention) bg-background-surface shadow-(--shadow-low)", focusRing)} {...panel}>
    <header className="flex min-h-(--size-row-default) flex-wrap items-center justify-between gap-x-4 gap-y-1 border-b border-border-subtle bg-(--status-attention-tint) px-4 py-2">
      <div className="flex min-w-0 flex-wrap items-center gap-2">
        <StatusIcon state="attention" />
        <h2 id="job-gate" className="text-md font-medium text-(--status-attention-fg)">Gate</h2>
        {gate.step && <Code data-gate-step>{gate.step}</Code>}
      </div>
      {(gate.waitingSince || countdown) && <p className="flex flex-wrap gap-x-4 text-sm text-(--status-attention-fg) tabular-nums">
        {gate.waitingSince && <span>Paused <time dateTime={timestampISO(gate.waitingSince)} title={timestampISO(gate.waitingSince)}>{relativeTime(gate.waitingSince, now)}</time></span>}
        {countdown && <span className="font-medium">{countdown === "Timed out" ? "Timed out" : <>Times out in <time dateTime={timestampISO(gate.timeoutAt)} title={timestampISO(gate.timeoutAt)}>{countdown}</time></>}</span>}
      </p>}
    </header>
    <PanelSection className="gap-4">
      {gate.message && <p className="max-w-(--size-prose) text-md font-medium text-pretty text-text-primary">{gate.message}</p>}
      {gate.details && <CodeBlock data-gate-details tabIndex={0} aria-label="Gate details" className={cn("max-h-96", focusRing)}>{gate.details}</CodeBlock>}
      <GateJobs triggers={gate.triggers} />
      {change
        ? <GateChange key={key} change={change} drafts={drafts} onDraft={commentable ? (place, body) => setCommented({ gate: key, drafts: withDraft(drafts, place, body) }) : undefined} />
        : failed ? <ErrorBanner message={canRun && !refused ? `${failed.replace(/[.\s]*$/, ".")} You can approve only a change that is on this page. Press Retry.` : failed} onRetry={retry} retrying={retrying} /> : <LogSkeleton label="Loading the change" />}
      {canRun && gate.sendBackTo && <p data-send-back-hint id="send-back-hint" className="text-sm text-pretty text-text-secondary">
        {comments.length > 0
          ? <>Send back takes your {comments.length === 1 ? "comment" : `${comments.length} comments`} to <Code>{gate.sendBackTo}</Code>. Approve and Deny leave {comments.length === 1 ? "it" : "them"} out.</>
          : <>Send back runs the job again from <Code>{gate.sendBackTo}</Code>, on this change. It needs a reason or a comment on a line.</>}
      </p>}
      {canRun && <div className="flex min-w-0 flex-col gap-2 sm:flex-row sm:items-end">
        <Textarea rows={1} value={reason} onChange={(event: ChangeEvent<HTMLTextAreaElement>) => setReason(event.target.value)} placeholder="Optional reason" aria-label="Reason" disabled={Boolean(busy)} className="max-h-64 min-h-(--size-element-md) resize-none py-1 field-sizing-content sm:flex-1" />
        <div data-decides className="flex flex-wrap gap-2">
          <Button variant={comments.length > 0 ? "secondary" : "primary"} onClick={() => { if (change) decide("approve"); }} aria-disabled={off || !change || undefined} aria-busy={busy === "approve" || undefined}>
            {busy === "approve" ? spinner : <Check aria-hidden="true" />}
            {busy === "approve" ? "Approving" : "Approve"}
          </Button>
          {gate.sendBackTo && <Button
            variant={comments.length > 0 ? "primary" : "secondary"}
            onClick={() => sendBack(comments, change?.runId || gate.runId)}
            disabled={!(reason.trim() || comments.length)}
            aria-disabled={off || undefined}
            aria-busy={busy === "send_back" || undefined}
            aria-describedby="send-back-hint"
          >
            {busy === "send_back" ? spinner : <Undo2 aria-hidden="true" />}
            {busy === "send_back" ? "Sending back" : "Send back"}
          </Button>}
          <Button variant="destructive" onClick={() => decide("deny")} aria-disabled={off || undefined} aria-busy={busy === "deny" || undefined}>
            {busy === "deny" ? spinner : <X aria-hidden="true" />}
            {busy === "deny" ? "Denying" : "Deny"}
          </Button>
        </div>
      </div>}
      {error && <p role="alert" className="text-sm text-(--status-stopped-fg)">{error}</p>}
    </PanelSection>
  </section>;
}
