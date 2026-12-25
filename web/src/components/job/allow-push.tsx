import { useState } from "react";
import { LoaderCircle, Upload } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogTrigger } from "@/components/ui/dialog";
import { ErrorBanner } from "@/components/ui/error-banner";
import { JobService, type HeldPush, type Job } from "@/gen/jidoka/v1/jobs_pb";
import { cn } from "@/components/class-names";
import { errorText, useWrite } from "@/api/query";
import { sentence } from "@/shared/sentence";

export function Findings({ push, className }: { push: HeldPush; className?: string }) {
  return <ul data-push-findings className={cn("flex max-w-(--size-prose) list-disc flex-col gap-1 pl-5 text-pretty [overflow-wrap:anywhere] text-text-primary", className)}>
    {push.findings.map((finding, index) => <li key={index}>{finding}</li>)}
  </ul>;
}

function AllowPushDialog({ job, push, onAllowed }: { job: Job; push: HeldPush; onAllowed: () => void }) {
  const rerun = useWrite(JobService.method.rerunJob);
  const failure = errorText(rerun.error);

  async function confirm() {
    if (rerun.isPending) return;
    if (await rerun.mutateAsync({ jobId: job.id, fromStep: push.step, allowHeldPush: true }).catch(() => undefined)) onAllowed();
  }

  return <DialogContent
    title="Allow this push"
    description={`The job runs again from ${push.step} and pushes the change. Its log and the audit log say that you allowed it`}
    data-allow-push-dialog
    footer={<>
      <DialogClose asChild><Button disabled={rerun.isPending}>Cancel</Button></DialogClose>
      <Button variant="primary" onClick={confirm} disabled={rerun.isPending} aria-busy={rerun.isPending || undefined}>
        {rerun.isPending ? <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" /> : <Upload aria-hidden="true" />}
        {rerun.isPending ? "Starting" : "Allow and run again"}
      </Button>
    </>}
  >
    <div className="flex flex-col gap-4">
      <section aria-labelledby="allow-push-why" className="flex flex-col gap-2">
        <h3 id="allow-push-why" className="text-sm font-medium text-text-secondary">Why it was held</h3>
        <Findings push={push} />
      </section>
      <p className="text-sm text-pretty text-text-secondary">A secret that reaches the forge stays in its history. Revoke it, even if a later commit takes it out.</p>
      {failure && <ErrorBanner message={`Couldn’t allow the push. ${sentence(failure)}`} />}
    </div>
  </DialogContent>;
}

export function AllowPushButton({ job, push, primary = false }: { job: Job; push: HeldPush; primary?: boolean }) {
  const [open, setOpen] = useState(false);
  return <Dialog open={open} onOpenChange={setOpen}>
    <DialogTrigger asChild>
      <Button size="sm" variant={primary ? "primary" : "secondary"} data-allow-push>
        <Upload aria-hidden="true" />Allow this push
      </Button>
    </DialogTrigger>
    {open && <AllowPushDialog job={job} push={push} onAllowed={() => setOpen(false)} />}
  </Dialog>;
}
