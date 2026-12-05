import React from "react";
import { Badge } from "@/components/ui/badge";
import { Code } from "@/components/ui/code";
import { TableCell, TableRow } from "@/components/ui/table";
import { harnessLabel } from "../agents.js";
import { HarnessMark } from "../harness-mark.jsx";
import { AutomationActions } from "./automation-actions.jsx";
import { savedPipeline } from "./automation-form.js";
import { AutomationSchedule, NextDue } from "./automation-schedule.jsx";
import { SourceBadge } from "./automation-source.jsx";
import { LastRun } from "./last-run.jsx";
import { columnClass, rowClass } from "./automation-columns.js";

// Name is the automation, and a badge when it lives in a file.
function Name({ automation }) {
  return <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
    <span className="min-w-0 font-medium text-text-primary [overflow-wrap:anywhere]">{automation.name}</span>
    <SourceBadge automation={automation} />
  </div>;
}

// Repository is where the job works: the repository, and the base branch when
// the automation names one.
function Repository({ automation }) {
  return <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
    <span>{automation.repo}</span>
    {automation.base_branch && <Code className="leading-4">{automation.base_branch}</Code>}
  </div>;
}

// Pipeline is the pipeline the job runs, and the harness and model when the
// automation picks them instead of the pipeline.
function Pipeline({ automation }) {
  const harness = automation.harness;
  const model = automation.model;
  return <div className="flex flex-col items-start gap-1">
    <span>{savedPipeline(automation)}</span>
    {(harness || model) && <Badge data-override>
      {harness && <HarnessMark harness={harness} />}
      {harness && <span>{harnessLabel(harness)}</span>}
      {model && <span className="font-mono font-normal">{model}</span>}
    </Badge>}
  </div>;
}

// AutomationRow is one automation as a row of the table.
export function AutomationRow({ automation, running, now, canRun, onRun, onEdit, onDelete }) {
  return <TableRow data-automation={automation.name} data-source={automation.editable ? "saved" : "file"} className={rowClass}>
    <TableCell data-column="name" className={columnClass.name}><Name automation={automation} /></TableCell>
    <TableCell data-column="repo" className={columnClass.repo}><Repository automation={automation} /></TableCell>
    <TableCell data-column="pipeline" className={columnClass.pipeline}><Pipeline automation={automation} /></TableCell>
    <TableCell data-column="schedule" className={columnClass.schedule}><AutomationSchedule automation={automation} /></TableCell>
    <TableCell data-column="due" className={columnClass.due}><NextDue automation={automation} now={now} /></TableCell>
    <TableCell data-column="last" className={columnClass.last}><LastRun automation={automation} running={running} now={now} /></TableCell>
    <TableCell data-column="actions" className={columnClass.actions}>
      {canRun && <AutomationActions automation={automation} onRun={onRun} onEdit={onEdit} onDelete={onDelete} />}
    </TableCell>
  </TableRow>;
}

// AutomationItem is the same automation on a phone: its name, its schedule, and
// its last run with the actions beside it.
export function AutomationItem({ automation, running, now, canRun, onRun, onEdit, onDelete }) {
  return <li data-automation={automation.name} data-source={automation.editable ? "saved" : "file"} className="flex flex-col gap-2 border-b border-border-subtle px-3 py-3 text-sm last:border-b-0">
    <Name automation={automation} />
    <div className="flex flex-col gap-1">
      <AutomationSchedule automation={automation} />
      {automation.schedule && <span className="text-xs text-text-secondary"><NextDue automation={automation} now={now} labelled /></span>}
    </div>
    <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-2">
      <LastRun automation={automation} running={running} now={now} />
      {canRun && <div className="ml-auto"><AutomationActions automation={automation} onRun={onRun} onEdit={onEdit} onDelete={onDelete} /></div>}
    </div>
  </li>;
}
