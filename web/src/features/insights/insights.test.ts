import { expect, test } from "vitest";
import * as c from "@/testing/fixtures";
import { formatMedianCost, modelLabel } from "./insights";

test("a model without one of its own is its harness's default", () => {
  expect(modelLabel(c.knownHarnesses, { harness: "claude", model: "claude-opus-5-5" })).toBe("claude-opus-5-5");
  expect(modelLabel(c.knownHarnesses, { harness: "agy", model: "" })).toBe("Antigravity default");
});

test("a median cost never presents a harness that reports no cost as $0.00", () => {
  expect(formatMedianCost({ medianCostUsd: 0.25, hasCost: true, costUnknown: 0 })).toBe("$0.25");
  expect(formatMedianCost({ medianCostUsd: 0.25, hasCost: true, costUnknown: 1 })).toBe("$0.25+");
  expect(formatMedianCost({ hasCost: false, costUnknown: 2 })).toBe("Not reported");
  expect(formatMedianCost({ hasCost: false, costUnknown: 0 })).toBe("None yet");
});
