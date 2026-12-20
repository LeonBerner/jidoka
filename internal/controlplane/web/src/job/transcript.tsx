import React, { useMemo } from "react";
import { Bot, FilePen, FileText, Globe, ListChecks, Repeat2, Search, Terminal, Wrench, type LucideIcon } from "lucide-react";
import { StatusIcon } from "@/components/ui/status-icon";
import { outputLimit, repeatWords } from "../step-log";
import { transcript, type TranscriptEntry } from "../transcript";

// A verb not listed is a tool the agent used by name.
const verbIcons: Record<string, LucideIcon> = {
  Run: Terminal,
  Read: FileText,
  Edit: FilePen,
  Write: FilePen,
  "Search for": Search,
  Find: Search,
  "Search the web for": Globe,
  Fetch: Globe,
  "Start a subagent": Bot,
  "Update the plan": ListChecks,
};

const failureWords = (failure: string) => failure.charAt(0).toUpperCase() + failure.slice(1);

function Call({ entry }: { entry: Extract<TranscriptEntry, { kind: "call" }> }) {
  const Icon = verbIcons[entry.verb] ?? Wrench;
  return <div className="flex min-w-0 flex-col gap-1 rounded-element border border-border-subtle bg-background-surface px-3 py-1 text-sm">
    <p className="flex min-w-0 items-start gap-2 text-text-secondary">
      <span className="flex h-(--text-sm--line-height) shrink-0 items-center"><Icon className="size-(--size-icon-sm)" aria-hidden="true" /></span>
      <span className="shrink-0 font-medium text-text-primary">{entry.verb}</span>
      {entry.target && <span className="min-w-0 font-mono [overflow-wrap:anywhere]">{entry.target}</span>}
    </p>
    {entry.failure && <p data-call-failure className="flex min-w-0 items-start gap-2 text-(--status-stopped-fg)">
      <span className="flex h-(--text-sm--line-height) shrink-0 items-center"><StatusIcon state="stopped" className="size-(--size-icon-sm)" /></span>
      <span className="min-w-0 [overflow-wrap:anywhere]">{failureWords(entry.failure)}</span>
    </p>}
  </div>;
}

// A repeat may be a loop, so it takes the attention colour. But it is no failure
// of the step: the agent may still get on.
function RepeatNote({ entry }: { entry: Extract<TranscriptEntry, { kind: "repeat" }> }) {
  return <p data-call-repeat className="flex min-w-0 items-start gap-2 px-3 text-sm text-(--status-attention-fg)">
    <span className="flex h-(--text-sm--line-height) shrink-0 items-center"><Repeat2 className="size-(--size-icon-sm)" aria-hidden="true" /></span>
    <span className="min-w-0 [overflow-wrap:anywhere]">{repeatWords(entry)}</span>
  </p>;
}

function Entry({ entry }: { entry: TranscriptEntry }) {
  switch (entry.kind) {
    case "call": return <Call entry={entry} />;
    case "repeat": return <RepeatNote entry={entry} />;
    case "message": return <p className="text-base text-pretty break-words whitespace-pre-wrap text-text-primary">{entry.text}</p>;
    case "text": return <p className="font-mono text-sm break-words whitespace-pre-wrap text-text-secondary">{entry.text}</p>;
    default: return <p className="text-sm text-text-secondary tabular-nums">{entry.text}</p>;
  }
}

export function Transcript({ output, trimmed, label }: { output: string; trimmed: boolean; label: string }) {
  const entries = useMemo(() => transcript(output), [output]);
  return <div className="flex min-w-0 max-w-(--size-prose) flex-col gap-2">
    {trimmed && <p data-log-trimmed className="text-xs text-text-tertiary">Showing the last {Math.round(outputLimit / 1024)} kB of output</p>}
    <ol data-transcript aria-label={label} className="flex min-w-0 flex-col gap-2">
      {entries.map((entry, index) => <li key={index} data-entry={entry.kind} className="min-w-0">
        <Entry entry={entry} />
      </li>)}
    </ol>
  </div>;
}
