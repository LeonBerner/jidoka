import React from "react";
import { Code } from "@/components/ui/code";
import { formatDueAt, formatNextDue } from "../automations.js";
import { describeCron } from "./schedule.js";

// AutomationSchedule is when an automation runs: in words first when the
// expression can be said exactly, then the expression itself and its
// timezone. An automation with no schedule is started by hand.
export function AutomationSchedule({ automation }) {
  if (!automation.schedule) return <span className="text-text-secondary">Manual</span>;
  const words = describeCron(automation.schedule);
  return <div data-schedule className="flex min-w-0 flex-col gap-1">
    {words && <span data-schedule-words className="text-text-primary">{words}</span>}
    <span className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-text-secondary">
      <Code data-schedule-cron className="leading-4">{automation.schedule}</Code>
      {automation.timezone && <span>{automation.timezone}</span>}
    </span>
  </div>;
}

// NextDue is when the automation runs next, from now, with the full moment in
// its own timezone in the title. labelled says what the time is for, where no
// column head does.
export function NextDue({ automation, now, labelled = false }) {
  if (!automation.schedule) return <span className="text-text-tertiary">None</span>;
  const relative = formatNextDue(automation.next_due, now);
  const text = labelled && relative.startsWith("in ") ? `Next due ${relative}` : relative;
  return <time data-next-due dateTime={automation.next_due} title={formatDueAt(automation.next_due, automation.timezone) || undefined} className="whitespace-nowrap tabular-nums">{text}</time>;
}
