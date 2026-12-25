import { expect, test } from "vitest";
import { child, job, JobState, PullRequestState } from "@/testing/fixtures";
import { childState, mergedBy } from "./work";

test("a job another job started reads its state the same way", () => {
  expect(childState(child({ state: JobState.PR_READY }))).toBe("needs_you");
  expect(childState(child({ state: JobState.PR_READY, waitsForChecks: true }))).toBe("waiting_for_ci");
  expect(childState(child({ state: JobState.RUNNING }))).toBe("running");
});

test("a merged pull request says who merged it, when Jidoka knows", () => {
  const merged = (mergedBy: string) => job({ pullRequest: { number: 4, state: PullRequestState.MERGED, mergedBy } });
  expect(mergedBy(merged("jidoka"))).toBe("Jidoka");
  expect(mergedBy(merged("ana"))).toBe("ana");
  expect(mergedBy(merged(""))).toBe("");
  expect(mergedBy(job())).toBe("");
});
