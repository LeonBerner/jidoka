import { expect, test } from "vitest";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { clockTime, waitLine, waitRows } from "./job/wait";
import { Isolation, knownHarnesses, queueWait } from "./test-fixtures";

// Local times, so the clock reads the same in any timezone.
const now = new Date(2026, 11, 12, 13, 40).getTime();
const at = (hour: number, minute: number, day = 12) => timestampFromDate(new Date(2026, 11, day, hour, minute));

test("each reason a job waits says what holds it back, what fixes it, and whether a person has to", () => {
  const rows = (...reasons: Parameters<typeof queueWait>) => waitRows(queueWait(...reasons), knownHarnesses, now).map(({ kind, says, fix, act }) => [kind, says, fix, act]);
  expect(rows({ case: "noRunnerOnline", value: {} })).toStrictEqual([["noRunnerOnline", "No runner is online", "Start a runner, or check that yours can reach the control plane", true]]);
  expect(rows({ case: "runnerLacks", value: { labels: ["gpu"] } })).toStrictEqual([["runnerLacks", "No online runner has label gpu", "Add it to a runner in runner.yaml and restart the runner", true]]);
  expect(rows({ case: "runnerLacks", value: { harnesses: ["codex", "agy"] } })).toStrictEqual([["runnerLacks", "No online runner has Codex and Antigravity", "Install them on a runner and restart the runner", true]]);
  expect(rows({ case: "runnerLacks", value: { isolation: Isolation.GVISOR } })).toStrictEqual([["runnerLacks", "No online runner gives at least gVisor isolation", "Connect a runner that gives it, or lower the pipeline’s isolation", true]]);
  expect(rows({ case: "runnerLacks", value: { harnesses: ["codex"], labels: ["arm64", "macos"] } })).toStrictEqual([["runnerLacks", "No online runner has Codex and labels arm64 and macos", "Configure a runner with them and restart the runner", true]]);
  expect(rows(
    { case: "projectCap", value: { repository: "acme/web", cap: 3, held: 3 } },
    { case: "runnersBusy", value: { runners: ["mac-1", "mac-2"] } },
  ), "a cap comes before busy runners, as the control plane orders them").toStrictEqual([
    ["projectCap", "acme/web is at its project cap: its jobs hold 3 of 3 places", "It starts when one of the project’s jobs stops", false],
    ["runnersBusy", "Every runner that could take it is busy: mac-1 and mac-2", "It starts when one of them finishes a run", false],
  ]);
  expect(rows({ case: "retryBackoff", value: { retryAt: at(14, 5) } })).toStrictEqual([["retryBackoff", "It retries at 14:05, once its backoff has passed", "", false]]);
  expect(rows({ case: "candidateUnread", value: {} })).toStrictEqual([["candidateUnread", "Jidoka could not read this eval’s candidate factory yet", "It reads it again when a runner asks for work", false]]);
  expect(rows({ case: "usageLimit", value: { harness: "Claude Code", retryAt: at(15, 46) } })).toStrictEqual([["usageLimit", "Waits for Claude Code’s usage limit to reset at 15:46", "It resumes at the step that hit it, holding no runner meanwhile", false]]);
  expect(rows(), "nothing holds the job back").toStrictEqual([]);
  expect(waitRows(undefined, knownHarnesses)).toStrictEqual([]);
});

test("one line sums up why a job waits, from its first reason", () => {
  const line = (...reasons: Parameters<typeof queueWait>) => waitLine(queueWait(...reasons), knownHarnesses, now);
  expect(line()).toBe("Waiting for a runner");
  expect(waitLine(undefined, knownHarnesses), "before the job is read").toBe("Waiting for a runner");
  expect(line({ case: "noRunnerOnline", value: {} })).toBe("Waiting for a runner to come online");
  expect(line({ case: "runnerLacks", value: { harnesses: ["codex"], isolation: Isolation.MICROVM } })).toBe("Waiting for a runner with Codex and at least microVM isolation");
  expect(line({ case: "runnerLacks", value: { labels: ["gpu"] } }, { case: "projectCap", value: { repository: "acme/web", cap: 1, held: 1 } })).toBe("Waiting for a runner with label gpu");
  expect(line({ case: "projectCap", value: { repository: "acme/web", cap: 1, held: 1 } }, { case: "runnersBusy", value: { runners: ["mac-1"] } })).toBe("Waiting for a place: acme/web runs at most 1 job at once");
  expect(line({ case: "runnersBusy", value: { runners: ["mac-1"] } })).toBe("Waiting for a free runner");
  expect(line({ case: "retryBackoff", value: { retryAt: at(14, 5) } })).toBe("Waiting to retry at 14:05");
  expect(line({ case: "candidateUnread", value: {} })).toBe("Waiting for its candidate factory");
  expect(line({ case: "usageLimit", value: { harness: "Codex", retryAt: at(15, 46) } })).toBe("Waiting for Codex’s usage limit to reset at 15:46");
  expect(line({ case: "usageLimit", value: { harness: "", retryAt: at(9, 1, 13) } })).toMatch(/^Waiting for a usage limit to reset at (Dec 13|13 Dec), 09:01$/);
});

test("a time of day names its day when it is not today", () => {
  expect(clockTime(at(9, 7), now)).toBe("09:07");
  expect(clockTime(at(0, 30, 13), now)).toMatch(/^Dec 13, 00:30$|^13 Dec, 00:30$/);
  expect(clockTime(undefined, now)).toBe("");
});
