import { JobService } from "@/gen/jidoka/v1/jobs_pb";
import { useWrite } from "../query";

// useGateDecision approves or denies the gate a job waits at, with an optional
// reason. The job page, the Inbox and the command palette all decide through
// it, so they send the same request, and each of them, and every other screen
// that shows the job, reads it again once the decision is made. busy names the
// decision in flight. A failure carries the server's own words.
export function useGateDecision() {
  const approve = useWrite(JobService.method.approveGate);
  const deny = useWrite(JobService.method.denyGate);
  const busy: "approve" | "deny" | "" = approve.isPending ? "approve" : deny.isPending ? "deny" : "";
  const decide = (jobId: string, action: "approve" | "deny", reason = "") =>
    (action === "approve" ? approve : deny).mutateAsync({ jobId, reason: reason.trim() });
  return { decide, busy };
}
