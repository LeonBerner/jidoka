import { useEffect, useState } from "react";
import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { timestampMillis } from "./timestamp";
import { formatDuration } from "./jobs";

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

// A string is RFC 3339.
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

export function formatCountdown(timeoutAt: Timestamp | undefined, now = Date.now()): string {
  const time = timestampMillis(timeoutAt);
  if (!Number.isFinite(time)) return "";
  const remaining = time - now;
  if (remaining <= 0) return "Timed out";
  const seconds = Math.ceil(remaining / 1000);
  if (seconds < 60) return `${seconds}s`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes}m ${seconds % 60}s`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours}h ${minutes % 60}m`;
  const days = Math.floor(hours / 24);
  const remHours = hours % 24;
  return remHours ? `${days}d ${remHours}h` : `${days}d`;
}

export function elapsed(since: Timestamp | undefined, now = Date.now()) {
  return formatDuration(Math.max(0, now - timestampMillis(since)));
}
