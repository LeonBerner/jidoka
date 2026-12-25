import { expect, test } from "vitest";
import { baselineRun, type Artifact } from "../../e2e/baselines.js";

function artifact(id: number, sha: string, run: Partial<Artifact["workflow_run"]> = {}, expired = false): Artifact {
  const workflow_run = { id, head_branch: "main", head_sha: sha, repository_id: 1, head_repository_id: 1, ...run };
  return { expired, created_at: `2026-01-0${id}T00:00:00Z`, workflow_run };
}

test("a pull request compares with the run of its base commit", () => {
  expect(baselineRun([artifact(1, "a"), artifact(2, "b")], "a")).toBe(1);
});

test("without a run of the base commit, the newest run on main counts", () => {
  expect(baselineRun([artifact(1, "a"), artifact(3, "c"), artifact(2, "b")], "z")).toBe(3);
  expect(baselineRun([artifact(1, "a"), artifact(2, "b", {}, true)])).toBe(1);
});

test("only a run on this repository's main counts", () => {
  expect(baselineRun([artifact(1, "a", { head_branch: "topic" }), artifact(2, "b", { head_repository_id: 2 })], "b")).toBeUndefined();
});
