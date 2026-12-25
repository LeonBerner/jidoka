import { expect, test } from "vitest";
import { run, step } from "@/testing/fixtures";
import { spend, steps } from "@/shared/step-log";
import { noStepsNote, repeatWords, runSpend } from "./run-words";

test("a run with no steps says why, and never waits forever on a finished run", () => {
  expect(noStepsNote("queued", false)).toBe("No step has started.");
  expect(noStepsNote("running", false)).toBe("Loading steps");
  expect(noStepsNote("running", true)).toBe("No step has started.");
  expect(noStepsNote("failed", false)).toBe("Loading steps");
  expect(noStepsNote("failed", true)).toBe("No steps ran.");
  expect(noStepsNote("cancelled", true)).toBe("No steps ran.");
});

test("a repeat says what the tool did and how often", () => {
  expect(repeatWords({ tool: "Bash", count: 4, failed: true })).toBe("Bash failed the same way 4 times");
  expect(repeatWords({ tool: "Read", count: 10, failed: false })).toBe("Read got the same result 10 times");
});

test("a run's spend adds its steps, and says when a cost is missing", () => {
  const results = [step({ name: "checkout" }), step({ name: "implement", tokens: 394651n, costUsd: 0.42 }), step({ name: "review", tokens: 524789n, costUnknown: true }), step({ name: "publish", tokens: 159671n, costUsd: 0.26 })];
  expect(runSpend(results)).toBe("1.1M tokens · $0.68+");
  expect(runSpend([step({ name: "review", tokens: 10n, costUnknown: true })])).toBe("10 tokens · cost not reported");
  expect(runSpend([])).toBe("");
});
