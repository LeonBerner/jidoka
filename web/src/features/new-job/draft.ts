import { HistoryKind, type GetJobResponse } from "@/gen/jidoka/v1/jobs_pb";
import { noOptions, readOptions } from "@/shared/agent-options";
import type { DraftFields } from "@/shared/new-job";

export function draftFrom({ job, history }: Pick<GetJobResponse, "job" | "history">): DraftFields {
  return {
    repo: job?.repository ?? "",
    baseBranch: job?.baseBranch ?? "",
    pipeline: job?.pipeline ?? "",
    inputs: { ...job?.inputs },
    options: readOptions(job?.options),
    prompt: history.find(entry => entry.kind === HistoryKind.REQUEST)?.body ?? "",
  };
}

export function draftOn(pipeline: string): DraftFields {
  return { repo: "", baseBranch: "", pipeline, inputs: {}, options: noOptions, prompt: "" };
}
