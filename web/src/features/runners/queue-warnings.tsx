import { Fragment } from "react";
import type { Job } from "@/gen/jidoka/v1/jobs_pb";
import type { RunQueue, Runner } from "@/gen/jidoka/v1/runners_pb";
import { Banner } from "@/components/ui/banner";
import { Code } from "@/components/ui/code";
import { cn, focusRing } from "@/components/class-names";
import { useHarnesses } from "@/shared/harnesses";
import { jobHref } from "@/routes";
import { blockedHint, blockedLine, labelWaits, queueLine, runnerStartCommand, stalled, type LabelWait } from "@/shared/fleet";

const jobsNamed = 2;

function Waiting({ wait }: { wait: LabelWait }) {
  const named = wait.jobs.slice(0, jobsNamed);
  const more = wait.jobs.length - named.length;
  const joiner = (index: number) => index === 0 ? "" : index === named.length - 1 && !more ? " and " : ", ";
  return <p data-label-wait={wait.label}>
    {named.map((job, index) => <Fragment key={job.id}>
      {joiner(index)}
      <a href={jobHref(job.id)} className={cn("rounded-inner underline underline-offset-2", focusRing)}>{job.title || job.id}</a>
    </Fragment>)}
    {more > 0 && ` and ${more} more`} {wait.jobs.length === 1 ? "needs" : "need"} label <Code>{wait.label}</Code>.
  </p>;
}

export function QueueWarnings({ runners, queue, queued, now }: { runners: Runner[]; queue?: RunQueue; queued?: Job[]; now?: number }) {
  const stopped = stalled(runners, queue);
  const blocked = blockedLine(useHarnesses(), queue);
  return <>
    {stopped && <Banner data-runners-stalled title="No runner is online, so waiting runs cannot start">
      <p>{queueLine(queue, now)}.</p>
      <p>{runners.length
        ? <>Check why the runners below stopped answering, or start one with <Code>{runnerStartCommand}</Code>.</>
        : <>Connect a runner below to start them.</>}</p>
    </Banner>}
    {blocked && <Banner data-runners-blocked title={blocked}>
      <p>{blockedHint(queue)}</p>
      {labelWaits(queue, queued).map(wait => <Waiting key={wait.label} wait={wait} />)}
    </Banner>}
  </>;
}
