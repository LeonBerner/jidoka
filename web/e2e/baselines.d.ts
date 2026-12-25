export interface Artifact {
  expired: boolean;
  created_at: string;
  workflow_run: { id: number; head_branch: string; head_sha: string; repository_id: number; head_repository_id: number };
}

export function baselineRun(artifacts: Artifact[], base?: string): number | undefined;
