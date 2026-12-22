import type { MessageInitShape } from "@bufbuild/protobuf";
import { JobService, type LineCommentSchema } from "@/gen/jidoka/v1/jobs_pb";
import { useAction, useWrite } from "../query";

type Decision = "approve" | "deny";

export function useGateDecision(jobId: string) {
  const approve = useWrite(JobService.method.approveGate);
  const deny = useWrite(JobService.method.denyGate);
  const back = useWrite(JobService.method.sendBackGate);
  const { busy, error, run } = useAction<Decision | "send_back">();
  const decide = (decision: Decision, reason: string) =>
    run(decision, () => (decision === "approve" ? approve : deny).mutateAsync({ jobId, reason: reason.trim() }));
  const sendBack = (message: string, comments: MessageInitShape<typeof LineCommentSchema>[], runId: string) =>
    run("send_back", () => back.mutateAsync({ jobId, message: message.trim(), comments, runId }));
  return { decide, sendBack, busy, error };
}
