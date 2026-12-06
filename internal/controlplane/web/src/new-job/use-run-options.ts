import { useMemo } from "react";
import { useQuery } from "@connectrpc/connect-query";
import type { Pipeline } from "@/gen/jidoka/v1/pipelines_pb";
import { PipelineService } from "@/gen/jidoka/v1/pipelines_pb";
import { RunnerService, type Runner } from "@/gen/jidoka/v1/runners_pb";
import { SetupService } from "@/gen/jidoka/v1/setup_pb";
import { errorText, useRetry } from "../query";

// RunOptions is what the New job form chooses from.
export type RunOptions = {
  pipelines: Pipeline[];
  defaultPipeline?: string;
  repositories: string[];
  runners: Runner[];
  runnersLoaded: boolean;
};

// useRunOptions loads what the New job form chooses from: the pipelines, the
// connected repositories, and the runners, which say which harnesses are
// online. Runners are a nicety: when they fail to load, the form still opens
// and only the "no runners online" notice is left out. The form opens once all
// three have answered, so it does not change shape under the person.
export function useRunOptions() {
  const pipelines = useQuery(PipelineService.method.listPipelines);
  const repositories = useQuery(SetupService.method.listRepositories);
  const fleet = useQuery(RunnerService.method.listRunners);
  const { retry, retrying } = useRetry(async () => { await Promise.all([pipelines.refetch(), repositories.refetch(), fleet.refetch()]); });
  const pipelineReply = pipelines.data;
  const repositoryReply = repositories.data;
  const fleetReply = fleet.data;
  const asked = !fleet.isPending;
  const options = useMemo<RunOptions | null>(
    () => pipelineReply && repositoryReply && asked ? {
      pipelines: pipelineReply.pipelines,
      defaultPipeline: pipelineReply.defaultPipeline,
      repositories: repositoryReply.repositories,
      runners: fleetReply?.runners ?? [],
      runnersLoaded: fleetReply !== undefined,
    } : null,
    [pipelineReply, repositoryReply, fleetReply, asked],
  );
  return { options, loadError: errorText(pipelines.error) || errorText(repositories.error), retrying, retry };
}
