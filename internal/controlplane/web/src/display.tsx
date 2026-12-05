import { useEffect, useState } from "react";
import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { timestampMillis } from "@/lib/timestamp";

// useNow is the time, updated every second while active, so an elapsed time
// counts up on screen.
export function useNow(active: boolean): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!active) return undefined;
    setNow(Date.now());
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [active]);
  return now;
}

// relativeTime is how long ago a time was: an API timestamp, a Date or an
// RFC 3339 string. A time that is missing or unreadable reads "Never".
export function relativeTime(value: Timestamp | Date | string | undefined, now = Date.now()): string {
  const time = value === undefined ? Number.NaN
    : typeof value === "string" ? Date.parse(value)
      : value instanceof Date ? value.getTime()
        : timestampMillis(value);
  if (!Number.isFinite(time)) return "Never";
  const seconds = Math.max(0, Math.floor((now - time) / 1000));
  if (seconds < 10) return "just now";
  if (seconds < 60) return `${seconds}s ago`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes}m ago`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours}h ago`;
  return `${Math.floor(hours / 24)}d ago`;
}
