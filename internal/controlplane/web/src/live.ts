import { Code, ConnectError, createClient, type Transport } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import type { QueryClient } from "@tanstack/react-query";
import { useQueryClient } from "@tanstack/react-query";
import { useEffect } from "react";
import { InsightsService } from "@/gen/jidoka/v1/insights_pb";
import { JobService, type GetJobResponse, type WatchJobResponse, type WatchJobsResponse } from "@/gen/jidoka/v1/jobs_pb";
import { eventsKey } from "./job/use-runs-events";
import { keyOf, useEndSession } from "./query";

// With the 250 ms the control plane batches by, a change shows within half a second.
const windowMillis = 100;

const firstRetryMillis = 1000;
const lastRetryMillis = 30_000;

function mentions(answer: GetJobResponse | undefined, changed: ReadonlySet<string>): boolean {
  if (!answer?.job) return false;
  return changed.has(answer.job.id) || changed.has(answer.job.parentId) || answer.children.some(child => changed.has(child.id)) || answer.compared.some(({ job }) => job && changed.has(job.id));
}

class Scheduler {
  private jobs = new Set<string>();
  private runs = new Set<string>();
  private everything = false;
  private timer: ReturnType<typeof setTimeout> | undefined;

  constructor(private client: QueryClient, private transport: Transport) {}

  job(jobId: string) {
    this.jobs.add(jobId);
    this.arm();
  }

  run(runId: string) {
    this.runs.add(runId);
    this.arm();
  }

  all() {
    this.everything = true;
    this.arm();
  }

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
        // A read still on its way for a job that was not answered yet possibly started before the change.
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

const final = new Set([Code.NotFound, Code.PermissionDenied, Code.InvalidArgument]);

// A hidden tab closes the stream, as a browser allows few connections to one host.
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

// Mount useLiveJobs once, where the person is signed in.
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
