import { timestampDate, timestampMs, type Timestamp } from "@bufbuild/protobuf/wkt";

// timestampMillis is a protobuf Timestamp as milliseconds since the epoch, or
// NaN when the API left it unset.
export function timestampMillis(at: Timestamp | undefined): number {
  return at ? timestampMs(at) : Number.NaN;
}

// timestampISO is a protobuf Timestamp as an ISO 8601 string, for a time
// element's dateTime, or undefined when the API left it unset.
export function timestampISO(at: Timestamp | undefined): string | undefined {
  return at ? timestampDate(at).toISOString() : undefined;
}
