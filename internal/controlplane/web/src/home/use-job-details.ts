import { useCallback } from "react";
import { callUnaryMethod, createQueryOptions, useTransport } from "@connectrpc/connect-query";
import { useQueries, type UseQueryResult } from "@tanstack/react-query";
import { JobService, type GetJobResponse } from "@/gen/jidoka/v1/jobs_pb";

type JobDetails = { details: Map<string, GetJobResponse>; loading: Set<string> };

// useJobDetails reads GetJob for each job, under the job page's key and with
// its structural sharing, so opening a job from Home shows it at once and
// live.ts refreshes both when it changes. loading names the jobs not answered
// yet. A job whose read failed is in neither, so its row shows what the list
// already says.
export function useJobDetails(ids: string[]): JobDetails {
  const transport = useTransport();
  const key = ids.join("\n");
  const combine = useCallback((results: UseQueryResult<GetJobResponse>[]): JobDetails => {
    const jobs = key ? key.split("\n") : [];
    const details = new Map<string, GetJobResponse>();
    const loading = new Set<string>();
    results.forEach(({ data, isPending }, index) => {
      if (data) details.set(jobs[index], data);
      else if (isPending) loading.add(jobs[index]);
    });
    return { details, loading };
  }, [key]);
  return useQueries({
    queries: ids.map(jobId => {
      const { queryKey, structuralSharing } = createQueryOptions(JobService.method.getJob, { jobId }, { transport });
      return { queryKey, structuralSharing, queryFn: ({ signal }: { signal: AbortSignal }) => callUnaryMethod(transport, JobService.method.getJob, { jobId }, { signal }) };
    }),
    combine,
  });
}
