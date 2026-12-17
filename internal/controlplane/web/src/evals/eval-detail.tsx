import { useQuery } from "@connectrpc/connect-query";
import { Code } from "@/components/ui/code";
import { Description, DescriptionList } from "@/components/ui/description-list";
import { ErrorBanner } from "@/components/ui/error-banner";
import { StatusBadge } from "@/components/ui/badge";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow, TableRowHead } from "@/components/ui/table";
import { EvalService, type Eval } from "@/gen/jidoka/v1/evals_pb";
import { timestampISO } from "@/lib/timestamp";
import { cn, focusRing } from "@/lib/utils";
import { relativeTime } from "../display";
import { Section } from "../job/section";
import { errorText, pollEvery, useRetry } from "../query";
import { jobHref, shortEvalName } from "../routes";
import { sentence } from "../settings";
import { comparisonRows, countedLine, evalPollMillis, isRunning, pairs, replayedLine, type ComparisonRow, type Pair, type PairSide } from "./evals";

const num = "text-right";
const jobLink = cn("rounded-inner font-mono text-text-primary underline-offset-2 hover:underline", focusRing);

export function EvalState({ shown }: { shown: Pick<Eval, "jobs" | "ended"> }) {
  return isRunning(shown) ? <StatusBadge state="running" /> : <StatusBadge state="done">Finished</StatusBadge>;
}

// A measure's name wraps on a phone, so the four columns fit its width.
function Comparison({ rows }: { rows: ComparisonRow[] }) {
  return <Table label="Live factory and candidate" data-eval-comparison>
    <TableHeader className="static">
      <TableRow>
        <TableHead><span className="sr-only">Measure</span></TableHead>
        <TableHead className={cn(num, "max-sm:whitespace-normal")}>Live factory</TableHead>
        <TableHead className={num}>Candidate</TableHead>
        <TableHead className={num}>Change</TableHead>
      </TableRow>
    </TableHeader>
    <TableBody>{rows.map(row => <TableRow key={row.label}>
      <TableRowHead className="font-normal">{row.label}</TableRowHead>
      <TableCell className={cn(num, "whitespace-nowrap")}>{row.live}</TableCell>
      <TableCell className={cn(num, "whitespace-nowrap")}>{row.candidate}</TableCell>
      <TableCell className={cn(num, "whitespace-nowrap text-text-secondary")}>{row.change}</TableCell>
    </TableRow>)}</TableBody>
  </Table>;
}

const sides = (live: string, candidate: string) => `${live || "None"} → ${candidate || "None"}`;

function Outcome({ side }: { side: PairSide }) {
  return <StatusBadge state={side.outcome.state}>{side.outcome.label}</StatusBadge>;
}

function JobLink({ id }: { id: string }) {
  return id ? <a href={jobHref(id)} className={jobLink}>{id}</a> : null;
}

function Pairs({ rows }: { rows: Pair[] }) {
  return <Table label="Jobs replayed" data-eval-pairs>
    <TableHeader>
      <TableRow>
        <TableHead>Job</TableHead>
        <TableHead>Live factory</TableHead>
        <TableHead>Replay</TableHead>
        <TableHead>Candidate</TableHead>
        <TableHead className={cn(num, "max-md:hidden")}>Run time</TableHead>
        <TableHead className={cn(num, "max-md:hidden")}>Spend</TableHead>
      </TableRow>
    </TableHeader>
    <TableBody>{rows.map(({ live, candidate }) => <TableRow key={candidate.jobId || live.jobId} data-eval-pair>
      <TableCell className="whitespace-nowrap"><JobLink id={live.jobId} /></TableCell>
      <TableCell><Outcome side={live} /></TableCell>
      <TableCell className="whitespace-nowrap"><JobLink id={candidate.jobId} /></TableCell>
      <TableCell><Outcome side={candidate} /></TableCell>
      <TableCell className={cn(num, "whitespace-nowrap max-md:hidden")}>{sides(live.runTime, candidate.runTime)}</TableCell>
      <TableCell className={cn(num, "whitespace-nowrap max-md:hidden")}>{sides(live.cost, candidate.cost)}</TableCell>
    </TableRow>)}</TableBody>
  </Table>;
}

function DetailSkeleton() {
  return <div data-eval-skeleton role="status" aria-busy="true" className="flex flex-col gap-2">
    <span className="sr-only">Loading the eval</span>
    <Skeleton shape="block" />
    {[0, 1, 2].map(row => <Skeleton key={row} shape="row" />)}
  </div>;
}

export function EvalDetail({ name }: { name: string }) {
  const answer = useQuery(EvalService.method.getEval, { eval: name }, {
    refetchInterval: query => query.state.data?.eval && isRunning(query.state.data.eval) ? pollEvery(evalPollMillis)(query) : false,
  });
  const { retry, retrying } = useRetry(answer.refetch);
  const shown = answer.data?.eval;
  if (!shown) {
    const error = errorText(answer.error);
    return error ? <ErrorBanner message={sentence(error)} onRetry={retry} retrying={retrying} /> : <DetailSkeleton />;
  }
  return <>
    <Section title={<>Eval <Code>{shortEvalName(shown.name)}</Code></>} actions={<EvalState shown={shown} />} data-eval={shown.name}>
      <DescriptionList label="Eval" layout="inline">
        <Description term="Replayed">{replayedLine(shown)}</Description>
        <Description term="Started"><time dateTime={timestampISO(shown.startedAt)} title={timestampISO(shown.startedAt)}>{relativeTime(shown.startedAt)}</time></Description>
        {shown.startedBy && <Description term="Started by">{shown.startedBy}</Description>}
      </DescriptionList>
      {shown.ended
        ? <>
          <p className="text-sm text-text-secondary">{countedLine(shown)}</p>
          <Comparison rows={comparisonRows(shown)} />
        </>
        : <p className="text-sm text-text-secondary">No replay has ended yet. The table fills in as they end.</p>}
    </Section>
    <Section title="Jobs replayed"><Pairs rows={pairs(answer.data?.rows ?? [])} /></Section>
  </>;
}
