import React from "react";
import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { Badge } from "@/components/ui/badge";
import { Code } from "@/components/ui/code";
import { Description, DescriptionList } from "@/components/ui/description-list";
import { TextLink } from "@/components/ui/text-link";
import type { Job, JobFigures, Run } from "@/gen/jidoka/v1/jobs_pb";
import { durationMillis, timestampISO } from "@/lib/timestamp";
import { relativeTime } from "../display";
import { formatDuration, mergedBy, noPullRequest, sourceLink, sourceLinkText, type JobStateName } from "../jobs";
import { PRChip } from "../pr-chip";
import { RiskBadge } from "../risk-badge";
import { navHref } from "../routes";
import { Source } from "../source-mark";
import { spend, spendTitle } from "../step-log";

function Time({ value }: { value: Timestamp | undefined }) {
  return <time dateTime={timestampISO(value)} title={timestampISO(value)}>{relativeTime(value)}</time>;
}

// jobInputs are the variables a job was started with, but the repository,
// which has its own line, and any left empty.
function jobInputs(job: Job): [string, string][] {
  return Object.entries(job.inputs)
    .filter(([name, value]) => name !== "repo" && value !== "")
    .sort(([a], [b]) => a.localeCompare(b));
}

// JobFacts is what the job is and where it stands, under its title: one
// inline list an operator scans across. A queued job's labels show where it
// says what it waits for, so they are left out here while it waits.
export function JobFacts({ job, state, runs, figures }: { job: Job; state: JobStateName; runs: Run[]; figures?: JobFigures }) {
  const original = sourceLink(job);
  const inputs = jobInputs(job);
  const elapsedMillis = durationMillis(figures?.elapsed) ?? 0;
  const elapsed = elapsedMillis > 0 ? formatDuration(elapsedMillis) : "";
  const costUnknown = runs.some(run => run.steps.some(step => step.costUnknown));
  const merger = mergedBy(job);
  const spent = figures ? spend({ tokens: figures.tokens, costUsd: figures.costUsd, costUnknown }) : "";
  return <DescriptionList label="Job" layout="inline" data-job-facts>
    <Description term="Project">{job.repository}</Description>
    {job.baseBranch && <Description term="Base branch"><Code>{job.baseBranch}</Code></Description>}
    <Description term="Pipeline"><TextLink href={navHref("pipelines")} className="font-mono">{job.pipeline}</TextLink></Description>
    {inputs.length > 0 && <Description term="Inputs">{inputs.map(([name, value]) => <span key={name} data-job-input className="inline-flex items-baseline gap-1"><Code>{name}</Code><span>{value}</span></span>)}</Description>}
    {job.runsOn.length > 0 && <Description term="Runs on">{job.runsOn.map(label => <Badge key={label} data-runner-label>{label}</Badge>)}</Description>}
    <Description term="Source">
      <Source source={job.source} />
      {original && <TextLink href={original} external>{sourceLinkText(original)}</TextLink>}
    </Description>
    <Description term="Started by">{job.createdBy}</Description>
    <Description term="Created"><Time value={job.createdAt} /></Description>
    <Description term="Pull request">
      {job.pullRequest ? <><PRChip job={job} /><RiskBadge job={job} />{job.pullRequest.stateChangedAt && <span className="text-text-secondary"><Time value={job.pullRequest.stateChangedAt} /></span>}</> : noPullRequest(state)}
    </Description>
    {merger && <Description term="Merged by">{merger}</Description>}
    {elapsed && <Description term="Run time"><span title="Combined run time across runs, excluding wait time">{elapsed}</span></Description>}
    {spent && <Description term="Spend"><span title={spendTitle(costUnknown)}>{spent}</span></Description>}
  </DescriptionList>;
}
