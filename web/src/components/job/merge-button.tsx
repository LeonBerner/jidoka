import { useState } from "react";
import { GitMerge, LoaderCircle, ShieldAlert, ShieldCheck } from "lucide-react";
import { StatusBadge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogTrigger } from "@/components/ui/dialog";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Skeleton } from "@/components/ui/skeleton";
import { JobService, type Job } from "@/gen/jidoka/v1/jobs_pb";
import { mergeGate } from "@/shared/jobs";
import { errorText, useWrite } from "@/api/query";
import { RiskBadge } from "@/components/risk-badge";
import { sentence } from "@/shared/sentence";
import { Linked } from "@/components/linked";
import { useJob } from "@/api/use-job";

export function Verdict({ job }: { job: Job }) {
  const gate = mergeGate(job);
  if (!gate?.decision && !gate?.risk) return null;
  const approved = gate.decision?.value === "approve";
  return <>
    {gate.decision && <StatusBadge data-merge-decision state={approved ? "done" : "attention"} icon={approved ? ShieldCheck : ShieldAlert}>{gate.decision.label}</StatusBadge>}
    <RiskBadge job={job} />
  </>;
}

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
