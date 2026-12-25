import { PanelSection } from "@/components/ui/panel";
import { StatusIcon } from "@/components/ui/status-icon";
import { TextLink } from "@/components/ui/text-link";
import type { Job } from "@/gen/jidoka/v1/jobs_pb";
import { mergeGate, mergesFromJidoka } from "@/shared/jobs";
import { Linked } from "@/components/linked";
import { Section } from "@/components/section";
import { MergeButton, Verdict } from "@/components/job/merge-button";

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

export function MergeGateVerdict({ job }: { job: Job }) {
  const gate = mergeGate(job);
  if (!gate) return null;
  return <Section data-merge-gate data-decision={gate.decision?.value || undefined} data-risk={gate.risk?.level || undefined} title="Merge gate" actions={<Verdict job={job} />}>
    {gate.reason && <p className="max-w-(--size-prose) text-base text-pretty"><Linked text={gate.reason} /></p>}
  </Section>;
}
