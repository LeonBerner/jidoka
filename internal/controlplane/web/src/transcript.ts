import { actionPrefix, growsRepeat, parseRepeat } from "./step-log";

// TranscriptEntry is one thing an agent step's log says happened. Every
// harness's formatter (internal/harness) writes the same kinds of line:
//   - the start of the harness
//   - the agent's words
//   - each tool call as an action line
//   - a call that failed, on an indented line under it
//   - a summary when the agent ends
//
// A call that the agent made again and again with the same result is a repeat.
// It shows where it was first found, and its count grows in place. A line that
// the transcript cannot place keeps its words as text.
export type TranscriptEntry =
  | { kind: "start"; text: string }
  | { kind: "message"; text: string }
  | { kind: "call"; verb: string; target: string; failure: string }
  | { kind: "repeat"; tool: string; count: number; failed: boolean }
  | { kind: "summary"; text: string }
  | { kind: "text"; text: string };

// startLine is how a formatter says its harness started: "Codex started", or
// "Claude Code started with claude-opus-4-5" when it knows the model. An acp
// agent starts as its program: "opencode (ACP) started".
const startLine = /^(?:Claude Code|Codex|Pi|Antigravity|[A-Za-z0-9][\w.-]* \(ACP\)) started(?: with \S+)?$/;

// summaryLine matches how each formatter ends an agent. A finished agent ends
// with "Finished after 12 turns in 3m4s, $0.42", "Finished in 45s, cost unknown"
// or Codex's "Finished turn 2". An agent that did not finish ends with
// "Stopped (max_turns) after …" or "Stopped: …".
const summaryLine = /^(?:Finished (?:after \d+ turns?\b|in \d|turn \d+$)|Stopped(?: \(|: ))/;

// failureLine is a tool call that failed: "  failed: <why>" or "  failed with
// status 2", indented under the call.
const failureLine = /^\s+(failed\b.*)$/;

// phrases are the verbs of more than one word that formatters start an action
// with. Any other action's verb is its first word.
const phrases = ["Search the web for", "Search for", "Start a background subagent:", "Start a subagent:", "Update the plan"];

function call(action: string): TranscriptEntry {
  const phrase = phrases.find(each => action === each || action.startsWith(`${each} `));
  const verb = phrase ?? action.split(" ", 1)[0];
  return { kind: "call", verb: verb.replace(/:$/, ""), target: action.slice(verb.length).trim(), failure: "" };
}

// transcript reads an agent step's log as what the agent did, in order. The
// agent's lines in a row are one message, indented ones included. A failed
// line belongs to the call just before it, and any other indented line that
// does not go on with a message is text.
export function transcript(output: string): TranscriptEntry[] {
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
    } else if (startLine.test(line)) {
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
