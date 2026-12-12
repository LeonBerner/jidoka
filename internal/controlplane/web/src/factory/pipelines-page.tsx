import { useQuery } from "@connectrpc/connect-query";
import { Badge } from "@/components/ui/badge";
import { Code } from "@/components/ui/code";
import { EmptyState } from "@/components/ui/empty-state";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Skeleton } from "@/components/ui/skeleton";
import { UnlitLamp } from "@/components/ui/step-lamp";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow, TableRowHead } from "@/components/ui/table";
import { UserRole } from "@/gen/jidoka/v1/identity_pb";
import { PipelineService, type Pipeline } from "@/gen/jidoka/v1/pipelines_pb";
import { cn, focusRing } from "@/lib/utils";
import { errorText, useRetry } from "../query";
import { pipelineHref } from "../routes";
import { sentence } from "../settings";
import { factoryDays, pipelineRows, type PipelineRow } from "./factory";
import { FactoryChanges } from "./factory-changes";
import { FactoryNotice } from "./factory-notice";
import { FactoryPage, FigureCell, useFigures } from "./page";

const num = "text-right";

// StepLamps are a pipeline's steps in the order they run, each an unlit lamp
// named beside it, a gate's outlined in the attention solid.
function StepLamps({ pipeline }: { pipeline: Pipeline }) {
  return <ol aria-label={`Steps of ${pipeline.name}`} className="flex flex-wrap gap-x-4 gap-y-1">
    {pipeline.steps.map((step, index) => <li key={`${step.name}-${index}`} className="flex"><UnlitLamp label={step.name} gate={Boolean(step.gate)} /></li>)}
  </ol>;
}

// A pipeline's name links to its page, and the link covers its row.
const nameLink = cn("rounded-inner font-mono font-medium text-text-primary underline-offset-2 after:absolute after:inset-0 after:content-[''] hover:underline", focusRing);

function PipelineLine({ row, loading }: { row: PipelineRow; loading: boolean }) {
  const { pipeline, isDefault, figures } = row;
  return <TableRow data-pipeline-row={pipeline.name} className="relative [&>*]:py-2">
    <TableRowHead className="whitespace-nowrap">
      <span className="flex min-w-0 items-center gap-2">
        <a href={pipelineHref(pipeline.name)} className={nameLink}>{pipeline.name}</a>
        {isDefault && <Badge>Default</Badge>}
      </span>
    </TableRowHead>
    <TableCell className="max-md:hidden"><StepLamps pipeline={pipeline} /></TableCell>
    <FigureCell value={figures?.jobs} loading={loading} className="max-sm:hidden" />
    <FigureCell value={figures?.successRate} loading={loading} />
    <FigureCell value={figures?.costPerJob} loading={loading} />
  </TableRow>;
}

function PipelineTable({ rows, loading }: { rows: PipelineRow[]; loading: boolean }) {
  return <Table label="Pipelines" data-pipelines>
    <TableHeader>
      <TableRow>
        <TableHead>Pipeline</TableHead>
        <TableHead className="w-full max-md:hidden">Steps</TableHead>
        <TableHead className={cn(num, "max-sm:hidden")}>Jobs, {factoryDays} days</TableHead>
        <TableHead className={num}>Success rate</TableHead>
        <TableHead className={num}>Cost per job</TableHead>
      </TableRow>
    </TableHeader>
    <TableBody>{rows.map(row => <PipelineLine key={row.pipeline.name} row={row} loading={loading} />)}</TableBody>
  </Table>;
}

function PipelinesSkeleton() {
  return <div data-factory-skeleton role="status" aria-busy="true" className="flex flex-col gap-2">
    <span className="sr-only">Loading pipelines</span>
    {[0, 1, 2].map(row => <Skeleton key={row} shape="row" />)}
  </div>;
}

function NoPipelines() {
  return <EmptyState title="No pipelines yet">
    <p>A pipeline is a YAML file that lists a job’s steps. Add one under <Code>factory/pipelines/</Code>, then run <Code>jidoka reload</Code>.</p>
  </EmptyState>;
}

// PipelinesPage is every pipeline in the factory: its steps as unlit lamps,
// and how its jobs went, each row opening the pipeline's own page. Shipped
// factory files that are out of date show above them, after the factory
// directory's changes not yet reloaded.
export function PipelinesPage({ role = UserRole.ADMIN }: { role?: UserRole }) {
  const listed = useQuery(PipelineService.method.listPipelines);
  const figures = useFigures();
  const { retry, retrying } = useRetry(() => Promise.all([listed.refetch(), figures.refetch()]));
  const error = sentence(errorText(listed.error) || errorText(figures.error));
  const rows = listed.data && pipelineRows(listed.data, figures.data);
  const updates = listed.data?.factoryUpdates ?? [];

  return <FactoryPage
    page="pipelines"
    title="Pipelines"
    sub={<p>The steps a job runs, from <Code>factory/pipelines/</Code>. To change one, edit its file in git and run <Code>jidoka reload</Code>. Figures cover the last {factoryDays} days.</p>}
  >
    <FactoryChanges role={role} />
    {updates.length > 0 && <FactoryNotice updates={updates} />}
    {error && <ErrorBanner message={error} onRetry={retry} retrying={retrying} />}
    {!rows && !listed.error && <PipelinesSkeleton />}
    {rows && (rows.length ? <PipelineTable rows={rows} loading={figures.isPending} /> : <NoPipelines />)}
  </FactoryPage>;
}
