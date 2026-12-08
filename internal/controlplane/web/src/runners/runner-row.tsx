import { timestampDate } from "@bufbuild/protobuf/wkt";
import { Trash2 } from "lucide-react";
import type { Runner } from "@/gen/jidoka/v1/runners_pb";
import { Button } from "@/components/ui/button";
import { Code } from "@/components/ui/code";
import { ConfirmInline } from "@/components/ui/confirm-inline";
import { Meter } from "@/components/ui/meter";
import { relativeTime } from "../display";
import { isolationLabel } from "../agents";
import { HarnessBadge } from "../harness-mark";
import { runnerHarnesses, runnerKindLabel, runnerLabels, runnerState, removable, slotLine } from "./fleet";
import { columns } from "./runner-layout";
import { RunnerJobs } from "./runner-jobs";
import { RunnerStatus } from "./runner-status";
import { useRemoval } from "./remove-runner";

// SlotMeter is how much of a runner is in use: a short ink bar and the count
// in words. The bar is not a state, so it is never a status hue.
export function SlotMeter({ busy, slots }: { busy: number; slots: number }) {
  return <Meter value={slots ? busy / slots : 0} label={slotLine(busy, slots)} className="justify-start text-sm text-text-secondary" />;
}

// RunnerName is who the runner is and what it can take: its name, where it
// runs, how strongly it isolates a run, the agent harnesses it has and the
// host labels it advertises.
function RunnerName({ runner }: { runner: Runner }) {
  const kind = runnerKindLabel(runner.kind);
  const isolation = isolationLabel(runner.isolation);
  const harnesses = runnerHarnesses(runner);
  const labels = runnerLabels(runner);
  return <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
    <span className="min-w-0 truncate text-base font-medium text-text-primary">{runner.name}</span>
    {kind && <span className="text-sm text-text-secondary">{kind}</span>}
    {isolation && <span data-runner-isolation className="text-sm text-text-secondary">{isolation}</span>}
    {harnesses.length > 0 && <span data-runner-harnesses className="flex flex-wrap gap-1">{harnesses.map(name => <HarnessBadge key={name} harness={name} />)}</span>}
    {labels.length > 0 && <span data-runner-labels role="list" aria-label="Labels" className="flex flex-wrap gap-1">
      {labels.map(label => <Code key={label} role="listitem" className="text-xs">{label}</Code>)}
    </span>}
  </div>;
}

type RunnerRowProps = {
  runner: Runner;
  canRemove: boolean;
  now?: number;
};

// RunnerRow is one runner: its state, who it is, its slots, when it last made
// contact, and Remove once it has stopped answering with nothing to hand back.
export function RunnerRow({ runner, canRemove, now }: RunnerRowProps) {
  const removal = useRemoval(runner);
  const slots = runner.slots || 1;
  const offerRemove = canRemove && removable(runner, now);
  const contact = runner.lastContact ? timestampDate(runner.lastContact) : undefined;
  return <li data-runner={runner.name} className={columns.row}>
    <div className={columns.state}><RunnerStatus state={runnerState(runner, now)} /></div>
    <div className={columns.runner}><RunnerName runner={runner} /></div>
    <span aria-hidden="true" className={columns.wrap} />
    <div className={columns.slots}><SlotMeter busy={runner.jobs.length} slots={slots} /></div>
    <div className={columns.contact}>
      <time dateTime={contact?.toISOString()} title={contact?.toLocaleString()} className="text-sm text-text-tertiary tabular-nums">
        <span className="sr-only">Last contact </span>{relativeTime(runner.lastContact)}
      </time>
    </div>
    <div className={columns.actions}>
      {offerRemove && !removal.confirming && <Button ref={removal.trigger} variant="ghost" size="sm" onClick={removal.ask} disabled={removal.busy} aria-label={`Remove ${runner.name}`}>
        <Trash2 aria-hidden="true" />Remove
      </Button>}
    </div>
    {offerRemove && (removal.confirming || removal.error) && <div data-runner-actions className="order-last flex basis-full flex-wrap items-center justify-end gap-x-3 gap-y-2">
      {removal.error && <p role="alert" className="text-sm text-(--status-stopped-fg)">{removal.error}</p>}
      {removal.confirming && <ConfirmInline
        label={`Remove ${runner.name}?`}
        message="It comes back if it asks for work again"
        confirmLabel="Remove"
        busyLabel="Removing"
        busy={removal.busy}
        onConfirm={removal.remove}
        onCancel={removal.keep}
      />}
    </div>}
    {runner.jobs.length > 0 && <div className={columns.jobs}><RunnerJobs runner={runner} now={now} /></div>}
  </li>;
}
