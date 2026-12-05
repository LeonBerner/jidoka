import React from "react";
import { StatusIcon } from "@/components/ui/status-icon";
import { Disclosure } from "@/components/ui/disclosure";
import { Panel, PanelSection } from "@/components/ui/panel";
import { Linked } from "./linked";

// FailurePanel says why a failed job stopped, before anything else on the
// page, edged in the stopped colour.
export function FailurePanel({ reason }: { reason: string }) {
  return <section data-job-failure aria-labelledby="job-failure" className="min-w-0 rounded-container border border-(--status-stopped) bg-background-surface shadow-(--shadow-low)">
    <header className="flex min-h-(--size-row-default) flex-wrap items-center gap-2 border-b border-border-subtle bg-(--status-stopped-tint) px-4 py-2">
      <StatusIcon state="stopped" />
      <h2 id="job-failure" className="text-md font-semibold text-(--status-stopped-fg)">Why it failed</h2>
    </header>
    <PanelSection>
      <p className="max-w-(--size-prose) text-base text-pretty break-words text-text-primary"><Linked text={reason} /></p>
    </PanelSection>
  </section>;
}

// ResultPanel is what a finished job reported it did.
export function ResultPanel({ result }: { result: string }) {
  return <Panel data-job-result title="Result">
    <PanelSection><p className="max-w-(--size-prose) text-base text-pretty break-words"><Linked text={result} /></p></PanelSection>
  </Panel>;
}

// Prompt is what the job was asked, closed until someone opens it.
export function Prompt({ text }: { text: string }) {
  return <Disclosure data-job-prompt summary="Prompt" className="rounded-container border border-border-subtle bg-background-surface px-4 py-1 shadow-(--shadow-low)" summaryClassName="font-medium">
    <p className="max-w-(--size-prose) pt-1 pb-3 text-base text-pretty break-words whitespace-pre-wrap text-text-primary">{text}</p>
  </Disclosure>;
}
