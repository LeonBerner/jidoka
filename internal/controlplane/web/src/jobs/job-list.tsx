import type { MouseEvent } from "react";
import { StatusIcon } from "@/components/ui/status-icon";
import { StepLamp } from "@/components/ui/step-lamp";
import type { Job } from "@/gen/jidoka/v1/jobs_pb";
import { timestampISO } from "@/lib/timestamp";
import { cn } from "@/lib/utils";
import { relativeTime } from "../display";
import { jobAndon, stepAndon, stepWords } from "../job/states";
import { jobState, sourceLabel } from "../jobs";
import { PRChip } from "../pr-chip";
import { RiskBadge } from "../risk-badge";
import { jobHref } from "../routes";
import { SourceIcon } from "../source-mark";
import type { PipelineNode } from "../step-log";
import type { Group } from "./list";

// Lamps are a live job's steps, one unlabelled lamp each, read out as one
// sentence.
function Lamps({ steps }: { steps: PipelineNode[] }) {
  const said = steps.map(step => `${step.name} ${(stepWords[step.state] || step.state).toLowerCase()}`).join(", ");
  return <span data-job-lamps role="img" aria-label={`Steps: ${said}`} className="flex items-center gap-1">
    {steps.map(step => <StepLamp key={step.name} state={stepAndon(step.state).state} />)}
  </span>;
}

// The row draws its link's focus ring inside its own edges, so the ring goes
// round the whole row and the list does not cut it off.
const rowRing = "has-[[data-job-title]:focus-visible]:outline-2 has-[[data-job-title]:focus-visible]:-outline-offset-2 has-[[data-job-title]:focus-visible]:outline-solid has-[[data-job-title]:focus-visible]:outline-(color:--focus-outline-color)";

// The selected row is lit. A row selected only because it comes first is lit
// only while the preview beside the list shows it.
const lit = "border-l-text-primary bg-background-hover";
const litBesidePreview = "@4xl/page:border-l-text-primary @4xl/page:bg-background-hover";

type RowProps = {
  job: Job;
  selected: boolean;
  // chosen says a person chose the selected row, with a click or a key.
  chosen: boolean;
  steps?: PipelineNode[];
  now: number;
  onOpen: (event: MouseEvent<HTMLAnchorElement>, id: string) => void;
};

// JobRow is one job: its state, its title over its ID, project, pipeline and
// source, then the merge gate's risk, its pull request, a live job's step
// lamps and when it last changed. The title links to the job and covers the
// row; the pull request is a link of its own above it. In a narrow list a row
// keeps its state, title and age.
function JobRow({ job, selected, chosen, steps, now, onOpen }: RowProps) {
  const state = jobState(job);
  const andon = jobAndon(state, job);
  const title = job.title || job.id;
  return <li data-job-row={job.id} data-state={state} data-selected={selected || undefined} className={cn(
    "relative grid min-h-(--size-row-default) grid-cols-[auto_minmax(0,1fr)_auto] items-center gap-x-3 border-b border-l-2 border-b-border-subtle border-l-transparent py-1 pr-4 pl-3 max-md:min-h-(--size-row-touch)",
    "transition-colors duration-(--duration-fast) ease-standard hover:bg-background-hover",
    rowRing,
    selected && (chosen ? lit : litBesidePreview),
  )}>
    <StatusIcon state={andon.state} icon={andon.icon} label={andon.label} />
    <div className="flex min-w-0 flex-col">
      <a
        data-job-title
        href={jobHref(job.id)}
        aria-current={selected || undefined}
        title={title}
        onClick={event => onOpen(event, job.id)}
        className="text-sm font-medium text-text-primary outline-none [overflow-wrap:anywhere] after:absolute after:inset-0 after:content-[''] @lg:truncate"
      >{title}</a>
      <p data-job-meta className="flex min-w-0 items-center gap-3 text-xs whitespace-nowrap text-text-secondary @max-lg:hidden">
        <span className="font-mono">{job.id}</span>
        <span className="min-w-0 truncate">{job.repository}</span>
        {job.pipeline && <span className="min-w-0 truncate font-mono">{job.pipeline}</span>}
        <span className="inline-flex items-center gap-1"><SourceIcon source={job.source} className="size-(--size-icon-sm) shrink-0" />{sourceLabel(job.source)}</span>
      </p>
    </div>
    <div className="flex items-center gap-3 [&_a]:relative [&_a]:z-10">
      <span className="flex items-center gap-2 @max-lg:hidden">
        <RiskBadge job={job} />
        <PRChip job={job} />
        {steps && steps.length > 0 && <Lamps steps={steps} />}
      </span>
      <time dateTime={timestampISO(job.updatedAt)} title={timestampISO(job.updatedAt)} className="min-w-14 text-right text-xs whitespace-nowrap text-text-secondary tabular-nums">{relativeTime(job.updatedAt, now)}</time>
    </div>
  </li>;
}

type JobListProps = {
  groups: Group[];
  selected: string;
  chosen: boolean;
  steps: Map<string, PipelineNode[]>;
  now: number;
  onOpen: RowProps["onOpen"];
};

// JobList is the jobs in their groups, each under a heading that names it and
// counts its jobs.
export function JobList({ groups, selected, chosen, steps, now, onOpen }: JobListProps) {
  return <div data-job-list>
    {groups.map(group => <section key={group.id} data-job-group={group.id} aria-labelledby={`jobs-${group.id}`}>
      <h2 id={`jobs-${group.id}`} className="flex h-(--size-element-md) items-center gap-2 border-b border-border-subtle px-4 text-xs font-medium text-text-secondary">
        {group.label}
        <span data-group-count className="font-normal text-text-tertiary tabular-nums">{group.jobs.length}</span>
      </h2>
      <ul aria-labelledby={`jobs-${group.id}`}>
        {group.jobs.map(job => <JobRow key={job.id} job={job} selected={job.id === selected} chosen={chosen} steps={steps.get(job.id)} now={now} onOpen={onOpen} />)}
      </ul>
    </section>)}
  </div>;
}
