import { Code } from "@/components/ui/code";
import type { Automation } from "@/gen/jidoka/v1/automations_pb";
import { timestampISO } from "@/lib/timestamp";
import { formatDueAt, formatNextDue } from "../automations";
import { describeCron } from "./schedule";

// AutomationSchedule is when an automation runs: in words first when the
// expression can be said exactly, then the expression itself and its
// timezone. An automation with no schedule is started by hand.
export function AutomationSchedule({ automation }: { automation: Automation }) {
  const { schedule = "", timezone = "" } = automation.spec ?? {};
  if (!schedule) return <span className="text-text-secondary">Manual</span>;
  const words = describeCron(schedule);
  return <div data-schedule className="flex min-w-0 flex-col gap-1">
    {words && <span data-schedule-words className="text-text-primary">{words}</span>}
    <span className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-text-secondary">
      <Code data-schedule-cron className="leading-4">{schedule}</Code>
      {timezone && <span>{timezone}</span>}
    </span>
  </div>;
}

// NextDue is when the automation runs next, from now, with the full moment in
// its own timezone in the title. labelled says what the time is for, where no
// column head does. A paused automation is not due, and the title says whose
// account holds it.
export function NextDue({ automation, now, labelled = false }: { automation: Automation; now?: number; labelled?: boolean }) {
  if (!automation.spec?.schedule) return <span className="text-text-tertiary">None</span>;
  if (automation.paused) return <span data-paused title={`Paused while ${automation.createdBy || "the person who saved it"} cannot start jobs`} className="text-text-secondary">Paused</span>;
  const relative = formatNextDue(automation.nextDue, now);
  const text = labelled && relative.startsWith("in ") ? `Next due ${relative}` : relative;
  return <time data-next-due dateTime={timestampISO(automation.nextDue)} title={formatDueAt(automation.nextDue, automation.spec.timezone) || undefined} className="whitespace-nowrap tabular-nums">{text}</time>;
}
