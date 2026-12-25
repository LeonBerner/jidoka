import React, { type ComponentType } from "react";
import { Ban, CopyPlus, LoaderCircle, Play, RotateCcw, Trash2 } from "lucide-react";
import { createConnectQueryKey } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { Button } from "@/components/ui/button";
import { ConfirmInline } from "@/components/ui/confirm-inline";
import { JobService } from "@/gen/jidoka/v1/jobs_pb";
import { keyOf, useAction, useWrite } from "@/api/query";
import { newJobHref } from "@/routes";
import { useConfirmButton } from "@/components/use-confirm-button";
import { LinkedMessage } from "./linked-message";

function ActionError({ message }: { message: string }) {
  if (!message) return null;
  return <p role="alert" className="basis-full text-sm text-pretty text-(--status-stopped-fg) sm:text-right"><LinkedMessage text={message} /></p>;
}

function Confirmable({ icon: Icon, label, question, message, busyLabel, onConfirm }: {
  icon: ComponentType<{ "aria-hidden": "true" }>;
  label: string;
  question: string;
  message: string;
  busyLabel: string;
  onConfirm: () => Promise<void>;
}) {
  const confirmation = useConfirmButton(onConfirm);
  if (!confirmation.confirming) {
    return <Button {...confirmation.button} variant="destructive" size="sm">
      <Icon aria-hidden="true" />{label}
    </Button>;
  }
  return <ConfirmInline {...confirmation.question} label={question} message={message} confirmLabel={label} busyLabel={busyLabel} />;
}

export function RunAgain({ jobId, fromStep = "", primary = true }: { jobId: string; fromStep?: string; primary?: boolean }) {
  const { busy, error, run } = useAction();
  const rerunJob = useWrite(JobService.method.rerunJob);
  const Icon = fromStep ? Play : RotateCcw;
  return <>
    <Button variant={primary ? "primary" : "secondary"} size="sm" onClick={() => run("rerun", () => rerunJob.mutateAsync({ jobId, fromStep }))} disabled={Boolean(busy)} aria-busy={Boolean(busy) || undefined}>
      {busy ? <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" /> : <Icon aria-hidden="true" />}
      {busy ? "Starting" : fromStep ? `Rerun from ${fromStep}` : "Run again"}
    </Button>
    <ActionError message={error} />
  </>;
}

export function StartLikeThis({ jobId }: { jobId: string }) {
  return <Button asChild variant="secondary" size="sm">
    <a href={newJobHref(jobId)}><CopyPlus aria-hidden="true" />Start one like this</a>
  </Button>;
}

export function CancelJob({ jobId }: { jobId: string }) {
  const { error, run } = useAction();
  const cancelJob = useWrite(JobService.method.cancelJob);
  async function cancel() {
    await run("cancel", () => cancelJob.mutateAsync({ jobId }));
  }
  return <>
    <Confirmable icon={Ban} label="Cancel job" question="Cancel this job?" message="Its runner stops the work" busyLabel="Cancelling" onConfirm={cancel} />
    <ActionError message={error} />
  </>;
}

// The job is forgotten, not read again, since there is nothing left to read.
export function DeleteJob({ jobId }: { jobId: string }) {
  const { error, run } = useAction();
  const client = useQueryClient();
  const deleteJob = useWrite(JobService.method.deleteJob, { invalidates: [] });
  async function remove() {
    if (await run("delete", () => deleteJob.mutateAsync({ jobId }))) {
      client.removeQueries({ queryKey: createConnectQueryKey({ schema: JobService.method.getJob, input: { jobId }, cardinality: "finite" }) });
      client.invalidateQueries({ queryKey: keyOf(JobService.method.listJobs) });
      window.location.hash = "#/jobs";
    }
  }
  return <>
    <Confirmable icon={Trash2} label="Delete job" question="Delete this job?" message="Its runs, logs and history go for good" busyLabel="Deleting" onConfirm={remove} />
    <ActionError message={error} />
  </>;
}
