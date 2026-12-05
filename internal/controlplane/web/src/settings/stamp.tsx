import type { ReactNode } from "react";
import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { timestampDate } from "@bufbuild/protobuf/wkt";
import { timestampISO } from "@/lib/timestamp";

// Stamp is a moment a table shows in words, such as "3m ago" or "Nov 20, 2026".
// Its element carries the exact time, and hovering it shows the time in UTC.
export function Stamp({ at, children }: { at: Timestamp | undefined; children: ReactNode }) {
  return <time dateTime={timestampISO(at)} title={at ? timestampDate(at).toUTCString() : undefined}>{children}</time>;
}
