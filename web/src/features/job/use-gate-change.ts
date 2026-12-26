import { useQuery } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useState } from "react";
import { JobService } from "@/gen/tsune/v1/jobs_pb";
import { refusedByState } from "@/api/client";
import { errorText, keyOf } from "@/api/query";

// A change of another run than the gate's means that the gate or the change is old, so both are read again.
export function useGateChange(jobId: string, runId: string) {
  const client = useQueryClient();
  const { data, error } = useQuery(JobService.method.getGateChange, { jobId }, { staleTime: Infinity, gcTime: 0 });
  const otherRun = runId && data?.runId !== runId ? data?.runId : "";
  const mismatch = otherRun ? `${runId}:${otherRun}` : "";
  const [readAgain, setReadAgain] = useState("");
  const refetch = useCallback(() => Promise.all([JobService.method.getJob, JobService.method.getGateChange]
    .map(reads => client.invalidateQueries({ queryKey: keyOf(reads) }))), [client]);
  useEffect(() => {
    if (!mismatch) return undefined;
    let current = true;
    void refetch().then(() => { if (current) setReadAgain(mismatch); });
    return () => { current = false; };
  }, [refetch, mismatch]);
  const failed = errorText(error) || (mismatch && mismatch === readAgain ? "The change of this gate did not load." : "");
  return { change: otherRun ? undefined : data, failed, refused: refusedByState(error), refetch };
}
