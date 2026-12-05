import { Table, TableBody, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Panel } from "@/components/ui/panel";
import type { Automation } from "@/gen/jidoka/v1/automations_pb";
import { columns, columnClass } from "./automation-columns";
import { AutomationItem, AutomationRow, type AutomationRowProps } from "./automation-row";

// AutomationHead names the columns. Its actions column has no visible name.
// The head does not stick: the table is a few dozen rows at most and scrolls
// with the page, and a second sticky element beside the sidebar would hide
// the first row under it.
export function AutomationHead() {
  return <TableHeader className="static">
    <TableRow>{columns.map(item => <TableHead key={item.key} data-column={item.key} className={columnClass[item.key]}>
      {item.hiddenLabel ? <span className="sr-only">{item.label}</span> : item.label}
    </TableHead>)}</TableRow>
  </TableHeader>;
}

// AutomationList is every automation: a table from a tablet up, and a stack of
// rows on a phone, so nothing is wider than the screen.
export function AutomationList({ automations, ...row }: { automations: Automation[] } & Omit<AutomationRowProps, "automation">) {
  return <>
    <Table label="Automations" className="max-md:hidden">
      <AutomationHead />
      <TableBody>{automations.map(automation => <AutomationRow key={automation.name} automation={automation} {...row} />)}</TableBody>
    </Table>
    <Panel className="p-0 md:hidden">
      <ul aria-label="Automations">
        {automations.map(automation => <AutomationItem key={automation.name} automation={automation} {...row} />)}
      </ul>
    </Panel>
  </>;
}
