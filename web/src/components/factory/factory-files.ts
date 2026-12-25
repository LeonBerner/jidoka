import type { GetFactoryChangesResponse } from "@/gen/jidoka/v1/pipelines_pb";

export function factoryFilesLine(files: number): string {
  return files === 1 ? "1 factory file changed since the last reload" : `${files} factory files changed since the last reload`;
}

export function showsFactoryChanges(changes: GetFactoryChangesResponse | undefined, pipeline?: string): changes is GetFactoryChangesResponse {
  if (!changes || (!changes.files.length && !changes.problem)) return false;
  return pipeline === undefined || changes.pipelines.includes(pipeline);
}
