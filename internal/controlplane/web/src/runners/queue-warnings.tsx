import type { RunQueue, Runner } from "@/gen/jidoka/v1/runners_pb";
import { Banner } from "@/components/ui/banner";
import { Code } from "@/components/ui/code";
import { blockedHint, blockedLine, queueLine, runnerStartCommand, stalled } from "./fleet";

// QueueWarnings says why queued runs are not starting, when they are not: no
// runner is online at all, or none online has what the runs need. Either way
// the line has stopped and a person must act, so it leads the screen.
export function QueueWarnings({ runners, queue, now }: { runners: Runner[]; queue?: RunQueue; now?: number }) {
  const stopped = stalled(runners, queue, now);
  const blocked = blockedLine(queue);
  return <>
    {stopped && <Banner data-runners-stalled title="No runner is online, so waiting runs cannot start">
      <p>{queueLine(queue, now)}.</p>
      <p>{runners.length
        ? <>Check why the runners below stopped answering, or start one with <Code>{runnerStartCommand}</Code>.</>
        : <>Connect a runner below to start them.</>}</p>
    </Banner>}
    {blocked && <Banner data-runners-blocked title={blocked}>
      <p>{blockedHint(queue)}</p>
    </Banner>}
  </>;
}
