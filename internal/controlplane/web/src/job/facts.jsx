import React from "react";
import { Badge } from "@/components/ui/badge";
import { Code } from "@/components/ui/code";
import { Description, DescriptionList } from "@/components/ui/description-list";
import { TextLink } from "@/components/ui/text-link";
import { relativeTime } from "../display.jsx";
import { formatDuration, noPullRequest, sourceLink, sourceLinkText } from "../jobs.js";
import { PRChip } from "../pr-chip.jsx";
import { jobHref } from "../routes.js";
import { Source } from "../source-mark.jsx";
import { spend, spendTitle } from "../step-log.js";

function Time({ value }) {
  return <time dateTime={value} title={value}>{relativeTime(value)}</time>;
}

// jobInputs are the variables a job was started with, but the repository,
// which has its own line, and any left empty.
function jobInputs(ticket) {
  return Object.entries(ticket.vars || {})
    .filter(([name, value]) => name !== "repo" && value !== "" && value != null)
    .sort(([a], [b]) => a.localeCompare(b));
}

// JobFacts is what the job is and where it stands, under its title: one
// inline list an operator scans across.
export function JobFacts({ ticket, state, parentID, runsOn, runs, figures }) {
  const original = sourceLink(ticket);
  const inputs = jobInputs(ticket);
  const elapsed = typeof figures?.elapsed === "number" && figures.elapsed > 0 ? formatDuration(figures.elapsed / 1e6) : "";
  const costUnknown = runs.some(run => (run.stages || []).some(stage => stage.cost_unknown));
  const spent = figures ? spend({ tokens: figures.tokens, cost: figures.cost, cost_unknown: costUnknown }) : "";
  return <DescriptionList label="Job" layout="inline" data-job-facts>
    <Description term="Source">
      <Source source={ticket.source} />
      {original && <TextLink href={original} external>{sourceLinkText(original)}</TextLink>}
    </Description>
    {parentID && <Description term="Parent job"><TextLink href={jobHref(parentID)} className="font-mono">{parentID}</TextLink></Description>}
    <Description term="Repository">{ticket.repo}</Description>
    {ticket.base_branch && <Description term="Base branch"><Code>{ticket.base_branch}</Code></Description>}
    <Description term="Pipeline"><Code>{ticket.pipeline || ticket.preset || ticket.agent}</Code></Description>
    {runsOn.length > 0 && <Description term="Runs on">{runsOn.map(label => <Badge key={label} data-runner-label>{label}</Badge>)}</Description>}
    {inputs.length > 0 && <Description term="Inputs">{inputs.map(([name, value]) => <span key={name} data-job-input className="inline-flex items-baseline gap-1"><Code>{name}</Code><span>{value}</span></span>)}</Description>}
    <Description term="Pull request">
      {ticket.pr_number ? <><PRChip ticket={ticket} />{ticket.pr_state_at && <span className="text-text-secondary"><Time value={ticket.pr_state_at} /></span>}</> : noPullRequest(state)}
    </Description>
    {elapsed && <Description term="Run time"><span title="Combined run time across attempts, excluding wait time">{elapsed}</span></Description>}
    {spent && <Description term="Spend"><span title={spendTitle(costUnknown)}>{spent}</span></Description>}
    <Description term="Started by">{ticket.created_by}</Description>
    <Description term="Created"><Time value={ticket.created_at} /></Description>
  </DescriptionList>;
}
