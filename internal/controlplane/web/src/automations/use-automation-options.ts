import { useMemo } from "react";
import { useQuery } from "@connectrpc/connect-query";
import { PipelineService } from "../gen/jidoka/v1/pipelines_pb";
import { SetupService } from "../gen/jidoka/v1/setup_pb";
import { errorText, useRetry } from "../query";
import type { EditorOptions } from "./automation-form";

// The options are shown from the cache when an earlier dialog loaded them, and
// asked again behind it.
export function useEditorOptions() {
  const repositories = useQuery(SetupService.method.listRepositories);
  const pipelines = useQuery(PipelineService.method.listPipelines);
  const { retry, retrying } = useRetry(async () => { await Promise.all([repositories.refetch(), pipelines.refetch()]); });
  const repositoryList = repositories.data?.repositories;
  const pipelineReply = pipelines.data;
  const options = useMemo<EditorOptions | null>(
    () => repositoryList && pipelineReply ? { repositories: repositoryList, pipelines: pipelineReply.pipelines, defaultPipeline: pipelineReply.defaultPipeline } : null,
    [repositoryList, pipelineReply],
  );
  const loadError = errorText(repositories.error) || errorText(pipelines.error);
  return { options, loading: !options && !loadError, loadError, retrying, retry };
}
