import type { Timestamp, Duration } from "@bufbuild/protobuf/wkt";
import { durationMillis, timestampMillis } from "@/shared/timestamp";

export function pollLabel(interval: Duration | undefined): string {
  const seconds = Math.round((durationMillis(interval) ?? 0) / 1000);
  if (!seconds) return "";
  const minutes = Math.floor(seconds / 60);
  const rest = seconds % 60;
  if (!minutes) return `Every ${rest}s`;
  return rest ? `Every ${minutes}m ${rest}s` : `Every ${minutes}m`;
}

const dateFormat = new Intl.DateTimeFormat("en-US", { month: "short", day: "numeric", year: "numeric", timeZone: "UTC" });

export function dayLabel(value: Timestamp | undefined): string {
  const time = timestampMillis(value);
  return Number.isFinite(time) ? dateFormat.format(time) : "";
}
