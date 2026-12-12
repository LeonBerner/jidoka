// How a change to a job reaches the screen: two Connect server streams, and no
// polling, but for a queued job on screen, whose wait turns on the runners
// (job/use-job.ts). This is the one place the app opens a stream, and so the one
// exception to reading only through the cache: a stream is not a read, it only
// says which reads have gone stale, and the cache asks for them again.
//
//   WatchJobs  mounted once for the signed-in app (useLiveJobs). It names each
//              job that changes, and the jobs list, the inbox, the stats and
//              every open job that mentions it are read again.
//   WatchJob   mounted on the job page (useLiveJob). It carries the job's
//              event log and names each run that changes, so a run's events
//              are read again from the cursor the cache holds.
//
// Both feed one scheduler per cache, which folds the names it hears in a short
// window into one read of each answer, so two streams naming a job cost one.
import { Code, ConnectError, createClient, type Transport } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import type { QueryClient } from "@tanstack/react-query";
import { useQueryClient } from "@tanstack/react-query";
import { useEffect } from "react";
import { InsightsService } from "@/gen/jidoka/v1/insights_pb";
import { JobService, type GetJobResponse, type WatchJobResponse, type WatchJobsResponse } from "@/gen/jidoka/v1/jobs_pb";
import { eventsKey } from "./job/use-runs-events";
import { keyOf, useEndSession } from "./query";

// A burst of changes is read once, this long after its first. With the 250 ms
// the control plane batches by, a change shows within half a second.
const windowMillis = 100;

// A stream that fails is opened again after one second, then two, doubling up to
// half a minute, and after a message that came through it starts over.
const firstRetryMillis = 1000;
const lastRetryMillis = 30_000;

// What a read of a job says about the jobs it mentions: itself, its parent and
// its children. A change to any of them can change what it shows.
function mentions(answer: GetJobResponse | undefined, changed: ReadonlySet<string>): boolean {
  if (!answer?.job) return false;
  return changed.has(answer.job.id) || changed.has(answer.job.parentId) || answer.children.some(child => changed.has(child.id));
}

// A Scheduler turns what the streams hear into reads of the cache. Each answer
// is read again once per window, however many times it was named.
class Scheduler {
  private jobs = new Set<string>();
  private runs = new Set<string>();
  private everything = false;
  private timer: ReturnType<typeof setTimeout> | undefined;

  constructor(private client: QueryClient, private transport: Transport) {}

  // job says one job changed.
  job(jobId: string) {
    this.jobs.add(jobId);
    this.arm();
  }

  // run says one run's events changed.
  run(runId: string) {
    this.runs.add(runId);
    this.arm();
  }

  // all says every job answer may be stale, as when a stream has just opened.
  all() {
    this.everything = true;
    this.arm();
  }

  // eventsOf says the events of every run of a job may be stale, as when the
  // stream of that job has just opened. The runs are those the cache holds.
  eventsOf(jobId: string) {
    const answer = this.client.getQueriesData<GetJobResponse>({ queryKey: keyOf(JobService.method.getJob) }).map(([, data]) => data).find(data => data?.job?.id === jobId);
    for (const run of answer?.runs ?? []) this.runs.add(run.id);
    this.arm();
  }

  private arm() {
    this.timer ??= setTimeout(() => this.flush(), windowMillis);
  }

  private flush() {
    const { client, transport, jobs, runs, everything } = this;
    this.jobs = new Set();
    this.runs = new Set();
    this.everything = false;
    this.timer = undefined;

    if (everything || jobs.size) {
      for (const reads of [JobService.method.listJobs, InsightsService.method.getStats]) client.invalidateQueries({ queryKey: keyOf(reads) });
      client.invalidateQueries({
        queryKey: keyOf(JobService.method.getJob),
        // A read still on its way for a job that was not answered yet may have started before the change.
        predicate: query => everything || (query.state.data === undefined ? query.state.fetchStatus === "fetching" : mentions(query.state.data as GetJobResponse, jobs)),
      });
    }
    for (const runId of runs) client.invalidateQueries({ queryKey: eventsKey(transport, runId), exact: true });
  }
}

const schedulers = new WeakMap<QueryClient, Scheduler>();

function schedulerFor(client: QueryClient, transport: Transport): Scheduler {
  let scheduler = schedulers.get(client);
  if (!scheduler) {
    scheduler = new Scheduler(client, transport);
    schedulers.set(client, scheduler);
  }
  return scheduler;
}

// A failure that opening the stream again cannot cure: the job is gone, the
// person may not read it, or the request is wrong.
const final = new Set([Code.NotFound, Code.PermissionDenied, Code.InvalidArgument]);

// keepOpen holds a stream open for as long as the tab shows, and returns what
// closes it. A stream that ends or fails is opened again with a growing pause;
// a hidden tab closes it, as a browser allows few connections to one host, and
// showing the tab opens it at once. open is asked for a new stream each time,
// so it may carry what the last one read. A refusal for lack of a sign-in ends
// the session, which is not retried. A heartbeat, which the control plane sends
// on a stream quiet for 30 seconds so a proxy does not close it, says nothing.
function keepOpen<T extends { heartbeat: boolean }>(open: (signal: AbortSignal) => AsyncIterable<T>, onMessage: (message: T) => void, onSignedOut: () => void): () => void {
  let live: AbortController | undefined;
  let retry: ReturnType<typeof setTimeout> | undefined;
  let failures = 0;
  let done = false;

  const close = () => {
    clearTimeout(retry);
    retry = undefined;
    live?.abort();
    live = undefined;
  };

  async function connect() {
    if (done || live || document.hidden) return;
    const own = (live = new AbortController());
    try {
      for await (const message of open(own.signal)) {
        failures = 0;
        if (!message.heartbeat) onMessage(message);
      }
    } catch (failure) {
      if (own.signal.aborted) return;
      const code = ConnectError.from(failure).code;
      if (code === Code.Unauthenticated) {
        done = true;
        onSignedOut();
        return;
      }
      if (final.has(code)) {
        done = true;
        return;
      }
    }
    if (own.signal.aborted) return;
    live = undefined;
    retry = setTimeout(connect, Math.min(firstRetryMillis * 2 ** failures++, lastRetryMillis));
  }

  const onVisibility = () => {
    if (document.hidden) {
      close();
      return;
    }
    clearTimeout(retry);
    retry = undefined;
    failures = 0;
    void connect();
  };
  document.addEventListener("visibilitychange", onVisibility);
  void connect();
  return () => {
    done = true;
    document.removeEventListener("visibilitychange", onVisibility);
    close();
  };
}

// useLiveJobs keeps every read of jobs current while the app is open. Mount it
// once, where the person is signed in.
export function useLiveJobs() {
  const client = useQueryClient();
  const transport = useTransport();
  const signedOut = useEndSession();
  useEffect(() => {
    const scheduler = schedulerFor(client, transport);
    const jobs = createClient(JobService, transport);
    const close = keepOpen(
      (signal) => jobs.watchJobs({}, { signal }),
      ({ jobId }: WatchJobsResponse) => (jobId ? scheduler.job(jobId) : scheduler.all()),
      signedOut,
    );
    return close;
  }, [client, transport, signedOut]);
}

// useLiveJob keeps one job's page current: each event in its log reads the job
// again, and each run it names reads that run's events again. A stream that
// opens again says where the last one stopped, so no event is missed or seen
// twice.
export function useLiveJob(jobId: string) {
  const client = useQueryClient();
  const transport = useTransport();
  const signedOut = useEndSession();
  useEffect(() => {
    const scheduler = schedulerFor(client, transport);
    const jobs = createClient(JobService, transport);
    let sinceSeq: bigint | undefined;
    const close = keepOpen(
      (signal) => jobs.watchJob({ jobId, sinceSeq }, { signal }),
      ({ seq, event, runId }: WatchJobResponse) => {
        sinceSeq = seq;
        if (event) {
          scheduler.job(jobId);
        } else if (runId) {
          scheduler.run(runId);
        } else {
          scheduler.job(jobId);
          scheduler.eventsOf(jobId);
        }
      },
      signedOut,
    );
    return close;
  }, [client, transport, signedOut, jobId]);
}
