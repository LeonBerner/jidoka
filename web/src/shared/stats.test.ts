import { expect, test } from "vitest";
import { formatMillis, formatPercent, formatSpend, formatTokens, formatUSD } from "./stats";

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
});
