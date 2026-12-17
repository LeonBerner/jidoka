import { Badge } from "@/components/ui/badge";
import { Code } from "@/components/ui/code";
import { TableCell, TableRow } from "@/components/ui/table";
import type { Automation } from "@/gen/jidoka/v1/automations_pb";
import { agentOptions, harnessLabel } from "../agents";
import { HarnessMark } from "../harness-mark";
import { AutomationActions, type AutomationActionHandlers } from "./automation-actions";
import { AutomationSchedule, NextDue } from "./automation-schedule";
import { SourceBadge } from "./automation-source";
import { LastRun } from "./last-run";
import { columnClass, rowClass } from "./automation-columns";

function Name({ automation }: { automation: Automation }) {
  return <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
    <span className="min-w-0 font-medium text-text-primary [overflow-wrap:anywhere]">{automation.name}</span>
    <SourceBadge automation={automation} />
  </div>;
}

function Repository({ automation }: { automation: Automation }) {
  return <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
    <span>{automation.spec?.repository}</span>
    {automation.spec?.baseBranch && <Code className="leading-4">{automation.spec.baseBranch}</Code>}
  </div>;
}

// What the agents run on shows only where the automation picks it instead of
// the pipeline.
function Pipeline({ automation }: { automation: Automation }) {
  const { harness, model, effort, advisor } = automation.spec ?? {};
  const choices = [model, ...agentOptions({ effort, advisor })].filter(Boolean).join(" · ");
  return <div className="flex flex-col items-start gap-1">
    <span>{automation.spec?.pipeline}</span>
    {(harness || choices) && <Badge data-override>
      {harness && <HarnessMark harness={harness} />}
      {harness && <span>{harnessLabel(harness)}</span>}
      {choices && <span className="font-mono font-normal">{choices}</span>}
    </Badge>}
  </div>;
}

export type AutomationRowProps = AutomationActionHandlers & { automation: Automation; now?: number; canRun: boolean };

export function AutomationRow({ automation, now, canRun, onRun, onEdit, onDelete }: AutomationRowProps) {
  return <TableRow data-automation={automation.name} data-source={automation.editable ? "saved" : "file"} className={rowClass}>
    <TableCell data-column="name" className={columnClass.name}><Name automation={automation} /></TableCell>
    <TableCell data-column="repo" className={columnClass.repo}><Repository automation={automation} /></TableCell>
    <TableCell data-column="pipeline" className={columnClass.pipeline}><Pipeline automation={automation} /></TableCell>
    <TableCell data-column="schedule" className={columnClass.schedule}><AutomationSchedule automation={automation} /></TableCell>
    <TableCell data-column="due" className={columnClass.due}><NextDue automation={automation} now={now} /></TableCell>
    <TableCell data-column="last" className={columnClass.last}><LastRun automation={automation} now={now} /></TableCell>
    <TableCell data-column="actions" className={columnClass.actions}>
      {canRun && <AutomationActions automation={automation} onRun={onRun} onEdit={onEdit} onDelete={onDelete} />}
    </TableCell>
  </TableRow>;
}

// AutomationItem is AutomationRow on a phone.
export function AutomationItem({ automation, now, canRun, onRun, onEdit, onDelete }: AutomationRowProps) {
  return <li data-automation={automation.name} data-source={automation.editable ? "saved" : "file"} className="flex flex-col gap-2 border-b border-border-subtle px-3 py-3 text-sm last:border-b-0">
    <Name automation={automation} />
    <div className="flex flex-col gap-1">
      <AutomationSchedule automation={automation} />
      {automation.spec?.schedule && <span className="text-xs text-text-secondary"><NextDue automation={automation} now={now} labelled /></span>}
    </div>
    <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-2">
      <LastRun automation={automation} now={now} />
      {canRun && <div className="ml-auto"><AutomationActions automation={automation} onRun={onRun} onEdit={onEdit} onDelete={onDelete} /></div>}
    </div>
  </li>;
}
