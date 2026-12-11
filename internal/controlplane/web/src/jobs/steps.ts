// What a job's latest attempt says about each step of its pipeline, from the
// job as GetJob sends it and the step its runner says it is on. A row's step
// lamps and the preview's steps both read it, so they never disagree.
import type { GetJobResponse } from "@/gen/jidoka/v1/jobs_pb";
import type { RunnerJob } from "@/gen/jidoka/v1/runners_pb";
import { timestampMillis } from "@/lib/timestamp";
import { jobState } from "../jobs";
import { groupExecutions, pipeline, stitchExecution, type PipelineNode } from "../step-log";

type Detail = Pick<GetJobResponse, "job" | "runs" | "steps" | "history">;
type Progress = Pick<RunnerJob, "step" | "stepStartedAt">;

// latestSteps is every step of the job's pipeline, in order, as its latest
// attempt left it. A run reports its steps when it ends, so while one runs,
// the step its runner is on is running and the steps before it have passed.
// A merge a person still has to make is held, not passed.
export function latestSteps({ job, runs, steps: planned, history }: Detail, progress?: Progress): PipelineNode[] {
  const attempt = groupExecutions(runs).at(-1);
  const { list, status } = attempt
    ? stitchExecution(attempt.runs, {}, { job, history, isLatest: true })
    : { list: [], status: "queued" as const };
  const held = jobState(job) === "needs_you";
  const nodes = pipeline(planned, list, status).map(node => held && node.name === "merge" && node.state === "succeeded" ? { ...node, state: "held" as const } : node);
  const at = progress?.step ? nodes.findIndex(node => node.name === progress.step) : -1;
  if (at < 0) return nodes;
  const started = timestampMillis(progress?.stepStartedAt);
  return nodes.map((node, index) => {
    if (index === at) return { ...node, state: "running", startedAt: Number.isFinite(started) ? started : node.startedAt };
    return index < at && node.state === "pending" ? { ...node, state: "succeeded" } : node;
  });
}
