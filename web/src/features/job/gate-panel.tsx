import React, { useState, type ChangeEvent } from "react";
import { useQuery } from "@connectrpc/connect-query";
import { Check, LoaderCircle, Undo2, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Code, CodeBlock } from "@/components/ui/code";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Textarea } from "@/components/ui/input";
import { PanelSection } from "@/components/ui/panel";
import { StatusIcon } from "@/components/ui/status-icon";
import { cn, focusRing } from "@/components/class-names";
import { create } from "@bufbuild/protobuf";
import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { GateSchema, JobService, type Job } from "@/gen/jidoka/v1/jobs_pb";
import { timestampISO, timestampMillis } from "@/shared/timestamp";
import { relativeTime, useNow } from "@/shared/relative-time";
import { errorText, useRetry } from "@/api/query";
import { GateChange, withDraft, written, type Drafts } from "./gate-change";
import { GateJobs } from "./gate-jobs";
import { LogSkeleton } from "./step";
import { useGateDecision } from "@/api/use-gate-decision";

export function formatCountdown(timeoutAt: Timestamp | undefined, now = Date.now()): string {
  const time = timestampMillis(timeoutAt);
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

// The gate's details are text in a well, never markup.
export function GatePanel({ job, canRun }: { job: Job; canRun: boolean }) {
  const gate = job.gate ?? create(GateSchema);
  const now = useNow(Boolean(gate.waitingSince || gate.timeoutAt));
  const [reason, setReason] = useState("");
  const [drafts, setDrafts] = useState<Drafts>(new Map());
  const { decide: decideGate, sendBack, busy, error } = useGateDecision(job.id);
  // The next gate of the job has another change, so nothing outlives the panel.
  const answer = useQuery(JobService.method.getGateChange, { jobId: job.id }, { staleTime: Infinity, gcTime: 0 });
  const { retry, retrying } = useRetry(answer.refetch);
  const change = answer.data;
  const comments = written(drafts);
  const commentable = canRun && !busy && Boolean(gate.sendBackTo);

  async function decide(decision: "approve" | "deny") {
    if (await decideGate(decision, reason)) setReason("");
  }

  const failed = errorText(answer.error);
  const countdown = gate.timeoutAt ? formatCountdown(gate.timeoutAt, now) : "";
  return <section data-gate aria-labelledby="job-gate" className="min-w-0 rounded-container border border-(--status-attention) bg-background-surface shadow-(--shadow-low)">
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
        ? <GateChange change={change} drafts={drafts} onDraft={commentable ? (place, body) => setDrafts(current => withDraft(current, place, body)) : undefined} />
        : failed ? <ErrorBanner message={failed} onRetry={retry} retrying={retrying} /> : <LogSkeleton label="Loading the change" />}
      {canRun && gate.sendBackTo && <p data-send-back-hint id="send-back-hint" className="text-sm text-pretty text-text-secondary">
        {comments.length > 0
          ? <>Send back takes your {comments.length === 1 ? "comment" : `${comments.length} comments`} to <Code>{gate.sendBackTo}</Code>. Approve and Deny leave {comments.length === 1 ? "it" : "them"} out.</>
          : <>Send back runs the job again from <Code>{gate.sendBackTo}</Code>, on this change. It needs a reason or a comment on a line.</>}
      </p>}
      {canRun && <div className="flex min-w-0 flex-col gap-2 sm:flex-row sm:items-end">
        <Textarea rows={1} value={reason} onChange={(event: ChangeEvent<HTMLTextAreaElement>) => setReason(event.target.value)} placeholder="Optional reason" aria-label="Reason" disabled={Boolean(busy)} className="max-h-64 min-h-(--size-element-md) resize-none py-1 field-sizing-content sm:flex-1" />
        <div className="flex flex-wrap gap-2">
          <Button variant={comments.length > 0 ? "secondary" : "primary"} onClick={() => decide("approve")} disabled={Boolean(busy)} aria-busy={busy === "approve" || undefined}>
            {busy === "approve" ? spinner : <Check aria-hidden="true" />}
            {busy === "approve" ? "Approving" : "Approve"}
          </Button>
          {gate.sendBackTo && <Button
            variant={comments.length > 0 ? "primary" : "secondary"}
            onClick={() => sendBack(reason, comments, change?.runId ?? "")}
            disabled={Boolean(busy) || !(reason.trim() || comments.length)}
            aria-busy={busy === "send_back" || undefined}
            aria-describedby="send-back-hint"
          >
            {busy === "send_back" ? spinner : <Undo2 aria-hidden="true" />}
            {busy === "send_back" ? "Sending back" : "Send back"}
          </Button>}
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
