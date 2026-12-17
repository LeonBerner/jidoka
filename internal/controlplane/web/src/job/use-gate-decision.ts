import { JobService } from "@/gen/jidoka/v1/jobs_pb";
import { useWrite } from "../query";

// Every screen that shows the job reads it again once the decision is made.
// busy names the decision in flight.
export function useGateDecision() {
  const approve = useWrite(JobService.method.approveGate);
  const deny = useWrite(JobService.method.denyGate);
  const busy: "approve" | "deny" | "" = approve.isPending ? "approve" : deny.isPending ? "deny" : "";
  const decide = (jobId: string, action: "approve" | "deny", reason = "") =>
    (action === "approve" ? approve : deny).mutateAsync({ jobId, reason: reason.trim() });
  return { decide, busy };
}
