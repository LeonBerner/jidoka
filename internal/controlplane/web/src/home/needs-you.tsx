import { useState, type ChangeEvent } from "react";
import { Check, GitPullRequest, LoaderCircle, X } from "lucide-react";
import { Badge, StatusBadge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Code } from "@/components/ui/code";
import { EmptyState } from "@/components/ui/empty-state";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { StatusIcon } from "@/components/ui/status-icon";
import { TextLink } from "@/components/ui/text-link";
import type { UserRole } from "@/gen/jidoka/v1/identity_pb";
import type { Job } from "@/gen/jidoka/v1/jobs_pb";
import type { SetupCheck } from "@/gen/jidoka/v1/setup_pb";
import { timestampISO } from "@/lib/timestamp";
import { canDecideGates } from "../inbox";
import { formatCountdown } from "../job/gate-panel";
import { AllowPushButton, Findings } from "../job/held-push";
import { MergeButton } from "../job/merge-gate";
import { overBudgetLine, RaiseBudgetButton } from "../job/over-budget";
import { useGateDecision } from "../job/use-gate-decision";
import { mergeGateRisk, mergesFromJidoka } from "../jobs";
import { errorText } from "../query";
import { checkLink } from "../settings";
import type { NeedsYouRow } from "./home";
import { HomeSection, JobTitle, Meta, Rows, RowsSkeleton, StateWord } from "./section";

function GateRow({ job, now }: { job: Job; now: number }) {
  const gate = job.gate;
  const [reason, setReason] = useState("");
  const [error, setError] = useState("");
  const { decide: decideGate, busy } = useGateDecision();
  const countdown = formatCountdown(gate?.timeoutAt, now);
  const timeoutAt = timestampISO(gate?.timeoutAt);
  const titleId = `inbox-gate-${job.id}`;
  const reasonId = `inbox-reason-${job.id}`;

  async function decide(action: "approve" | "deny") {
    setError("");
    try {
      await decideGate(job.id, action, reason);
    } catch (failure) {
      setError(errorText(failure));
    }
  }

  return <div role="listitem" data-inbox-gate={job.id} className="flex gap-3 px-4 py-3">
    <StatusIcon state="attention" className="mt-0.5" />
    <div role="group" aria-labelledby={titleId} className="flex min-w-0 flex-1 flex-col gap-2">
      <div className="flex min-w-0 flex-col gap-1">
        <JobTitle job={job} id={titleId} at={gate?.waitingSince ?? job.updatedAt} now={now} />
        <Meta>{[<StateWord key="state" state="attention">Needs approval</StateWord>, job.repository, job.pipeline, job.createdBy && `by ${job.createdBy}`]}</Meta>
      </div>
      {(gate?.step || gate?.message) && <p className="max-w-(--size-prose) text-sm text-pretty text-text-primary">
        {gate?.step && <Code className="mr-2">{gate.step}</Code>}
        {gate?.message}
      </p>}
      <div className="flex flex-wrap items-center gap-2">
        <label htmlFor={reasonId} className="sr-only">Reason for {job.title || job.id}</label>
        <Input id={reasonId} className="h-(--size-element-sm) text-sm sm:max-w-72" value={reason} onChange={(event: ChangeEvent<HTMLInputElement>) => setReason(event.target.value)} placeholder="Optional reason" disabled={Boolean(busy)} />
        <Button size="sm" onClick={() => decide("approve")} disabled={Boolean(busy)} aria-busy={busy === "approve" || undefined} aria-describedby={titleId}>
          {busy === "approve" ? <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" /> : <Check aria-hidden="true" />}
          {busy === "approve" ? "Approving" : "Approve"}
        </Button>
        <Button size="sm" onClick={() => decide("deny")} disabled={Boolean(busy)} aria-busy={busy === "deny" || undefined} aria-describedby={titleId}>
          {busy === "deny" ? <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" /> : <X aria-hidden="true" />}
          {busy === "deny" ? "Denying" : "Deny"}
        </Button>
        {countdown && <span className="ml-auto text-xs text-text-tertiary tabular-nums">
          {countdown === "Timed out" ? countdown : <>Times out in <time dateTime={timeoutAt} title={timeoutAt}>{countdown}</time></>}
        </span>}
      </div>
      {error && <p role="alert" className="text-sm text-(--status-stopped-fg)">{error}</p>}
    </div>
  </div>;
}

// As the design system words it, low and medium need no one and are neutral.
// High holds the merge and is attention.
function HoldRisk({ job }: { job: Job }) {
  const risk = mergeGateRisk(job);
  if (!risk) return null;
  if (risk.level === "high") return <StatusBadge state="attention" data-risk={risk.level}>High risk</StatusBadge>;
  return <Badge data-risk={risk.level}>{risk.label} risk</Badge>;
}

// Merge shows only when the merge gate judged the pull request.
function HoldRow({ job, now }: { job: Job; now: number }) {
  const pullRequest = job.pullRequest;
  const reason = job.mergeGate?.reason.trim();
  const merges = mergesFromJidoka(job);
  return <div role="listitem" data-inbox-hold={job.id} className="flex gap-3 px-4 py-3">
    <StatusIcon state="attention" className="mt-0.5" />
    <div className="flex min-w-0 flex-1 flex-col gap-2">
      <div className="flex min-w-0 flex-col gap-1">
        <JobTitle job={job} at={pullRequest?.stateChangedAt ?? job.updatedAt} now={now} />
        <Meta>{[<StateWord key="state" state="attention">Needs review</StateWord>, job.repository, job.pipeline, <HoldRisk key="risk" job={job} />]}</Meta>
      </div>
      <p className="max-w-(--size-prose) text-sm text-pretty text-text-primary">
        {reason || `Pull request #${pullRequest?.number} waits for a person to merge it.`}
      </p>
      {(pullRequest?.url || merges) && <div className="flex flex-wrap items-center gap-2">
        {pullRequest?.url && <Button asChild size="sm">
          <a href={pullRequest.url} target="_blank" rel="noreferrer">
            <GitPullRequest aria-hidden="true" />
            Review pull request #{pullRequest.number}
            <span className="sr-only"> (opens in a new tab)</span>
          </a>
        </Button>}
        {merges && <MergeButton job={job} />}
      </div>}
    </div>
  </div>;
}

function PushRow({ job, now }: { job: Job; now: number }) {
  const push = job.heldPush;
  if (!push) return null;
  return <div role="listitem" data-inbox-push={job.id} className="flex gap-3 px-4 py-3">
    <StatusIcon state="attention" className="mt-0.5" />
    <div className="flex min-w-0 flex-1 flex-col gap-2">
      <div className="flex min-w-0 flex-col gap-1">
        <JobTitle job={job} at={job.updatedAt} now={now} />
        <Meta>{[<StateWord key="state" state="attention">Push held</StateWord>, job.repository, job.pipeline, job.createdBy && `by ${job.createdBy}`]}</Meta>
      </div>
      <Findings push={push} className="text-sm" />
      <div className="flex flex-wrap items-center gap-2"><AllowPushButton job={job} push={push} /></div>
    </div>
  </div>;
}

function BudgetRow({ job, now }: { job: Job; now: number }) {
  const over = job.overBudget;
  if (!over) return null;
  return <div role="listitem" data-inbox-budget={job.id} className="flex gap-3 px-4 py-3">
    <StatusIcon state="attention" className="mt-0.5" />
    <div className="flex min-w-0 flex-1 flex-col gap-2">
      <div className="flex min-w-0 flex-col gap-1">
        <JobTitle job={job} at={job.updatedAt} now={now} />
        <Meta>{[<StateWord key="state" state="attention">Over budget</StateWord>, job.repository, job.pipeline, job.createdBy && `by ${job.createdBy}`]}</Meta>
      </div>
      <p className="max-w-(--size-prose) text-sm text-pretty text-text-primary">{overBudgetLine(over)}</p>
      <div className="flex flex-wrap items-center gap-2"><RaiseBudgetButton job={job} over={over} fromStep={over.step} /></div>
    </div>
  </div>;
}

// The step a job stopped at, and why, show once its runs are read.
function FailedRow({ row, now }: { row: Extract<NeedsYouRow, { kind: "failed" }>; now: number }) {
  const { job, failure, loading } = row;
  return <div role="listitem" data-inbox-failed={job.id} aria-busy={loading || undefined} className="flex gap-3 px-4 py-3">
    <StatusIcon state="stopped" className="mt-0.5" />
    <div className="flex min-w-0 flex-1 flex-col gap-2">
      <div className="flex min-w-0 flex-col gap-1">
        <JobTitle job={job} at={row.since} now={now} />
        <Meta>{[<StateWord key="state" state="stopped">Failed</StateWord>, job.repository, job.pipeline]}</Meta>
      </div>
      {loading && <Skeleton className="max-w-96" />}
      {failure && (failure.step || failure.reason) && <p className="max-w-(--size-prose) text-sm text-pretty break-words text-text-primary">
        {failure.step && <Code className="mr-2">{failure.step}</Code>}
        {failure.reason}
      </p>}
    </div>
  </div>;
}

function SetupRow({ check }: { check: SetupCheck }) {
  const [href, label] = checkLink(check.name);
  return <div role="listitem" data-inbox-setup={check.name} className="flex gap-3 px-4 py-3">
    <StatusIcon state="attention" className="mt-0.5" />
    <div className="flex min-w-0 flex-1 flex-col gap-2">
      <div className="flex min-w-0 flex-col gap-1">
        <p className="min-w-0 truncate font-medium text-text-primary">{check.name}</p>
        <Meta>{[<StateWord key="state" state="attention">{check.required ? "Needs setting up" : "Needs a look"}</StateWord>]}</Meta>
      </div>
      <p className="max-w-(--size-prose) text-sm text-pretty break-words text-text-primary">
        {check.detail}{check.fix && ` ${check.fix}`}
      </p>
      {(href || check.link) && <div className="flex flex-wrap items-center gap-3">
        {href && <Button asChild size="sm"><a href={href}>{label}</a></Button>}
        {check.link && <TextLink href={check.link} external className="text-sm">Read how</TextLink>}
      </div>}
    </div>
  </div>;
}

function Row({ row, now }: { row: NeedsYouRow; now: number }) {
  if (row.kind === "setup") return <SetupRow check={row.check} />;
  if (row.kind === "failed") return <FailedRow row={row} now={now} />;
  if (row.kind === "gate") return <GateRow job={row.job} now={now} />;
  if (row.kind === "push") return <PushRow job={row.job} now={now} />;
  if (row.kind === "budget") return <BudgetRow job={row.job} now={now} />;
  return <HoldRow job={row.job} now={now} />;
}

function Empty({ role }: { role?: UserRole }) {
  const action = <Button asChild><a href="#/jobs">Open jobs</a></Button>;
  if (!canDecideGates(role)) {
    return <EmptyState title="Nothing waits on you" figure="needs-you" action={action}>
      Gates wait for an operator or an admin to decide them, and a viewer reads jobs without starting them. Jobs lists everything that runs.
    </EmptyState>;
  }
  return <EmptyState title="Nothing waits on you" figure="needs-you" action={action}>
    Jobs paused at a gate you can approve, pull requests held for a person to merge, held pushes, jobs over budget, and jobs you started that failed this week show up here.
  </EmptyState>;
}

export function NeedsYou({ rows, loaded, role, now }: { rows: NeedsYouRow[]; loaded: boolean; role?: UserRole; now: number }) {
  return <HomeSection id="home-needs-you" title="Needs you" count={loaded ? rows.length : undefined}>
    {!loaded && <RowsSkeleton label="Loading what needs you" />}
    {loaded && !rows.length && <Empty role={role} />}
    {rows.length > 0 && <Rows label="Needs you">
      {rows.map(row => <Row key={row.kind === "setup" ? `setup:${row.check.name}` : row.job.id} row={row} now={now} />)}
    </Rows>}
  </HomeSection>;
}
