import { skipToken, useQuery } from "@connectrpc/connect-query";
import { JobService } from "@/gen/jidoka/v1/jobs_pb";
import { jobState } from "../jobs";
import { pollEvery } from "../query";

// Why a queued job waits turns on the runners, which no stream announces, so
// the job is asked for again this often while it is queued and on screen.
const queuedPollMillis = 2000;
const pollQueued = pollEvery(queuedPollMillis);

// useJob reads one job for its page and its preview, which share the answer.
// While the job is queued it is read again every 2 seconds, so why it waits
// stays current. A runner taking it shows at once, through the job's streams.
export function useJob(jobId: string) {
  return useQuery(JobService.method.getJob, jobId ? { jobId } : skipToken, {
    refetchInterval: query => jobState(query.state.data?.job) === "queued" && pollQueued(query),
  });
}
