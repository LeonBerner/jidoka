import type { MessageInitShape } from "@bufbuild/protobuf";
import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { JobService, type LineCommentSchema } from "@/gen/tsune/v1/jobs_pb";
import { keyOf, useAction, useWrite } from "./query";

// The error of a decision and the reason that failed with it go along to the next gate, and no further.
export function useGateDecision(jobId: string, runId: string, paused: boolean) {
  const client = useQueryClient();
  const [gates, setGates] = useState<{ now: string; before?: string }>({ now: runId });
  if (gates.now !== runId) setGates({ now: runId, before: gates.now });
  const [draft, setDraft] = useState({ runId, reason: "", failed: false });
  const [decidedRun, setDecidedRun] = useState(runId);
  const afterFailure = { onError: () => { void client.invalidateQueries({ queryKey: keyOf(JobService) }); } };
  const approve = useWrite(JobService.method.approveGate, afterFailure);
  const deny = useWrite(JobService.method.denyGate, afterFailure);
  const back = useWrite(JobService.method.sendBackGate, afterFailure);
  const { busy, error, run } = useAction<"approve" | "deny" | "send_back">();
  const reason = draft.runId === runId || (draft.failed && draft.runId === gates.before) ? draft.reason : "";

  const setReason = (typed: string) => setDraft(current => ({ runId, reason: typed, failed: current.failed && current.runId === runId }));
  async function take(decision: NonNullable<typeof busy>, request: () => Promise<unknown>) {
    if (paused || busy) return;
    setDraft({ runId, reason, failed: false });
    setDecidedRun(runId);
    const counted = await run(decision, request);
    setDraft(current => current.runId !== runId ? current : counted ? { runId, reason: "", failed: false } : { ...current, failed: true });
  }
  const decide = (decision: "approve" | "deny") =>
    take(decision, () => (decision === "approve" ? approve : deny).mutateAsync({ jobId, reason: reason.trim(), runId }));
  const sendBack = (comments: MessageInitShape<typeof LineCommentSchema>[], changeRunId: string) =>
    take("send_back", () => back.mutateAsync({ jobId, message: reason.trim(), comments, runId: changeRunId }));
  return { reason, setReason, decide, sendBack, busy, error: decidedRun === runId || decidedRun === gates.before ? error : "" };
}
