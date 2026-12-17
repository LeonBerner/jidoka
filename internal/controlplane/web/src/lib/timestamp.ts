import { timestampDate, timestampMs, type Duration, type Timestamp } from "@bufbuild/protobuf/wkt";

// NaN when the API left it unset.
export function timestampMillis(at: Timestamp | undefined): number {
  return at ? timestampMs(at) : Number.NaN;
}

// For a time element's dateTime.
export function timestampISO(at: Timestamp | undefined): string | undefined {
  return at ? timestampDate(at).toISOString() : undefined;
}

export function durationMillis(duration: Duration | undefined): number | undefined {
  return duration ? Number(duration.seconds) * 1000 + duration.nanos / 1e6 : undefined;
}
