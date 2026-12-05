import React from "react";
import { EmptyState } from "@/components/ui/empty-state";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Code } from "@/components/ui/code";
import { pipelinesLine } from "../../settings.js";
import { SettingsHead } from "../head.jsx";
import { useResource } from "../use-resource.js";
import { AgentList } from "./agent-list.jsx";
import { FactoryNotice } from "./factory-notice.jsx";
import { PipelineCard } from "./pipeline-card.jsx";
import { PipelinesSkeleton } from "./pipelines-skeleton.jsx";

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

// PipelinesPage shows the pipelines and agents Jidoka runs jobs with, read
// from the factory. It is read only: the factory changes in git and the
// control plane picks the change up on reload.
export function PipelinesPage({ onSignedOut }) {
  const { data, error, refreshing, retrying, retry } = useResource(["/api/v1/pipelines", "/api/v1/agents"], onSignedOut);
  const [{ pipelines = [], default: defaultPipeline, updates = [] } = {}, { agents = [] } = {}] = data || [];
  const agentsByName = new Map(agents.map(agent => [agent.name, agent]));
  const loading = !data && !error;

  return <>
    <SettingsHead title="Pipelines and agents" sub={data && pipelinesLine(pipelines, agents)} loading={loading} refreshing={Boolean(data && refreshing)} />
    <p className="max-w-(--size-prose) text-sm text-pretty text-text-secondary">
      These come from <Code>factory/pipelines/</Code> and <Code>factory/agents/</Code>. Select a step or an agent to read its script, front matter or prompt. To change them, edit the files in git and run <Code>jidoka reload</Code>.
    </p>
    {updates.length > 0 && <FactoryNotice updates={updates} />}
    {error && <ErrorBanner message={error} onRetry={retry} retrying={retrying} />}
    {loading && <PipelinesSkeleton />}
    {data && <>
      {pipelines.length
        ? pipelines.map(pipeline => <PipelineCard key={pipeline.name} pipeline={pipeline} isDefault={pipeline.name === defaultPipeline} agentsByName={agentsByName} />)
        : <NoPipelines />}
      {agents.length ? <AgentList agents={agents} fileAgentsByName={agentsByName} /> : <NoAgents />}
    </>}
  </>;
}
