import { expect, test } from "vitest";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { formatCountdown } from "./relative-time";

test("a countdown gives the two largest units left, and says when the time is over", () => {
  const baseNow = Date.parse("2026-11-28T12:00:00Z");
  const at = (time: string) => timestampFromDate(new Date(time));
  expect(formatCountdown(at("2026-11-28T12:00:45Z"), baseNow)).toBe("45s");
  expect(formatCountdown(at("2026-11-28T12:05:30Z"), baseNow)).toBe("5m 30s");
  expect(formatCountdown(at("2026-11-28T14:15:00Z"), baseNow)).toBe("2h 15m");
  expect(formatCountdown(at("2026-11-30T15:00:00Z"), baseNow)).toBe("2d 3h");
  expect(formatCountdown(at("2026-11-28T11:59:59Z"), baseNow)).toBe("Timed out");
  expect(formatCountdown(undefined, baseNow)).toBe("");
});
