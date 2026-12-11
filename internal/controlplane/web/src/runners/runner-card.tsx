import { Fragment } from "react";
import { Trash2 } from "lucide-react";
import type { Runner } from "@/gen/jidoka/v1/runners_pb";
import { Button } from "@/components/ui/button";
import { ConfirmInline } from "@/components/ui/confirm-inline";
import { timestampISO } from "@/lib/timestamp";
import { cn, focusRing } from "@/lib/utils";
import { harnessLabel } from "../agents";
import { relativeTime } from "../display";
import { jobHref } from "../routes";
import { elapsed, runnerCard, type Fact, type Slot } from "./fleet";
import { useRemoval } from "./remove-runner";
import { RunnerStatus } from "./runner-status";

// cardGrid lays the cards out as many to a row as fit, each at least 18rem
// wide, and one to a row on a phone.
export const cardGrid = "grid grid-cols-[repeat(auto-fill,minmax(min(100%,--spacing(72)),1fr))] gap-3";

const slotBox = "flex min-h-(--size-row-compact) min-w-0 items-center gap-3 rounded-inner px-2";

// SlotBox is one slot: the job it holds, which opens the job, or idle.
function SlotBox({ slot, now }: { slot: Slot; now?: number }) {
  if ("idle" in slot) return <li data-runner-slot="idle" className={cn(slotBox, "border border-border-subtle text-xs text-text-tertiary")}>
    {slot.idle === 1 ? "idle" : `${slot.idle} idle`}
  </li>;
  const { job } = slot;
  return <li data-runner-slot={job.jobId} className={cn(slotBox, "bg-(--status-running-tint) text-sm text-(--status-running-fg)")}>
    <a href={jobHref(job.jobId)} className={cn("min-w-0 flex-1 truncate rounded-inner underline-offset-2 hover:underline", focusRing)}>{job.title || job.jobId}</a>
    <time dateTime={timestampISO(job.startedAt)} className="shrink-0 text-xs tabular-nums">{elapsed(job.startedAt, now)}</time>
  </li>;
}

// Facts is one quiet line of what the runner is, as runner.yaml spells it:
// kind, isolation and labels, each set off by a dot. A dot keeps to the fact
// before it, so a line that wraps never starts with one.
function Facts({ facts }: { facts: Fact[] }) {
  return <p data-runner-facts className="min-w-0 font-mono text-xs text-text-secondary">
    {facts.map(([name, value], index) => <Fragment key={name}>
      {index > 0 && <span aria-hidden="true" className="text-text-tertiary">{"\u00a0·"}</span>}
      <span className="sr-only">{index > 0 && ", "}{name} </span>
      {index > 0 && " "}{value}
    </Fragment>)}
  </p>;
}

// RunnerCard is one runner: its name and state, a box per slot, what it is,
// then its harnesses, or when it last made contact once it stopped answering.
// An admin can remove a runner that stopped answering with nothing to hand
// back.
export function RunnerCard({ runner, canRemove, now }: { runner: Runner; canRemove: boolean; now?: number }) {
  const card = runnerCard(runner, now);
  const removal = useRemoval(runner);
  const offerRemove = canRemove && card.removable;
  const contact = timestampISO(card.lastContact);
  return <li data-runner={card.name} className="flex min-w-0 flex-col gap-3 rounded-container border border-border-subtle bg-background-surface p-4">
    <div className="flex min-w-0 items-center gap-3">
      <span className="min-w-0 truncate text-base font-medium text-text-primary">{card.name}</span>
      <RunnerStatus state={card.state} className="ml-auto" />
    </div>
    <ul aria-label={`Slots on ${card.name}`} className="flex flex-col gap-1">
      {card.slots.map((slot, index) => <SlotBox key={"job" in slot ? slot.job.runId : `idle-${index}`} slot={slot} now={now} />)}
    </ul>
    {card.facts.length > 0 && <Facts facts={card.facts} />}
    <div className="flex min-h-(--size-element-sm) min-w-0 items-center gap-3 text-xs text-text-tertiary">
      {card.state === "offline"
        ? <time dateTime={contact} title={contact} className="tabular-nums">Last contact {relativeTime(card.lastContact, now)}</time>
        : card.harnesses.length > 0 && <span data-runner-harnesses>{card.harnesses.map(harnessLabel).join(", ")}</span>}
      {offerRemove && !removal.confirming && <Button ref={removal.trigger} variant="ghost" size="sm" onClick={removal.ask} disabled={removal.busy} aria-label={`Remove ${card.name}`} className="ml-auto">
        <Trash2 aria-hidden="true" />Remove
      </Button>}
    </div>
    {offerRemove && (removal.confirming || removal.error) && <div data-runner-actions className="flex flex-col items-end gap-2">
      {removal.error && <p role="alert" className="text-sm text-(--status-stopped-fg)">{removal.error}</p>}
      {removal.confirming && <ConfirmInline
        label={`Remove ${card.name}?`}
        message="It comes back if it asks for work again"
        confirmLabel="Remove"
        busyLabel="Removing"
        busy={removal.busy}
        onConfirm={removal.remove}
        onCancel={removal.keep}
      />}
    </div>}
  </li>;
}
