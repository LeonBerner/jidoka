import { expect, test } from "vitest";
import * as c from "@/testing/fixtures";
import { doneRate, formatMedianCost, formatMillis, formatPercent, formatSpend, formatTokens, formatUSD, handsFreeMerges, modelLabel, statsView } from "./stats";

test("numbers read plainly, and missing ones say so", () => {
  expect(formatPercent(0.876)).toBe("88%");
  expect(formatPercent(null)).toBe("None yet");
  expect(formatMillis(125_000)).toBe("2m 5s");
  expect(formatMillis(null)).toBe("None yet");
  expect(formatTokens(950)).toBe("950");
  expect(formatTokens(12_345)).toBe("12k");
  expect(formatTokens(4_100_000)).toBe("4.1M");
});

test("spend never presents a harness that reports no cost as $0.00", () => {
  expect(formatUSD(0.004)).toBe("$0.004");
  expect(formatUSD(0.42)).toBe("$0.42");
  expect(formatUSD(1234.5)).toBe("$1,234.50");
  expect(formatUSD(null)).toBe("None yet");

  expect(formatSpend({ costUsd: 12.5, hasCost: true, costUnknown: 0 })).toBe("$12.50");
  expect(formatSpend({ costUsd: 12.5, hasCost: true, costUnknown: 2 })).toBe("$12.50+");
  expect(formatSpend({ costUsd: 0, hasCost: false, costUnknown: 3, tokens: 45_000 })).toBe("Not reported");
  expect(formatSpend({ costUsd: 0, hasCost: false, costUnknown: 0, tokens: 12_000 })).toBe("Not reported");
  expect(formatSpend({ costUsd: 0, hasCost: false, costUnknown: 0, tokens: 0 })).toBe("None yet");

  expect(formatMedianCost({ medianCostUsd: 0.25, hasCost: true, costUnknown: 0 })).toBe("$0.25");
  expect(formatMedianCost({ medianCostUsd: 0.25, hasCost: true, costUnknown: 1 })).toBe("$0.25+");
  expect(formatMedianCost({ hasCost: false, costUnknown: 2 })).toBe("Not reported");
  expect(formatMedianCost({ hasCost: false, costUnknown: 0 })).toBe("None yet");
});

test("a merge without a person is one no person reviewed", () => {
  expect(handsFreeMerges({ merged: 4, reviewed: 1 })).toStrictEqual({ merged: 4, auto: 3, rate: 0.75 });
  expect(handsFreeMerges({ merged: 3, reviewed: 0 })).toStrictEqual({ merged: 3, auto: 3, rate: 1 });
  expect(Number.isNaN(handsFreeMerges({ merged: 0, reviewed: 0 }).rate)).toBe(true);
});

test("a model without one of its own is its harness's default", () => {
  expect(modelLabel(c.knownHarnesses, { harness: "claude", model: "claude-opus-5-5" })).toBe("claude-opus-5-5");
  expect(modelLabel(c.knownHarnesses, { harness: "agy", model: "" })).toBe("Antigravity default");
});

test("done rate leaves out jobs still running or waiting at a gate", () => {
  const group = (jobs: NonNullable<Parameters<typeof c.stats>[0]>["jobs"]) => ({ jobs: statsView(c.stats({ jobs })).jobs });
  expect(doneRate(group({ total: 6, active: 2, waiting: 1, done: 2, failed: 1 }))).toBe(2 / 3);
  expect(Number.isNaN(doneRate(group({ total: 2, active: 1, waiting: 1 })))).toBe(true);
});
