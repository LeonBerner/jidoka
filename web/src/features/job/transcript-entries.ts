import type { Harnesses } from "@/shared/harnesses";
import { growsRepeat, parseRepeat } from "@/shared/step-log";

export type TranscriptEntry =
  | { kind: "start"; text: string }
  | { kind: "message"; text: string }
  | { kind: "call"; verb: string; target: string; failure: string }
  | { kind: "repeat"; tool: string; count: number; failed: boolean }
  | { kind: "summary"; text: string }
  | { kind: "text"; text: string };

export const actionPrefix = "▸ ";

// startLine matches how each formatter in internal/harness says that its
// harness started, such as "Claude Code started with claude-opus-4-5".
const startLine = /^(.+) started(?: with \S+)?$/;

const acpTitle = /^[A-Za-z0-9][\w.-]* \(ACP\)$/;

function isStart(line: string, harnesses: Harnesses): boolean {
  const title = startLine.exec(line)?.[1];
  return title !== undefined && (acpTitle.test(title) || harnesses.some(harness => harness.title === title));
}

// summaryLine matches how each formatter ends an agent, such as "Finished
// after 12 turns in 3m4s, $0.42" or "Stopped (max_turns) after …".
const summaryLine = /^(?:Finished (?:after \d+ turns?\b|in \d|turn \d+$)|Stopped(?: \(|: ))/;

const failureLine = /^\s+(failed\b.*)$/;

const phrases = ["Search the web for", "Search for", "Start a background subagent:", "Start a subagent:", "Update the plan"];

function call(action: string): TranscriptEntry {
  const phrase = phrases.find(each => action === each || action.startsWith(`${each} `));
  const verb = phrase ?? action.split(" ", 1)[0];
  return { kind: "call", verb: verb.replace(/:$/, ""), target: action.slice(verb.length).trim(), failure: "" };
}

export function transcript(output: string, harnesses: Harnesses): TranscriptEntry[] {
  const entries: TranscriptEntry[] = [];
  for (const line of output.split("\n")) {
    const last = entries.at(-1);
    const repeat = parseRepeat(line);
    if (repeat) {
      const grown = entries.findLast(entry => entry.kind === "repeat" && growsRepeat(entry, repeat));
      if (grown?.kind === "repeat") grown.count = repeat.count;
      else entries.push({ kind: "repeat", ...repeat });
    } else if (line.startsWith(actionPrefix)) {
      entries.push(call(line.slice(actionPrefix.length).trim()));
    } else if (/^\s+\S/.test(line) && last?.kind !== "message") {
      const failed = failureLine.exec(line)?.[1];
      if (failed && last?.kind === "call" && !last.failure) last.failure = failed.replace(/:\s*$/, "");
      else entries.push({ kind: "text", text: line.trim() });
    } else if (isStart(line, harnesses)) {
      entries.push({ kind: "start", text: line });
    } else if (summaryLine.test(line)) {
      entries.push({ kind: "summary", text: line });
    } else if (last?.kind === "message") {
      last.text += `\n${line}`;
    } else if (line.trim()) {
      entries.push({ kind: "message", text: line });
    }
  }
  return entries.map(entry => entry.kind === "message" ? { ...entry, text: entry.text.trimEnd() } : entry);
}

export function latestAction(output = ""): string {
  const lines = output.split("\n");
  for (let index = lines.length - 1; index >= 0; index -= 1) {
    if (lines[index].startsWith(actionPrefix)) return lines[index].slice(actionPrefix.length).trim();
  }
  return "";
}
