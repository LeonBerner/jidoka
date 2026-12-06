import { useQuery } from "@connectrpc/connect-query";
import { EmptyState } from "@/components/ui/empty-state";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Code } from "@/components/ui/code";
import { AgentService } from "../../gen/jidoka/v1/agents_pb";
import { PipelineService } from "../../gen/jidoka/v1/pipelines_pb";
import { errorText, useRetry, useRevalidating } from "../../query";
import { sentence } from "../../settings";
import { SettingsHead } from "../head";
import { AgentList } from "./agent-list";
import { FactoryNotice } from "./factory-notice";
import { PipelineCard } from "./pipeline-card";
import { PipelinesSkeleton } from "./pipelines-skeleton";
import { pipelinesLine } from "./pipelines";

function NoPipelines() {
  return <EmptyState title="No pipelines yet">
    <p>A pipeline is a YAML file that lists a job's steps. Add one under <Code>factory/pipelines/</Code>, then run <Code>jidoka reload</Code>.</p>
  </EmptyState>;
}

function NoAgents() {
  return <EmptyState title="No agents yet">
    <p>An agent is a prompt in a file under <Code>factory/agents/</Code>. A step runs one with <Code>jidoka agent &lt;name&gt;</Code>.</p>
  </EmptyState>;
}

// PipelinesPage is the factory as the control plane reads it: the pipelines
// and the agents they run, shown together once both have arrived.
export function PipelinesPage() {
  const pipelinesQuery = useQuery(PipelineService.method.listPipelines);
  const agentsQuery = useQuery(AgentService.method.listAgents);
  const { retry, retrying } = useRetry(async () => { await Promise.all([pipelinesQuery.refetch(), agentsQuery.refetch()]); });
  const refreshing = useRevalidating(pipelinesQuery.isFetching || agentsQuery.isFetching);
  const listed = pipelinesQuery.data;
  const known = agentsQuery.data;
  const data = listed && known;
  const error = sentence(errorText(pipelinesQuery.error) || errorText(agentsQuery.error));
  const pipelines = listed?.pipelines ?? [];
  const agents = known?.agents ?? [];
  const agentsByName = new Map(agents.map(agent => [agent.name, agent]));
  const loading = !data && !error;

  return <>
    <SettingsHead title="Pipelines and agents" sub={data && pipelinesLine(pipelines, agents)} loading={loading} refreshing={Boolean(data && refreshing)} />
    <p className="max-w-(--size-prose) text-sm text-pretty text-text-secondary">
      These come from <Code>factory/pipelines/</Code> and <Code>factory/agents/</Code>. Select a step or an agent to read its script, front matter or prompt. To change them, edit the files in git and run <Code>jidoka reload</Code>.
    </p>
    {listed && listed.factoryUpdates.length > 0 && <FactoryNotice updates={listed.factoryUpdates} />}
    {error && <ErrorBanner message={error} onRetry={retry} retrying={retrying} />}
    {loading && <PipelinesSkeleton />}
    {data && <>
      {pipelines.length
        ? pipelines.map(pipeline => <PipelineCard key={pipeline.name} pipeline={pipeline} isDefault={pipeline.name === listed?.defaultPipeline} agentsByName={agentsByName} />)
        : <NoPipelines />}
      {agents.length ? <AgentList agents={agents} fileAgentsByName={agentsByName} /> : <NoAgents />}
    </>}
  </>;
}
