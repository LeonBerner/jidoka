import { JobService } from "@/gen/jidoka/v1/jobs_pb";
import { useAction, useWrite } from "../query";

type Decision = "approve" | "deny";

export function useGateDecision(jobId: string) {
  const approve = useWrite(JobService.method.approveGate);
  const deny = useWrite(JobService.method.denyGate);
  const { busy, error, run } = useAction<Decision>();
  const decide = (decision: Decision, reason: string) =>
    run(decision, () => (decision === "approve" ? approve : deny).mutateAsync({ jobId, reason: reason.trim() }));
  return { decide, busy, error };
}
