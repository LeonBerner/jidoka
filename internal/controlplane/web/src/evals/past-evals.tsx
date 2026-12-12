import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow, TableRowHead } from "@/components/ui/table";
import type { Eval } from "@/gen/jidoka/v1/evals_pb";
import { timestampISO } from "@/lib/timestamp";
import { cn, focusRing } from "@/lib/utils";
import { relativeTime } from "../display";
import { Section } from "../job/section";
import { evalHref, shortEvalName } from "../routes";
import { EvalState } from "./eval-detail";
import { replayedLine, succeededLine } from "./evals";

const num = "text-right";

// An eval's name links to it, and the link covers its row.
const nameLink = cn("rounded-inner font-mono font-medium text-text-primary underline-offset-2 after:absolute after:inset-0 after:content-[''] hover:underline", focusRing);

// PastEvals lists the evals the page does not show, newest first: whether each
// runs, how far it got and how many jobs succeeded on each side. Each opens
// in the page's place.
export function PastEvals({ title, evals }: { title: string; evals: Eval[] }) {
  return <Section title={title}>
    <Table label={title} data-past-evals>
      <TableHeader className="static">
        <TableRow>
          <TableHead>Eval</TableHead>
          <TableHead>State</TableHead>
          <TableHead className="max-sm:hidden">Replayed</TableHead>
          <TableHead className={cn(num, "max-sm:whitespace-normal")}>Succeeded (live → candidate)</TableHead>
          <TableHead className={cn(num, "max-md:hidden")}>Started</TableHead>
          <TableHead className="max-md:hidden">Started by</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>{evals.map(item => <TableRow key={item.name} data-past-eval={item.name} className="relative">
        <TableRowHead className="whitespace-nowrap"><a href={evalHref(item.name)} className={nameLink}>{shortEvalName(item.name)}</a></TableRowHead>
        <TableCell><EvalState shown={item} /></TableCell>
        <TableCell className="whitespace-nowrap max-sm:hidden">{replayedLine(item)}</TableCell>
        <TableCell className={cn(num, "whitespace-nowrap")}>{succeededLine(item)}</TableCell>
        <TableCell className={cn(num, "whitespace-nowrap max-md:hidden")}><time dateTime={timestampISO(item.startedAt)} title={timestampISO(item.startedAt)}>{relativeTime(item.startedAt)}</time></TableCell>
        <TableCell className="max-md:hidden">{item.startedBy}</TableCell>
      </TableRow>)}</TableBody>
    </Table>
  </Section>;
}
