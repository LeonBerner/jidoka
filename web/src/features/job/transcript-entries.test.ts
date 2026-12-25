import { expect, test } from "vitest";
import { transcript as read, latestAction } from "./transcript-entries";
import { knownHarnesses } from "@/testing/fixtures";

const transcript = (output: string) => read(output, knownHarnesses);

const lines = (...each: string[]) => each.join("\n") + "\n";

test("a Claude Code log reads as its start, the agent's messages, each call and the summary", () => {
  const log = lines(
    "Claude Code started with claude-opus-4-5",
    "I'll add cursor pagination to the invoices handler.",
    "▸ Read internal/invoices/handler.go",
    "▸ Search for ListInvoices(",
    "▸ Edit internal/invoices/store.go",
    "The store now takes a cursor.",
    "",
    "Next I'll pin the page boundaries in tests.",
    "▸ Run go test ./internal/invoices/...",
    "Finished after 12 turns in 3m4s, $0.42",
  );
  expect(transcript(log)).toStrictEqual([
    { kind: "start", text: "Claude Code started with claude-opus-4-5" },
    { kind: "message", text: "I'll add cursor pagination to the invoices handler." },
    { kind: "call", verb: "Read", target: "internal/invoices/handler.go", failure: "" },
    { kind: "call", verb: "Search for", target: "ListInvoices(", failure: "" },
    { kind: "call", verb: "Edit", target: "internal/invoices/store.go", failure: "" },
    { kind: "message", text: "The store now takes a cursor.\n\nNext I'll pin the page boundaries in tests." },
    { kind: "call", verb: "Run", target: "go test ./internal/invoices/...", failure: "" },
    { kind: "summary", text: "Finished after 12 turns in 3m4s, $0.42" },
  ]);
});

test("a failed line is the result of the call before it", () => {
  expect(transcript(lines("▸ Run go test ./...", "  failed: --- FAIL: TestPool", "▸ Run false", "  failed with status 1", "▸ Read missing.go", "  failed: "))).toStrictEqual([
    { kind: "call", verb: "Run", target: "go test ./...", failure: "failed: --- FAIL: TestPool" },
    { kind: "call", verb: "Run", target: "false", failure: "failed with status 1" },
    { kind: "call", verb: "Read", target: "missing.go", failure: "failed" },
  ]);
});

test("an action reads as its verb and what it acted on, with the verbs of more than one word kept whole", () => {
  const calls = transcript(lines(
    "▸ Search the web for connect-query streaming",
    "▸ Start a subagent: find the flaky test",
    "▸ Start a background subagent: implement the retry",
    "▸ Update the plan",
    "▸ Use mcp__linear__get_issue",
    "▸ Fetch https://example.test/spec",
    "▸ Searching",
  ));
  expect(calls.map(entry => entry.kind === "call" ? [entry.verb, entry.target] : entry)).toStrictEqual([
    ["Search the web for", "connect-query streaming"],
    ["Start a subagent", "find the flaky test"],
    ["Start a background subagent", "implement the retry"],
    ["Update the plan", ""],
    ["Use", "mcp__linear__get_issue"],
    ["Fetch", "https://example.test/spec"],
    ["Searching", ""],
  ]);
});

test("each harness's start and summary lines are recognised, and the agent's own words are not", () => {
  const kinds = (log: string) => transcript(log).map(entry => [entry.kind, "text" in entry ? entry.text : ""]);
  expect(kinds(lines("Codex started", "Done.", "Finished turn 1", "Stopped: stream disconnected"))).toStrictEqual([
    ["start", "Codex started"], ["message", "Done."], ["summary", "Finished turn 1"], ["summary", "Stopped: stream disconnected"],
  ]);
  expect(kinds(lines("Pi started", "Finished after 3 turns"))).toStrictEqual([["start", "Pi started"], ["summary", "Finished after 3 turns"]]);
  expect(kinds(lines("Antigravity started with gemini-3-pro", "Finished after 1 turn"))).toStrictEqual([["start", "Antigravity started with gemini-3-pro"], ["summary", "Finished after 1 turn"]]);
  expect(kinds(lines("Finished in 45s, $0.10", "Stopped (max_turns) after 30 turns in 9m0s"))).toStrictEqual([["summary", "Finished in 45s, $0.10"], ["summary", "Stopped (max_turns) after 30 turns in 9m0s"]]);
  expect(kinds(lines("The build started with errors", "Finished the refactor first.", "Stopped here because the tests pass."))).toStrictEqual([
    ["message", "The build started with errors\nFinished the refactor first.\nStopped here because the tests pass."],
  ]);
});

test("an acp agent's log starts with its program and ends saying when its cost is unknown", () => {
  const kinds = (log: string) => transcript(log).map(entry => [entry.kind, "text" in entry ? entry.text : ""]);
  expect(kinds(lines("opencode (ACP) started with anthropic/claude-sonnet-4-5", "Reviewed it.", "Finished in 45s, cost unknown"))).toStrictEqual([
    ["start", "opencode (ACP) started with anthropic/claude-sonnet-4-5"], ["message", "Reviewed it."], ["summary", "Finished in 45s, cost unknown"],
  ]);
  expect(kinds(lines("cursor-agent (ACP) started", "Stopped (cancelled) after 3s, cost unknown"))).toStrictEqual([
    ["start", "cursor-agent (ACP) started"], ["summary", "Stopped (cancelled) after 3s, cost unknown"],
  ]);
  expect(kinds(lines("My notes (ACP) started"))).toStrictEqual([["message", "My notes (ACP) started"]]);
});

test("a line the transcript cannot place keeps its words as text", () => {
  expect(transcript(lines("▸ Run go vet ./...", "  failed: vet: 1 issue", "  failed: a second result", "  cancelled: Run", "warning: a line on stderr"))).toStrictEqual([
    { kind: "call", verb: "Run", target: "go vet ./...", failure: "failed: vet: 1 issue" },
    { kind: "text", text: "failed: a second result" },
    { kind: "text", text: "cancelled: Run" },
    { kind: "message", text: "warning: a line on stderr" },
  ]);
  expect(transcript(lines("  failed: nothing ran before this")), "a failed line with no call before it").toStrictEqual([
    { kind: "text", text: "failed: nothing ran before this" },
  ]);
  expect(transcript(lines("Here is the fix:", "  if err != nil {", "    return err", "  }")), "an indented line goes on with a message").toStrictEqual([
    { kind: "message", text: "Here is the fix:\n  if err != nil {\n    return err\n  }" },
  ]);
});

test("a log with nothing in it has no transcript, and one cut at its start begins mid-message", () => {
  expect(transcript("")).toStrictEqual([]);
  expect(transcript("\n\n")).toStrictEqual([]);
  expect(transcript("ing the handler.\n▸ Edit a.go")).toStrictEqual([
    { kind: "message", text: "ing the handler." },
    { kind: "call", verb: "Edit", target: "a.go", failure: "" },
  ]);
});

test("a repeat stands where it was found, and its count grows in place", () => {
  expect(transcript(lines(
    "▸ Run npm test", "  failed: FAIL", "  same failure 3 times: Bash",
    "I'll try once more.",
    "▸ Run npm test", "  failed: FAIL", "  same failure 4 times: Bash",
  ))).toStrictEqual([
    { kind: "call", verb: "Run", target: "npm test", failure: "failed: FAIL" },
    { kind: "repeat", tool: "Bash", count: 4, failed: true },
    { kind: "message", text: "I'll try once more." },
    { kind: "call", verb: "Run", target: "npm test", failure: "failed: FAIL" },
  ]);
  expect(transcript(lines("▸ Read a.go", "  same result 10 times: Read"))).toStrictEqual([
    { kind: "call", verb: "Read", target: "a.go", failure: "" },
    { kind: "repeat", tool: "Read", count: 10, failed: false },
  ]);
});

test("the latest action is the last line agent-log marked as one", () => {
  expect(latestAction("Claude Code started\n▸ Read go.mod\nThinking it over\n▸ Run go test ./...\nok\n")).toBe("Run go test ./...");
  expect(latestAction("plain output\n")).toBe("");
  expect(latestAction()).toBe("");
});
