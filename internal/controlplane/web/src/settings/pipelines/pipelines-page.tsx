import { EmptyState } from "@/components/ui/empty-state";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Code } from "@/components/ui/code";
import { agents as agentsClient, pipelines as pipelinesClient } from "../../client";
import { SettingsHead } from "../head";
import { useResource } from "../use-resource";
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

// The factory as this page shows it: the pipelines and the agents they run.
const factory = {
  key: "factory",
  load: () => Promise.all([pipelinesClient.listPipelines({}), agentsClient.listAgents({})]),
};

export function PipelinesPage({ onSignedOut }: { onSignedOut?: () => void }) {
  const { data, error, refreshing, retrying, retry } = useResource(factory, onSignedOut);
  const [listed, known] = data ?? [];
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
