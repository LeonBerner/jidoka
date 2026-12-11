import React from "react";
import { HistoryKind, type HistoryEntry } from "@/gen/jidoka/v1/jobs_pb";
import { timestampISO } from "@/lib/timestamp";
import { relativeTime } from "../display";
import { Section } from "./section";

// History is what was said about the job after it was asked: replies,
// decisions and what Jidoka reported, oldest first.
export function History({ entries }: { entries: HistoryEntry[] }) {
  const shown = entries.filter(entry => entry.kind !== HistoryKind.REQUEST);
  if (!shown.length) return null;
  return <Section data-job-history title="History">
    <ol className="m-0 list-none p-0">
      {shown.map(entry => <li key={String(entry.id)} className="flex flex-col gap-1 border-b border-border-subtle py-3 first:pt-0 last:border-b-0">
        <p className="flex items-baseline gap-2 text-sm">
          <span className="font-medium text-text-primary">{entry.author}</span>
          <time dateTime={timestampISO(entry.createdAt)} title={timestampISO(entry.createdAt)} className="text-xs text-text-tertiary">{relativeTime(entry.createdAt)}</time>
        </p>
        <p className="max-w-(--size-prose) text-base text-pretty break-words whitespace-pre-wrap text-text-secondary">{entry.body}</p>
      </li>)}
    </ol>
  </Section>;
}
