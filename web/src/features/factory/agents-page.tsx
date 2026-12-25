import { Fragment } from "react";
import { useQuery } from "@connectrpc/connect-query";
import { Code } from "@/components/ui/code";
import { EmptyState } from "@/components/ui/empty-state";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow, TableRowHead } from "@/components/ui/table";
import { TextLink } from "@/components/ui/text-link";
import { AgentService } from "@/gen/jidoka/v1/agents_pb";
import { UserRole } from "@/gen/jidoka/v1/identity_pb";
import { agentOptions } from "@/shared/agents";
import { HarnessMark } from "@/components/harness-mark";
import { harnessLabel, useHarnesses } from "@/shared/harnesses";
import { errorText, useRetry } from "@/api/query";
import { pipelineHref } from "@/routes";
import { sentence } from "@/shared/sentence";
import { agentRows, factoryDays, type AgentRow, type AgentSteps } from "./factory";
import { FactoryChanges } from "@/components/factory/factory-changes";
import { FactoryPage } from "@/components/factory/factory-page";
import { FigureCell, useFigures } from "./figures";

const num = "text-right";

function UsedBy({ steps }: { steps: AgentSteps[] }) {
  if (!steps.length) return <span className="text-text-tertiary">No step</span>;
  return <ul className="flex flex-col gap-1">
    {steps.map(({ step, pipelines }) => <li key={step} data-used-by={step} className="text-text-secondary">
      <Code>{step}</Code> in {pipelines.map((pipeline, index) => <Fragment key={pipeline}>
        {index > 0 && ", "}
        <TextLink href={pipelineHref(pipeline)} className="font-mono">{pipeline}</TextLink>
      </Fragment>)}
    </li>)}
  </ul>;
}

function AgentLine({ row, loading }: { row: AgentRow; loading: boolean }) {
  const harnesses = useHarnesses();
  const { agent, file, steps, figures } = row;
  const { harness, model } = agent.options ?? {};
  return <TableRow data-agent-row={agent.name} className="[&>*]:py-2">
    <TableRowHead className="font-mono whitespace-nowrap" title={file}>{agent.name}</TableRowHead>
    <TableCell className="whitespace-nowrap max-md:hidden">
      <span className="inline-flex items-center gap-2"><HarnessMark harness={harness} />{harnessLabel(harnesses, harness)}</span>
    </TableCell>
    <TableCell className="whitespace-nowrap">{model ? <Code>{model}</Code> : <span className="text-text-tertiary">Harness default</span>}{agentOptions(agent.options).map(option => <span key={option} className="text-text-secondary"> · {option}</span>)}</TableCell>
    <TableCell className="w-full max-md:hidden"><UsedBy steps={steps} /></TableCell>
    <FigureCell value={figures?.stepSuccess} loading={loading} />
    <FigureCell value={figures?.costPerStep} loading={loading} />
  </TableRow>;
}

function AgentTable({ rows, loading }: { rows: AgentRow[]; loading: boolean }) {
  return <Table label="Agents" data-agents>
    <TableHeader>
      <TableRow>
        <TableHead>Agent</TableHead>
        <TableHead className="max-md:hidden">Harness</TableHead>
        <TableHead>Model</TableHead>
        <TableHead className="max-md:hidden">Used by steps</TableHead>
        <TableHead className={num}>Step success</TableHead>
        <TableHead className={num}>Cost per step</TableHead>
      </TableRow>
    </TableHeader>
    <TableBody>{rows.map(row => <AgentLine key={row.agent.name} row={row} loading={loading} />)}</TableBody>
  </Table>;
}

function AgentsSkeleton() {
  return <div data-factory-skeleton role="status" aria-busy="true" className="flex flex-col gap-2">
    <span className="sr-only">Loading agents</span>
    {[0, 1, 2].map(row => <Skeleton key={row} shape="row" />)}
  </div>;
}

function NoAgents() {
  return <EmptyState title="No agents yet">
    <p>An agent is a prompt in a file under <Code>factory/agents/</Code>. A step runs one with <Code>jidoka agent &lt;name&gt;</Code>.</p>
  </EmptyState>;
}

export function AgentsPage({ role = UserRole.ADMIN }: { role?: UserRole }) {
  const listed = useQuery(AgentService.method.listAgents);
  const figures = useFigures();
  const { retry, retrying } = useRetry(() => Promise.all([listed.refetch(), figures.refetch()]));
  const error = sentence(errorText(listed.error) || errorText(figures.error));
  const rows = listed.data && agentRows(listed.data.agents, figures.data);

  return <FactoryPage
    page="agents"
    title="Agents"
    sub={<p>Each agent picks a harness, a model and a prompt for the steps that name it, from <Code>factory/agents/</Code>. Figures cover the last {factoryDays} days.</p>}
  >
    <FactoryChanges role={role} />
    {error && <ErrorBanner message={error} onRetry={retry} retrying={retrying} />}
    {!rows && !listed.error && <AgentsSkeleton />}
    {rows && (rows.length ? <AgentTable rows={rows} loading={figures.isPending} /> : <NoAgents />)}
  </FactoryPage>;
}
