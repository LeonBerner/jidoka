import type { Runner } from "@/gen/jidoka/v1/runners_pb";
import { Panel } from "@/components/ui/panel";
import { cn } from "@/lib/utils";
import { columns } from "./runner-layout";
import { RunnerRow } from "./runner-row";

// RunnerHead names the columns the rows line up on. Each row says the same
// to a screen reader in its own words, so the head is for the eye alone.
export function RunnerHead() {
  return <div aria-hidden="true" className={cn(columns.row, "min-h-(--size-element-md) border-b border-border-subtle py-0 text-xs font-medium text-text-secondary max-sm:hidden sm:min-h-(--size-element-md)")}>
    <span className={columns.state}>State</span>
    <span className={columns.runner}>Runner</span>
    <span className={columns.slots}>Slots</span>
    <span className={columns.contact}>Last contact</span>
    <span className={columns.actions} />
  </div>;
}

// RunnerList is the fleet: one row per runner, in one panel.
export function RunnerList({ runners, canRemove, now, onChange, onSignedOut }: {
  runners: Runner[];
  canRemove: boolean;
  now?: number;
  onChange?: () => Promise<void> | void;
  onSignedOut?: () => void;
}) {
  return <Panel>
    <RunnerHead />
    <ul aria-label="Runners" className="flex flex-col divide-y divide-border-subtle">
      {runners.map(runner => <RunnerRow key={runner.name} runner={runner} canRemove={canRemove} now={now} onChange={onChange} onSignedOut={onSignedOut} />)}
    </ul>
  </Panel>;
}
