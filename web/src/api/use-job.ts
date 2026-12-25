import { skipToken, useQuery } from "@connectrpc/connect-query";
import { JobService } from "@/gen/jidoka/v1/jobs_pb";
import { jobState } from "@/shared/jobs";
import { pollEvery } from "./query";

// Why a queued job waits turns on the runners, which no stream announces. So
// the job is asked for again this often while it is queued and on screen.
const queuedPollMillis = 2000;
const pollQueued = pollEvery(queuedPollMillis);

export function useJob(jobId: string) {
  return useQuery(JobService.method.getJob, jobId ? { jobId } : skipToken, {
    refetchInterval: query => jobState(query.state.data?.job) === "queued" && pollQueued(query),
  });
}
