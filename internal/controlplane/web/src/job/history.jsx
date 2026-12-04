import React from "react";
import { Panel } from "@/components/ui/panel";
import { relativeTime } from "../display.jsx";

// History is what was said about the job after it was asked: replies,
// decisions and what Jidoka reported, oldest first.
export function History({ entries }) {
  const shown = entries.filter(entry => entry.kind !== "request");
  if (!shown.length) return null;
  return <Panel data-job-history title="History">
    <ol className="m-0 list-none p-0">
      {shown.map(entry => <li key={entry.id} className="flex flex-col gap-1 border-b border-border-subtle px-4 py-3 last:border-b-0">
        <p className="flex items-baseline gap-2 text-sm">
          <span className="font-medium text-text-primary">{entry.author}</span>
          <time dateTime={entry.created_at} title={entry.created_at} className="text-xs text-text-tertiary">{relativeTime(entry.created_at)}</time>
        </p>
        <p className="max-w-(--size-prose) text-base text-pretty break-words whitespace-pre-wrap text-text-secondary">{entry.body}</p>
      </li>)}
    </ol>
  </Panel>;
}
