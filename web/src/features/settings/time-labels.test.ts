import { expect, test } from "vitest";
import { durationFromMs } from "@bufbuild/protobuf/wkt";
import { at } from "@/testing/fixtures";
import { dayLabel, pollLabel } from "./time-labels";

const seconds = (count: number) => durationFromMs(count * 1000);

test("the poll interval reads in minutes and seconds", () => {
  expect(pollLabel(seconds(60))).toBe("Every 1m");
  expect(pollLabel(seconds(90))).toBe("Every 1m 30s");
  expect(pollLabel(seconds(15))).toBe("Every 15s");
  expect(pollLabel(seconds(0))).toBe("");
  expect(pollLabel(undefined)).toBe("");
});

test("a day reads as its date, and a missing one as nothing", () => {
  expect(dayLabel(at("2026-11-20T12:00:00Z"))).toBe("Nov 20, 2026");
  expect(dayLabel(undefined)).toBe("");
});
