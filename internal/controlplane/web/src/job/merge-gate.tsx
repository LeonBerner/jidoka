import React, { useState } from "react";
import { GitMerge, LoaderCircle, ShieldAlert, ShieldCheck } from "lucide-react";
import { StatusBadge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogTrigger } from "@/components/ui/dialog";
import { ErrorBanner } from "@/components/ui/error-banner";
import { PanelSection } from "@/components/ui/panel";
import { Skeleton } from "@/components/ui/skeleton";
import { StatusIcon } from "@/components/ui/status-icon";
import { TextLink } from "@/components/ui/text-link";
import { JobService, type Job } from "@/gen/jidoka/v1/jobs_pb";
import { mergeGate, mergesFromJidoka } from "../jobs";
import { errorText, useWrite } from "../query";
import { RiskBadge } from "../risk-badge";
import { sentence } from "../settings";
import { Linked } from "./linked";
import { Section } from "./section";
import { useJob } from "./use-job";

function Verdict({ job }: { job: Job }) {
  const gate = mergeGate(job);
  if (!gate?.decision && !gate?.risk) return null;
  const approved = gate.decision?.value === "approve";
  return <>
    {gate.decision && <StatusBadge data-merge-decision state={approved ? "done" : "attention"} icon={approved ? ShieldCheck : ShieldAlert}>{gate.decision.label}</StatusBadge>}
    <RiskBadge job={job} />
  </>;
}

// MergeDialog asks before Jidoka merges a pull request that waits for a
// person. It shows why the pull request waits, in Jidoka's words, and what the
// merge gate made of it, so nobody merges past a hold without reading it. Its
// Merge stays off until the reason is read. Once the forge has merged it, the
// dialog closes, and the job ends when Jidoka sees the merge.
function MergeDialog({ job, onMerged }: { job: Job; onMerged: () => void }) {
  const detail = useJob(job.id);
  const merge = useWrite(JobService.method.mergePullRequest);
  const number = job.pullRequest?.number;
  const hold = detail.data?.hold || job.mergeGate?.reason || "";
  const failure = errorText(merge.error);

  async function confirm() {
    if (merge.isPending) return;
    if (await merge.mutateAsync({ jobId: job.id }).catch(() => undefined)) onMerged();
  }

  return <DialogContent
    title={`Merge pull request #${number}`}
    description="Jidoka merges it with its own token, at the commit the merge gate judged, and notes on the pull request that you merged it"
    data-merge-dialog
    footer={<>
      <DialogClose asChild><Button disabled={merge.isPending}>Cancel</Button></DialogClose>
      <Button variant="primary" onClick={confirm} disabled={detail.isPending || merge.isPending} aria-busy={merge.isPending || undefined}>
        {merge.isPending ? <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" /> : <GitMerge aria-hidden="true" />}
        {merge.isPending ? "Merging" : "Merge pull request"}
      </Button>
    </>}
  >
    <div className="flex flex-col gap-4">
      <section aria-labelledby="merge-why" className="flex flex-col gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <h3 id="merge-why" className="text-sm font-medium text-text-secondary">Why it waits</h3>
          <Verdict job={job} />
        </div>
        {detail.isPending
          ? <Skeleton className="max-w-96" />
          : <p data-merge-hold className="max-w-(--size-prose) text-pretty break-words"><Linked text={hold} /></p>}
      </section>
      <p className="text-sm text-pretty text-text-secondary">The forge’s rules still apply. A required review or a failing check refuses the merge, and the pull request stays held.</p>
      {failure && <ErrorBanner message={`Couldn’t merge. ${sentence(failure)}`} />}
    </div>
  </DialogContent>;
}

// MergeButton merges a pull request that waits for a person from Jidoka, after
// MergeDialog. Home's held rows and the job page's held panel both merge
// through it.
export function MergeButton({ job, primary = false }: { job: Job; primary?: boolean }) {
  const [open, setOpen] = useState(false);
  return <Dialog open={open} onOpenChange={setOpen}>
    <DialogTrigger asChild>
      <Button size="sm" variant={primary ? "primary" : "secondary"} data-merge-button>
        <GitMerge aria-hidden="true" />Merge
      </Button>
    </DialogTrigger>
    {open && <MergeDialog job={job} onMerged={() => setOpen(false)} />}
  </Dialog>;
}

// HeldMerge is a pull request that waits for a person, first on the page:
// what the merge gate decided, how risky it judged the change and why, the
// way to the pull request, and Merge for whoever may run jobs, when the merge
// gate judged it. A pipeline without a merge gate leaves its pull request to a
// person too, who merges it on the forge.
export function HeldMerge({ job, canRun = false }: { job: Job; canRun?: boolean }) {
  const gate = mergeGate(job);
  const pr = job.pullRequest;
  const merges = canRun && mergesFromJidoka(job);
  return <section data-merge-held data-merge-gate={Boolean(gate) || undefined} data-decision={gate?.decision?.value || undefined} data-risk={gate?.risk?.level || undefined} aria-labelledby="merge-held" className="min-w-0 rounded-container border border-(--status-attention) bg-background-surface shadow-(--shadow-low)">
    <header className="flex min-h-(--size-row-default) flex-wrap items-center justify-between gap-x-4 gap-y-1 border-b border-border-subtle bg-(--status-attention-tint) px-4 py-2">
      <div className="flex min-w-0 items-center gap-2">
        <StatusIcon state="attention" />
        <h2 id="merge-held" className="text-md font-medium text-(--status-attention-fg)">{pr ? `Pull request #${pr.number} waits for a person` : "Waits for a person"}</h2>
      </div>
      <div className="flex items-center gap-2"><Verdict job={job} /></div>
    </header>
    <PanelSection>
      {gate?.reason && <p className="max-w-(--size-prose) text-base text-pretty"><Linked text={gate.reason} /></p>}
      {(merges || pr?.url) && <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        {merges && <MergeButton job={job} primary />}
        {pr?.url && <p className="text-sm"><TextLink href={pr.url} external>Review pull request #{pr.number}</TextLink></p>}
      </div>}
    </PanelSection>
  </section>;
}

// MergeGateVerdict is the merge gate's verdict on a pull request it did not
// hold: what it decided, how risky it judged the change, and why.
export function MergeGateVerdict({ job }: { job: Job }) {
  const gate = mergeGate(job);
  if (!gate) return null;
  return <Section data-merge-gate data-decision={gate.decision?.value || undefined} data-risk={gate.risk?.level || undefined} title="Merge gate" actions={<Verdict job={job} />}>
    {gate.reason && <p className="max-w-(--size-prose) text-base text-pretty"><Linked text={gate.reason} /></p>}
  </Section>;
}
