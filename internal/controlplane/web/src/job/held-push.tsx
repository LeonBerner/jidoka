import React, { useState } from "react";
import { LoaderCircle, Upload } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Code } from "@/components/ui/code";
import { Dialog, DialogClose, DialogContent, DialogTrigger } from "@/components/ui/dialog";
import { ErrorBanner } from "@/components/ui/error-banner";
import { PanelSection } from "@/components/ui/panel";
import { StatusIcon } from "@/components/ui/status-icon";
import { JobService, type HeldPush, type Job } from "@/gen/jidoka/v1/jobs_pb";
import { cn } from "@/lib/utils";
import { errorText, useWrite } from "../query";
import { sentence } from "../settings";

// Findings lists what the push guard found in a change. It never holds a
// secret's value, only where one is.
export function Findings({ push, className }: { push: HeldPush; className?: string }) {
  return <ul data-push-findings className={cn("flex max-w-(--size-prose) list-disc flex-col gap-1 pl-5 text-pretty [overflow-wrap:anywhere] text-text-primary", className)}>
    {push.findings.map((finding, index) => <li key={index}>{finding}</li>)}
  </ul>;
}

// AllowPushDialog asks before a held push goes through. It shows every finding,
// so nobody allows a push without seeing what was held.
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

// AllowPushButton runs a job again from the step whose push was held and lets
// the push through, after AllowPushDialog. Home's row and the job page's panel
// both allow a push through it.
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

// HeldPushPanel is a push that waits for a person, first on the page: what the
// push guard found, and Allow this push, when canAllow says the person may run
// jobs and the run's workspace was saved.
export function HeldPushPanel({ job, push, canAllow }: { job: Job; push: HeldPush; canAllow: boolean }) {
  return <section data-push-held aria-labelledby="push-held" className="min-w-0 rounded-container border border-(--status-attention) bg-background-surface shadow-(--shadow-low)">
    <header className="flex min-h-(--size-row-default) flex-wrap items-center gap-2 border-b border-border-subtle bg-(--status-attention-tint) px-4 py-2">
      <StatusIcon state="attention" />
      <h2 id="push-held" className="text-md font-medium text-(--status-attention-fg)">Push held</h2>
    </header>
    <PanelSection>
      <p className="max-w-(--size-prose) text-base text-pretty text-text-primary">Nothing was pushed. <Code>{push.step}</Code> stopped because the change:</p>
      <Findings push={push} className="text-base" />
      {canAllow && <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <AllowPushButton job={job} push={push} primary />
        <p className="text-sm text-pretty text-text-secondary">Or reply with what to change, and the job runs again</p>
      </div>}
    </PanelSection>
  </section>;
}
