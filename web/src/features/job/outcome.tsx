import React from "react";
import { Disclosure } from "@/components/ui/disclosure";
import { PanelSection } from "@/components/ui/panel";
import { StatusIcon } from "@/components/ui/status-icon";
import { Linked } from "@/components/linked";
import { Section } from "@/components/section";

export function FailurePanel({ reason }: { reason: string }) {
  return <section data-job-failure aria-labelledby="job-failure" className="min-w-0 rounded-container border border-(--status-stopped) bg-background-surface shadow-(--shadow-low)">
    <header className="flex min-h-(--size-row-default) flex-wrap items-center gap-2 border-b border-border-subtle bg-(--status-stopped-tint) px-4 py-2">
      <StatusIcon state="stopped" />
      <h2 id="job-failure" className="text-md font-medium text-(--status-stopped-fg)">Why it failed</h2>
    </header>
    <PanelSection>
      <p className="max-w-(--size-prose) text-base text-pretty break-words text-text-primary"><Linked text={reason} /></p>
    </PanelSection>
  </section>;
}

export function ResultPanel({ result }: { result: string }) {
  return <Section data-job-result title="Result">
    <p className="max-w-(--size-prose) text-base text-pretty break-words"><Linked text={result} /></p>
  </Section>;
}

export function Prompt({ text }: { text: string }) {
  return <Disclosure data-job-prompt summary="Prompt" className="border-t border-border-subtle pt-2 first:border-t-0 first:pt-0" summaryClassName="font-medium">
    <p className="max-w-(--size-prose) pt-1 pb-3 text-base text-pretty break-words whitespace-pre-wrap text-text-primary">{text}</p>
  </Disclosure>;
}
