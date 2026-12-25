import type { ReactNode } from "react";
import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { timestampDate } from "@bufbuild/protobuf/wkt";
import { timestampISO } from "@/shared/timestamp";

export function Stamp({ at, children }: { at: Timestamp | undefined; children: ReactNode }) {
  return <time dateTime={timestampISO(at)} title={at ? timestampDate(at).toUTCString() : undefined}>{children}</time>;
}
