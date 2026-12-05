import React, { Fragment, useState } from "react";
import { ChevronRight, CirclePause, FileCode2, GitFork, Terminal, X, Zap } from "lucide-react";
import { Button } from "@/components/legacy/button";
import { ErrorBanner } from "@/components/legacy/error-banner";
import { cn } from "@/lib/utils";
import { AgentBadge, AgentBadges } from "./agent-badge.jsx";
import { agentSummary, harnessLabel } from "./agents.js";
import { HarnessMark } from "./harness-mark.jsx";
import { pipelineInputs } from "./new-job.js";
import { agentFrontMatter, agentOverridden, durationShort, factoryUpdateLine, groupAgents, sortedEntries, stepKind, stepKindLabel, stepNodePreview } from "./settings.js";
import { LegacySettingsHead as SettingsHead } from "./settings/legacy.jsx";
import { useResource } from "./settings/use-resource.js";

function PipelinesSkeleton() {
  return <div className="settings-skeleton" role="status" aria-busy="true">
    <span className="sr-only">Loading pipelines</span>
    <section className="settings-section" aria-hidden="true">
      <span className="skeleton skeleton-heading" style={{ width: "76px" }} />
      <ul className="preset-cards">
        {[["88px", "58%"], ["108px", "48%"]].map(([nameWidth, descWidth], cardIndex) => <li key={cardIndex} className="panel preset-card">
          <div className="preset-card-head">
            <div className="settings-row-main">
              <span className="skeleton skeleton-title" style={{ width: nameWidth }} />
              <span className="skeleton skeleton-pill" style={{ width: "62px" }} />
            </div>
            <span className="skeleton skeleton-text" style={{ width: descWidth }} />
          </div>
          <div className="pipeline preset-pipeline">
            <div className="skeleton-pipeline-nodes">
              {[0, 1, 2].map(stepIndex => <Fragment key={stepIndex}>
                {stepIndex > 0 && <span className="pipeline-edge" />}
                <div className="skeleton-pipeline-node">
                  <span className="skeleton skeleton-title" style={{ width: stepIndex === 1 ? "78px" : "64px" }} />
                  <span className="skeleton skeleton-meta" style={{ width: "56px" }} />
                </div>
              </Fragment>)}
            </div>
          </div>
        </li>)}
      </ul>
    </section>
    <section className="settings-section" aria-hidden="true">
      <span className="skeleton skeleton-heading" style={{ width: "68px" }} />
      <ul className="list">
        {[["96px", "148px"], ["84px", "132px"], ["112px", "120px"]].map(([nameWidth, summaryWidth], index) => <li key={index} className="skeleton-agent-row">
          <span className="skeleton skeleton-dot" />
          <span className="skeleton skeleton-dot" />
          <span className="skeleton skeleton-title" style={{ width: nameWidth }} />
          <span className="skeleton skeleton-meta" style={{ width: summaryWidth }} />
        </li>)}
      </ul>
    </section>
  </div>;
}

function PipelineCard({ pipeline, isDefault, agentsByName }) {
  const [selectedIndex, setSelectedIndex] = useState(null);
  const selectedStep = selectedIndex !== null ? pipeline.steps[selectedIndex] : null;
  const timeout = durationShort(pipeline.timeout_millis);
  const runsOn = pipeline.runs_on || [];
  const inputs = pipelineInputs(pipeline);
  const onMerge = pipeline.on_merge || [];
  const toggleStep = index => setSelectedIndex(current => (current === index ? null : index));

  return <li className="panel preset-card">
    <div className="preset-card-head">
      <div className="settings-row-main">
        <strong>{pipeline.name}</strong>
        {isDefault && <span className="pill pill-info">Default</span>}
        {pipeline.extends && <span className="pill preset-extends"><GitFork className="size-3" aria-hidden="true" />extends <code>{pipeline.extends}</code></span>}
        {(pipeline.harness || pipeline.model) && <span className="agent-badge preset-override-badge" data-harness={pipeline.harness || undefined}>
          {pipeline.harness && <HarnessMark harness={pipeline.harness} />}
          <span>{pipeline.harness ? harnessLabel(pipeline.harness) : "Model override"}</span>
          {pipeline.model && <span className="agent-badge-model">{pipeline.model}</span>}
        </span>}
        {timeout && <span className="pill">{timeout}</span>}
        {runsOn.length > 0 && <span className="preset-runs-on" aria-label={`Runs on ${runsOn.join(", ")}`}>
          <span className="ticket-meta">Runs on</span>
          {runsOn.map(label => <span key={label} className="runner-label">{label}</span>)}
        </span>}
      </div>
      {pipeline.description && <p className="ticket-meta">{pipeline.description}</p>}
    </div>
    <section className="pipeline preset-pipeline" aria-label={`Pipeline for ${pipeline.name}`}>
      <ol className="preset-step-list" aria-label={`Steps of ${pipeline.name}`}>{pipeline.steps.map((step, index) => {
        const kind = stepKind(step);
        const kindText = stepKindLabel(step);
        const stepTimeout = durationShort(step.timeout_millis || step.gate?.timeout_millis);
        const preview = stepNodePreview(step);
        const selected = selectedIndex === index;
        const overridden = (step.agents || []).some(agent => agentOverridden(agent, agentsByName.get(agent.name)));
        return <li key={`${step.name}-${index}`} data-kind={kind} data-selected={selected || undefined}>
          {index > 0 && <span className="pipeline-edge" aria-hidden="true" />}
          <button type="button" className="pipeline-node preset-pipeline-node" aria-expanded={selected} onClick={() => toggleStep(index)} aria-label={`Inspect step ${index + 1}, ${step.name} (${kindText})`}>
            <span className="preset-step-number" aria-hidden="true">{index + 1}</span>
            <span className="pipeline-name step-name">{step.name}</span>
            <span className="pipeline-meta">
              {kind === "shell" && <Terminal className="size-3 inline-icon" aria-hidden="true" />}
              {kind === "gate" && <CirclePause className="size-3 inline-icon" aria-hidden="true" />}
              {kind === "trigger" && <Zap className="size-3 inline-icon" aria-hidden="true" />}
              {kindText}
              {stepTimeout ? ` · ${stepTimeout}` : ""}
              {overridden ? " · overridden" : ""}
            </span>
            {step.agents?.length > 0
              ? <AgentBadges agents={step.agents} step={step.name} compact className="pipeline-agents" />
              : preview && <span className="pipeline-shell-cmd" title={preview}>{preview}</span>}
          </button>
        </li>;
      })}</ol>
    </section>
    {(inputs.length > 0 || onMerge.length > 0) && <dl className="preset-meta" aria-label={`Metadata for ${pipeline.name}`}>
      {inputs.length > 0 && <div className="preset-meta-row">
        <dt>Inputs</dt>
        <dd>
          <ul className="preset-meta-list">{inputs.map(input => <li key={input.name} className="preset-meta-item">
            <code>{input.name}</code>
            {input.required
              ? <span className="pill pill-warning">Required</span>
              : input.default !== ""
                ? <span className="ticket-meta">default <code>{input.default}</code></span>
                : <span className="ticket-meta">optional</span>}
            {input.description && <span className="ticket-meta">{input.description}</span>}
          </li>)}</ul>
        </dd>
      </div>}
      {onMerge.length > 0 && <div className="preset-meta-row">
        <dt>On merge</dt>
        <dd>
          <ul className="preset-meta-list">{onMerge.map((spec, index) => {
            const target = spec.pipeline || spec.preset;
            const vars = sortedEntries(spec.vars);
            return <li key={`${target}-${index}`} className="preset-meta-item">
              <Zap className="size-3" aria-hidden="true" />
              <code>{target}</code>
              {vars.length > 0 && <span className="preset-meta-vars">{vars.map(([name, value]) => <code key={name}>{name}={value}</code>)}</span>}
            </li>;
          })}</ul>
        </dd>
      </div>}
    </dl>}
    {selectedStep && <StepInspector step={selectedStep} index={selectedIndex} agentsByName={agentsByName} onClose={() => setSelectedIndex(null)} />}
  </li>;
}

function StepInspector({ step, index, agentsByName, onClose }) {
  const kind = stepKind(step);
  const timeout = durationShort(step.timeout_millis || step.gate?.timeout_millis);
  const idleTimeout = durationShort(step.idle_timeout_millis);
  const scripts = step.scripts || [];
  const triggerVars = sortedEntries(step.trigger?.vars);
  const uniqueAgents = [];
  const seen = new Set();
  for (const agent of step.agents || []) {
    const key = `${agent.name}\u0000${agent.harness}\u0000${agent.model || ""}`;
    if (!seen.has(key)) {
      seen.add(key);
      uniqueAgents.push(agent);
    }
  }
  const kindPillClass = kind === "gate" ? "pill pill-warning" : kind === "trigger" ? "pill pill-info" : "pill";
  return <section className="inspector step-inspector" aria-label={`Details for step ${step.name}`}>
    <div className="inspector-head">
      <div className="settings-row-main">
        <span className="preset-step-number" aria-hidden="true">{index + 1}</span>
        <strong className="step-name">{step.name}</strong>
        <span className={kindPillClass}>
          {kind === "gate" && <CirclePause className="size-3" aria-hidden="true" />}
          {kind === "trigger" && <Zap className="size-3" aria-hidden="true" />}
          {stepKindLabel(step)}
        </span>
        {timeout && <span className="ticket-meta">Timeout {timeout}</span>}
        {idleTimeout && <span className="ticket-meta">Idle timeout {idleTimeout}</span>}
      </div>
      <Button type="button" variant="ghost" size="sm" onClick={onClose} aria-label="Close step details"><X className="size-3.5" aria-hidden="true" />Close</Button>
    </div>
    {step.gate && <>
      {step.gate.message && <div className="inspector-block">
        <h3 className="label">Gate message</h3>
        <pre className="inspector-prompt">{step.gate.message}</pre>
      </div>}
      {step.gate.details && <div className="inspector-block">
        <h3 className="label">Details file</h3>
        <span className="inspector-file-label"><FileCode2 className="size-3.5" aria-hidden="true" /><code>{step.gate.details}</code></span>
      </div>}
    </>}
    {step.trigger && <>
      <div className="inspector-block">
        <h3 className="label">Target pipeline</h3>
        <span className="inspector-file-label"><Zap className="size-3.5" aria-hidden="true" /><code>{step.trigger.pipeline || step.trigger.preset}</code></span>
      </div>
      {triggerVars.length > 0 && <div className="inspector-block">
        <h3 className="label">Variables</h3>
        <dl className="inspector-vars">
          {triggerVars.map(([name, value]) => <div key={name} className="inspector-var">
            <dt><code>{name}</code></dt>
            <dd><code>{value}</code></dd>
          </div>)}
        </dl>
      </div>}
    </>}
    {step.run && <div className="inspector-block">
      <h3 className="label">{kind === "agent" ? "Invocation" : "Command"}</h3>
      <pre className="inspector-code">{step.run}</pre>
    </div>}
    {scripts.map(script => <div key={script.path} className="inspector-block">
      <h3 className="inspector-file-label"><FileCode2 className="size-3.5" aria-hidden="true" /><code>factory/{script.path}</code></h3>
      <pre className="inspector-code">{script.content.replace(/\n$/, "")}</pre>
    </div>)}
    {uniqueAgents.map((stepAgent, agentIndex) => {
      const fileAgent = agentsByName.get(stepAgent.name);
      const overridden = agentOverridden(stepAgent, fileAgent);
      const frontMatter = agentFrontMatter(fileAgent);
      return <div key={`${stepAgent.name}-${agentIndex}`} className="inspector-agent">
        <div className="inspector-agent-head">
          <span className="inspector-file-label"><code>factory/agents/{stepAgent.name}.md</code></span>
          <AgentBadge agent={stepAgent} />
          {overridden && <span className="pill pill-info">Overridden</span>}
          {overridden && fileAgent && <span className="ticket-meta">File default: {harnessLabel(fileAgent.harness)}{fileAgent.model ? ` · ${fileAgent.model}` : " default"}</span>}
        </div>
        {frontMatter && <div className="inspector-block">
          <h4 className="label">Front matter</h4>
          <pre className="inspector-code">{`---\n${frontMatter}\n---`}</pre>
        </div>}
        <div className="inspector-block">
          <h4 className="label">Prompt</h4>
          {fileAgent?.prompt
            ? <pre className="inspector-prompt">{fileAgent.prompt}</pre>
            : <p className="ticket-meta">Prompt not available.</p>}
        </div>
      </div>;
    })}
    {!step.run && !step.gate && !step.trigger && !scripts.length && !uniqueAgents.length && <p className="ticket-meta">No command or script details available.</p>}
  </section>;
}

function AgentGroupRow({ group, fileAgentsByName }) {
  const [open, setOpen] = useState(false);
  const { primary, variants, pipelines, uses, harnesses, prompt } = group;
  const multi = variants.length > 1;
  const usageLabel = !pipelines.length
    ? "No pipeline"
    : pipelines.length <= 3
      ? pipelines.join(", ")
      : `${pipelines.length} pipelines`;

  return <li className="agent-row" data-expanded={open || undefined}>
    <button type="button" className="agent-row-toggle" aria-expanded={open} onClick={() => setOpen(value => !value)}>
      <ChevronRight className="size-4 step-chevron" aria-hidden="true" />
      <span className="agent-row-marks">
        {harnesses.map(harness => <HarnessMark key={harness} harness={harness} className="size-4" />)}
      </span>
      <span className="agent-row-name">
        <strong>{primary.name}</strong>
        {multi && <span className="pill">{variants.length} variants · same prompt</span>}
      </span>
      <span className="agent-row-summary">
        {multi
          ? <span className="ticket-meta">{variants.map(v => v.name).join(", ")}</span>
          : primary.model
            ? <span className="ticket-meta">{harnessLabel(primary.harness)} · <code>{primary.model}</code></span>
            : <span className="ticket-meta">{agentSummary(primary)}</span>}
        <span className="ticket-meta agent-row-usage">{usageLabel}</span>
      </span>
    </button>
    {open && <div className="inspector agent-inspector">
      {multi
        ? <div className="inspector-block">
          <h3 className="label">Variants sharing this prompt</h3>
          <ul className="inspector-variants">{variants.map(variant => {
            const frontMatter = agentFrontMatter(variant);
            const variantPipelines = variant.pipelines || variant.presets || [];
            const variantUses = variant.uses?.length
              ? variant.uses.map(use => ({ ...use, pipeline: use.pipeline || use.preset || "" }))
              : variantPipelines.map(pipeline => ({ pipeline, step: "", harness: variant.harness, model: variant.model || "" }));
            return <li key={variant.name} className="inspector-variant">
              <div className="inspector-agent-head">
                <HarnessMark harness={variant.harness} className="size-4" />
                <code>factory/agents/{variant.name}.md</code>
                <span className="ticket-meta">{variant.model ? `${harnessLabel(variant.harness)} · ${variant.model}` : agentSummary(variant)}</span>
              </div>
              {frontMatter && <pre className="inspector-code">{`---\n${frontMatter}\n---`}</pre>}
              {variantUses.length > 0 && <ul className="inspector-uses">{variantUses.map((use, idx) => <li key={`${use.pipeline}-${use.step}-${idx}`}>
                <span className="inspector-use-target"><code>{use.pipeline}</code>{use.step && <><span>→</span><code>{use.step}</code></>}</span>
                <AgentBadge agent={{ name: variant.name, harness: use.harness, model: use.model }} step={use.step || variant.name} />
                {agentOverridden(use, variant) && <span className="pill pill-info">Overridden</span>}
              </li>)}</ul>}
            </li>;
          })}</ul>
        </div>
        : <>
          <div className="inspector-agent-head">
            <span className="inspector-file-label"><code>factory/agents/{primary.name}.md</code></span>
            <span className="ticket-meta">{harnessLabel(primary.harness)}{primary.model ? ` · ${primary.model}` : " default"}</span>
          </div>
          {agentFrontMatter(primary) && <div className="inspector-block">
            <h3 className="label">Front matter</h3>
            <pre className="inspector-code">{`---\n${agentFrontMatter(primary)}\n---`}</pre>
          </div>}
          {uses.length > 0 && <div className="inspector-block">
            <h3 className="label">Used by</h3>
            <ul className="inspector-uses">{uses.map((use, idx) => {
              const fileAgent = fileAgentsByName.get(use.agent) || primary;
              const usePipeline = use.pipeline || use.preset || "";
              return <li key={`${usePipeline}-${use.step}-${idx}`}>
                <span className="inspector-use-target"><code>{usePipeline}</code>{use.step && <><span>→</span><code>{use.step}</code></>}</span>
                <AgentBadge agent={{ name: fileAgent.name, harness: use.harness, model: use.model }} step={use.step || fileAgent.name} />
                {agentOverridden(use, fileAgent) && <span className="pill pill-info">Overridden</span>}
              </li>;
            })}</ul>
          </div>}
        </>}
      <div className="inspector-block">
        <h3 className="label">{multi ? "Shared prompt" : "Prompt"}</h3>
        {prompt
          ? <pre className="inspector-prompt">{prompt}</pre>
          : <p className="ticket-meta">No prompt body.</p>}
      </div>
    </div>}
  </li>;
}

export function PipelinesPage({ onSignedOut }) {
  const { data, error, refreshing, retrying, retry } = useResource(["/api/v1/pipelines", "/api/v1/agents"], onSignedOut);
  const [pipelinesRes, agents] = data || [];
  const [showPipelineSpecific, setShowPipelineSpecific] = useState(false);
  const [showUnused, setShowUnused] = useState(false);
  const pipelineList = pipelinesRes?.pipelines || pipelinesRes?.presets || [];
  const updates = pipelinesRes?.updates || [];
  const agentsByName = new Map((agents?.agents || []).map(agent => [agent.name, agent]));
  const grouped = groupAgents(agents?.agents || []);
  const pipelineSpecificCount = grouped.pipelineGroups.reduce((sum, entry) => sum + entry.groups.length, 0);
  const hasActiveAgents = grouped.primary.length > 0 || pipelineSpecificCount > 0;
  const loading = !data && !error;

  return <>
    <SettingsHead
      title="Pipelines and agents"
      sub={data && `${pipelineList.length} ${pipelineList.length === 1 ? "pipeline" : "pipelines"} and ${agents.agents.length} ${agents.agents.length === 1 ? "agent" : "agents"}.`}
      loading={loading}
      refreshing={Boolean(data && refreshing)}
    />
    <p className="page-note">These come from <code>factory/pipelines/</code> and <code>factory/agents/</code>. Click any step or agent to inspect its script, front matter, or prompt. Change them in git and run <code>jidoka reload</code>.</p>
    {updates.length > 0 && <div className="page-warning factory-warning" role="status">
      <p><strong>{factoryUpdateLine(updates)}</strong> Run <code>jidoka factory upgrade</code>, then <code>jidoka reload</code>.</p>
      <ul className="factory-warning-files">
        {updates.map(file => <li key={file.path}>
          <code>{file.path}</code>
          {file.status === "edited" && " (edited locally)"}
          {file.status === "missing" && " (missing)"}
        </li>)}
      </ul>
    </div>}
    {error && <ErrorBanner message={error} onRetry={retry} retrying={retrying} />}
    {loading && <PipelinesSkeleton />}
    {data && <>
      <section className="settings-section" aria-labelledby="pipelines-title">
        <h2 id="pipelines-title" className="chart-title">Pipelines</h2>
        {pipelineList.length
          ? <ul className="preset-cards">{pipelineList.map(pipeline => <PipelineCard key={pipeline.name} pipeline={pipeline} isDefault={pipeline.name === pipelinesRes.default} agentsByName={agentsByName} />)}</ul>
          : <p className="empty">No pipelines yet. Add a YAML file under <code>factory/pipelines/</code> and run <code>jidoka reload</code>.</p>}
      </section>
      <section className="settings-section" aria-labelledby="agents-title">
        <h2 id="agents-title" className="chart-title">Agents</h2>
        {agents.agents.length
          ? <>
            {grouped.primary.length > 0 && <div className="agent-section-group">
              {grouped.hasShared && <h3 className="label">Reusable roles</h3>}
              <ul className="list" aria-label={grouped.hasShared ? "Reusable agents" : "Agents"}>
                {grouped.primary.map(group => <AgentGroupRow key={group.key} group={group} fileAgentsByName={agentsByName} />)}
              </ul>
            </div>}
            {grouped.pipelineGroups.length > 0 && (grouped.hasShared
              ? <div className="agent-more-section">
                <Button type="button" variant="ghost" size="sm" className="agent-more-toggle" aria-expanded={showPipelineSpecific} onClick={() => setShowPipelineSpecific(open => !open)}>
                  <ChevronRight className={cn("size-3.5 agent-more-chevron", showPipelineSpecific && "agent-more-chevron-open")} aria-hidden="true" />
                  {showPipelineSpecific ? `Hide pipeline-specific (${pipelineSpecificCount})` : `Show pipeline-specific (${pipelineSpecificCount})`}
                </Button>
                {showPipelineSpecific && <div className="agent-preset-groups">{grouped.pipelineGroups.map(({ pipeline, groups }) => <div key={pipeline} className="agent-section-group">
                  <h3 className="label">Only in {pipeline}</h3>
                  <ul className="list" aria-label={`Agents only in ${pipeline}`}>
                    {groups.map(group => <AgentGroupRow key={group.key} group={group} fileAgentsByName={agentsByName} />)}
                  </ul>
                </div>)}</div>}
              </div>
              : <div className="agent-preset-groups">{grouped.pipelineGroups.map(({ pipeline, groups }) => <div key={pipeline} className="agent-section-group">
                <h3 className="label">{pipeline}</h3>
                <ul className="list" aria-label={`Agents in ${pipeline}`}>
                  {groups.map(group => <AgentGroupRow key={group.key} group={group} fileAgentsByName={agentsByName} />)}
                </ul>
              </div>)}</div>)}
            {grouped.unused.length > 0 && (hasActiveAgents
              ? <div className="agent-more-section">
                <Button type="button" variant="ghost" size="sm" className="agent-more-toggle" aria-expanded={showUnused} onClick={() => setShowUnused(open => !open)}>
                  <ChevronRight className={cn("size-3.5 agent-more-chevron", showUnused && "agent-more-chevron-open")} aria-hidden="true" />
                  {showUnused ? `Hide unused (${grouped.unused.length})` : `Show unused (${grouped.unused.length})`}
                </Button>
                {showUnused && <ul className="list" aria-label="Unused agents">
                  {grouped.unused.map(group => <AgentGroupRow key={group.key} group={group} fileAgentsByName={agentsByName} />)}
                </ul>}
              </div>
              : <ul className="list" aria-label="Unused agents">
                {grouped.unused.map(group => <AgentGroupRow key={group.key} group={group} fileAgentsByName={agentsByName} />)}
              </ul>)}
          </>
          : <p className="empty">No agents. A step runs one with <code>jidoka agent &lt;name&gt;</code>.</p>}
      </section>
    </>}
  </>;
}
