import { PanelSection } from "@/components/ui/panel";
import { StatusIcon } from "@/components/ui/status-icon";
import type { Job, OverBudget } from "@/gen/jidoka/v1/jobs_pb";
import { overBudgetLine } from "@/shared/budget";
import { RaiseBudgetButton } from "@/components/job/raise-budget";

export function OverBudgetPanel({ job, over, canRun, fromStep }: { job: Job; over: OverBudget; canRun: boolean; fromStep: string }) {
  return <section data-over-budget aria-labelledby="over-budget" className="min-w-0 rounded-container border border-(--status-attention) bg-background-surface shadow-(--shadow-low)">
    <header className="flex min-h-(--size-row-default) flex-wrap items-center gap-2 border-b border-border-subtle bg-(--status-attention-tint) px-4 py-2">
      <StatusIcon state="attention" />
      <h2 id="over-budget" className="text-md font-medium text-(--status-attention-fg)">Over budget</h2>
    </header>
    <PanelSection>
      <p className="max-w-(--size-prose) text-base text-pretty text-text-primary">
        {overBudgetLine(over)} The job stopped there and does not retry by itself.
      </p>
      {canRun && <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <RaiseBudgetButton job={job} over={over} fromStep={fromStep} primary />
      </div>}
    </PanelSection>
  </section>;
}
