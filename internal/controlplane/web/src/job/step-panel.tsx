import React from "react";
import { Code } from "@/components/ui/code";
import { ErrorBanner } from "@/components/ui/error-banner";
import { StatusIcon } from "@/components/ui/status-icon";
import type { AndonState } from "@/components/ui/status";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { StepKind, type PullRequest } from "@/gen/jidoka/v1/jobs_pb";
import { cn } from "@/lib/utils";
import { AgentBadges } from "../agent-badge";
import { gateDecisionNote, noStepsNote, spend, spendTitle, stepTime, type RunView, type StepView } from "../step-log";
import { RunAgain } from "./actions";
import { Changes } from "./changes";
import { runLabel, type StepTab } from "./runs";
import { LogSkeleton, StepLog } from "./step";
import { stepAndon, stepWords } from "./states";

// wordTones colour a step's state word where a person should look.
const wordTones: Partial<Record<AndonState, string>> = {
  stopped: "text-(--status-stopped-fg)",
  attention: "text-(--status-attention-fg)",
  running: "text-(--status-running-fg)",
};

// quietNotes say why a step that printed nothing has nothing to show.
const quietNotes: Partial<Record<StepView["state"], string>> = {
  pending: "This step has not run yet.",
  skipped: "This step did not run.",
};

// StepSummary is where the step stands: its state and time, what it spent,
// why it failed or who decided its gate, and running again from it when the
// job can.
function StepSummary({ step, now, jobId, rerunFrom }: { step: StepView; now: number; jobId: string; rerunFrom: boolean }) {
  const { state, icon } = stepAndon(step.state);
  const spent = spend(step);
  const time = stepTime(step, now);
  const note = step.error || gateDecisionNote(step);
  return <div className="flex min-w-0 flex-col gap-2">
    <div className="flex min-w-0 flex-wrap items-center gap-x-4 gap-y-2 text-sm">
      <p data-step-status className="flex items-center gap-2">
        <StatusIcon state={state} icon={icon} className="size-(--size-icon-sm)" />
        <span className={cn("font-medium", wordTones[state] ?? "text-text-primary")}>{stepWords[step.state] || step.state}</span>
        {time && <span className="text-text-secondary tabular-nums">{time}</span>}
      </p>
      {spent && <p data-step-spend title={spendTitle(step.costUnknown)} className="text-text-secondary tabular-nums">{spent}</p>}
      {rerunFrom && <div className="flex flex-wrap items-center gap-2 sm:ml-auto"><RunAgain jobId={jobId} fromStep={step.name} /></div>}
    </div>
    {note && <p data-step-note className={cn("max-w-(--size-prose) text-sm text-pretty break-words whitespace-pre-wrap", step.error || step.state === "denied" ? "text-(--status-stopped-fg)" : "text-text-secondary")}>{note}</p>}
  </div>;
}

// StepOutput is what the step printed, as it prints it. Until its run's
// events are read, a step may not know it has started. A gate prints nothing,
// so its summary is all it has.
function StepOutput({ step, loaded }: { step: StepView; loaded: boolean }) {
  if (step.output) return <StepLog text={step.output} trimmed={step.trimmed} label={`Output of ${step.name}`} />;
  if (!loaded && step.state !== "skipped") return <LogSkeleton />;
  const quiet = quietNotes[step.state];
  if (quiet) return <p data-step-quiet className="text-sm text-text-secondary">{quiet}</p>;
  if (step.kind === StepKind.GATE) return null;
  return <p data-step-quiet className="text-sm text-text-secondary">This step printed nothing.</p>;
}

// StepPanel is what the picked step did: its log, or the change its run kept.
export function StepPanel({ view, step, tab, onTab, now, loaded, error, onRetry, jobId, rerunFrom, pullRequest }: {
  view: RunView;
  step: StepView | undefined;
  tab: StepTab;
  onTab: (tab: StepTab) => void;
  now: number;
  loaded: boolean;
  error: string;
  onRetry: () => void;
  jobId: string;
  rerunFrom: boolean;
  pullRequest?: PullRequest;
}) {
  const label = runLabel(view);
  return <section data-step-panel aria-label={step ? `${step.name}, ${label.toLowerCase()}` : label} className="flex min-w-0 flex-col">
    <Tabs value={tab} onValueChange={value => onTab(value as StepTab)} className="flex min-w-0 flex-col">
      <div className="flex min-w-0 flex-wrap items-end justify-between gap-x-4 gap-y-1 border-b border-border-subtle">
        <TabsList aria-label={step ? `What ${step.name} did` : `What ${label.toLowerCase()} did`} className="border-b-0">
          <TabsTrigger value="log">Log</TabsTrigger>
          <TabsTrigger value="changes">Changes</TabsTrigger>
        </TabsList>
        <p data-step-heading className="flex min-w-0 flex-wrap items-center gap-2 pb-1 text-sm text-text-secondary">
          <span>{label}</span>
          {step && <Code>{step.name}</Code>}
          {step && <AgentBadges agents={step.agents} step={step.name} compact />}
        </p>
      </div>
      <TabsContent value="log" className="flex min-w-0 flex-col gap-3">
        {error && <ErrorBanner message={error} onRetry={onRetry} />}
        {step
          ? <><StepSummary step={step} now={now} jobId={jobId} rerunFrom={rerunFrom} /><StepOutput step={step} loaded={loaded} /></>
          : <p data-step-quiet className="text-sm text-text-secondary">{noStepsNote(view.outcome, loaded)}</p>}
      </TabsContent>
      <TabsContent value="changes">
        <Changes run={view.run} pullRequest={pullRequest} />
      </TabsContent>
    </Tabs>
  </section>;
}
