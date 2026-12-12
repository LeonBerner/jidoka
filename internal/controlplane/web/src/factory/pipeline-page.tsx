import { useState } from "react";
import { useQuery } from "@connectrpc/connect-query";
import { GitFork, Play } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Code } from "@/components/ui/code";
import { Dialog } from "@/components/ui/dialog";
import { EmptyState } from "@/components/ui/empty-state";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Skeleton } from "@/components/ui/skeleton";
import { Stat, StatGrid } from "@/components/ui/stat";
import { TextLink } from "@/components/ui/text-link";
import { AgentService, type Agent } from "@/gen/jidoka/v1/agents_pb";
import { UserRole } from "@/gen/jidoka/v1/identity_pb";
import { PipelineService, type Pipeline, type StepDefinition } from "@/gen/jidoka/v1/pipelines_pb";
import { durationMillis } from "@/lib/timestamp";
import { cn, focusRing, pressable } from "@/lib/utils";
import { AgentBadges } from "../agent-badge";
import { harnessLabel } from "../agents";
import { HarnessMark } from "../harness-mark";
import { Section } from "../job/section";
import { errorText, useRetry } from "../query";
import { startOnPipelineHref } from "../routes";
import { sentence } from "../settings";
import { durationShort, factoryDays, pipelineRows, stepKind, stepPreview, type PipelineFigures } from "./factory";
import { FactoryChanges } from "./factory-changes";
import { FactoryPage, useFigures } from "./page";
import { PipelineMeta } from "./pipeline-meta";
import { StepInspectorDialog } from "./step-inspector-dialog";
import { kindOf } from "./step-kinds";

// PipelineBadges are what a pipeline's file says of the whole pipeline: that
// it is the default, what it extends, the harness and model it runs every
// agent on, and how long a run may take.
function PipelineBadges({ pipeline, isDefault }: { pipeline: Pipeline; isDefault: boolean }) {
  const timeout = durationShort(durationMillis(pipeline.timeout));
  if (!isDefault && !pipeline.extends && !pipeline.harness && !pipeline.model && !timeout) return null;
  return <p data-pipeline-badges className="flex min-w-0 flex-wrap items-center gap-2">
    {isDefault && <Badge>Default</Badge>}
    {pipeline.extends && <Badge><GitFork aria-hidden="true" />Extends <Code className="bg-transparent px-0">{pipeline.extends}</Code></Badge>}
    {(pipeline.harness || pipeline.model) && <Badge data-override>
      {pipeline.harness && <HarnessMark harness={pipeline.harness} />}
      {pipeline.harness ? harnessLabel(pipeline.harness) : "Model override"}
      {pipeline.model && <span className="min-w-0 truncate font-mono font-normal">{pipeline.model}</span>}
    </Badge>}
    {timeout && <Badge>{timeout} timeout</Badge>}
  </p>;
}

// Figures are the pipeline's numbers over factoryDays, a bar each while
// GetStats is on its way.
function Figures({ figures, loading }: { figures?: PipelineFigures; loading: boolean }) {
  if (!figures && !loading) return null;
  const value = (words?: string) => words ?? <Skeleton shape="title" className="w-20" />;
  return <StatGrid label={`Last ${factoryDays} days`} aria-busy={loading || undefined}>
    <Stat label={`Jobs, ${factoryDays} days`} value={value(figures?.jobs)} />
    <Stat label="Success rate" value={value(figures?.successRate)} detail="Done over done and failed" />
    <Stat label="Cost per job" value={value(figures?.costPerJob)} />
    <Stat label="Median run" value={value(figures?.medianRun)} />
  </StatGrid>;
}

// StepDoes says what a step does: the agents it runs, or else a gate's
// question, a trigger's pipeline or a shell command's first line.
function StepDoes({ step }: { step: StepDefinition }) {
  if (step.agents.length) return <AgentBadges agents={step.agents} step={step.name} />;
  const preview = stepPreview(step);
  if (!preview) return null;
  if (step.gate) return <span className="block truncate text-sm text-text-secondary" title={preview}>{preview}</span>;
  return <Code title={preview} className="inline-block max-w-full truncate align-middle">{preview}</Code>;
}

const stepRow = cn(
  "grid min-h-(--size-row-default) w-full grid-cols-[var(--spacing-6)_minmax(0,1fr)_auto] items-center gap-x-3 gap-y-1 px-4 py-2 text-left",
  "md:grid-cols-[var(--spacing-6)_minmax(0,1fr)_minmax(0,2fr)_calc(var(--spacing-12)*3)_var(--spacing-12)] max-md:min-h-(--size-row-touch)",
  "hover:bg-background-hover data-selected:bg-background-hover",
  pressable,
  focusRing,
  "focus-visible:-outline-offset-2",
);

// StepList is the pipeline's steps in order: each one's number, name, what it
// does, its kind and its timeout. A step opens a dialog with its script,
// agents and prompts.
function StepList({ pipeline, agentsByName }: { pipeline: Pipeline; agentsByName: Map<string, Agent> }) {
  const [openIndex, setOpenIndex] = useState<number | null>(null);
  const open = openIndex === null ? null : pipeline.steps[openIndex] ?? null;
  return <>
    <ol aria-label={`Steps of ${pipeline.name}`} className="min-w-0 divide-y divide-border-subtle overflow-hidden rounded-container border border-border-subtle bg-background-surface">
      {pipeline.steps.map((step, index) => {
        const kind = kindOf(step);
        const timeout = durationShort(durationMillis(step.timeout ?? step.gate?.timeout));
        return <li key={`${step.name}-${index}`} data-step={step.name} data-kind={stepKind(step)}>
          <button
            type="button"
            aria-label={`Inspect step ${index + 1}, ${step.name} (${kind.label})`}
            aria-haspopup="dialog"
            aria-expanded={openIndex === index}
            data-selected={openIndex === index || undefined}
            onClick={() => setOpenIndex(index)}
            className={stepRow}
          >
            <span aria-hidden="true" className="text-xs text-text-tertiary tabular-nums">{index + 1}</span>
            <span className="min-w-0 truncate font-mono text-sm font-medium text-text-primary">{step.name}</span>
            <span data-step-does className="min-w-0 max-md:col-[2/-1] max-md:row-start-2 max-md:empty:hidden"><StepDoes step={step} /></span>
            <span data-step-kind className="inline-flex items-center gap-1 text-xs text-text-secondary"><kind.icon className="size-(--size-icon-sm)" aria-hidden="true" />{kind.label}</span>
            <span data-step-timeout className="text-right text-xs text-text-tertiary tabular-nums max-md:hidden">{timeout}</span>
          </button>
        </li>;
      })}
    </ol>
    <Dialog open={open !== null} onOpenChange={(next: boolean) => !next && setOpenIndex(null)}>
      {open && openIndex !== null && <StepInspectorDialog pipeline={pipeline} step={open} index={openIndex} agentsByName={agentsByName} />}
    </Dialog>
  </>;
}

function PipelineSkeleton() {
  return <div data-factory-skeleton role="status" aria-busy="true" className="flex flex-col gap-6">
    <span className="sr-only">Loading the pipeline</span>
    <Skeleton shape="block" />
    <div className="flex flex-col gap-2">{[0, 1, 2, 3].map(row => <Skeleton key={row} shape="row" />)}</div>
  </div>;
}

function NoSuchPipeline({ name }: { name: string }) {
  return <EmptyState title={`No pipeline is called ${name}`} action={<TextLink href="#/pipelines">All pipelines</TextLink>}>
    <p>The factory has no <Code>factory/pipelines/{name}.yaml</Code>. It may have been renamed or removed since the link was made.</p>
  </EmptyState>;
}

// PipelinePage is one pipeline: its file, how its jobs went, its steps and
// what each does, its inputs and what it starts on a merge, and for anyone
// who may start jobs, the way to start one with it.
export function PipelinePage({ name, role = UserRole.ADMIN }: { name: string; role?: UserRole }) {
  const listed = useQuery(PipelineService.method.listPipelines);
  const agents = useQuery(AgentService.method.listAgents);
  const figures = useFigures();
  const { retry, retrying } = useRetry(() => Promise.all([listed.refetch(), agents.refetch(), figures.refetch()]));
  const error = sentence(errorText(listed.error) || errorText(agents.error) || errorText(figures.error));
  const row = listed.data && pipelineRows(listed.data, figures.data).find(item => item.pipeline.name === name);
  const agentsByName = new Map((agents.data?.agents ?? []).map(agent => [agent.name, agent]));
  const canStart = role !== UserRole.VIEWER && Boolean(row);

  return <FactoryPage
    page="pipeline"
    title={<span className="font-mono">{name}</span>}
    sub={row && <Code data-pipeline-file>{row.file}</Code>}
    action={canStart && <Button asChild variant="primary"><a href={startOnPipelineHref(name)}><Play aria-hidden="true" />Start a job with it</a></Button>}
  >
    <FactoryChanges role={role} pipeline={name} />
    {error && <ErrorBanner message={error} onRetry={retry} retrying={retrying} />}
    {!listed.data && !listed.error && <PipelineSkeleton />}
    {listed.data && !row && <NoSuchPipeline name={name} />}
    {row && <>
      <PipelineBadges pipeline={row.pipeline} isDefault={row.isDefault} />
      {row.pipeline.description && <p className="-mt-2 max-w-(--size-prose) text-base text-pretty text-text-secondary">{row.pipeline.description}</p>}
      <Figures figures={row.figures} loading={figures.isPending} />
      <Section title="Steps"><StepList pipeline={row.pipeline} agentsByName={agentsByName} /></Section>
      <PipelineMeta pipeline={row.pipeline} />
    </>}
  </FactoryPage>;
}
