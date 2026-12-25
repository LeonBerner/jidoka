import { expect, test } from "vitest";
import { isolationName, labelList, runnerNeeds } from "./runner-needs";
import { Isolation, knownHarnesses } from "@/testing/fixtures";

test("a queued job says which harnesses and labels it waits for", () => {
  expect(labelList([])).toBe("");
  expect(labelList(["macos"])).toBe("label macos");
  expect(labelList(["arm64", "gpu", "macos"])).toBe("labels arm64, gpu and macos");
  expect(runnerNeeds(knownHarnesses)).toBe("");
  expect(runnerNeeds(knownHarnesses, ["codex"])).toBe("Codex");
  expect(runnerNeeds(knownHarnesses, [], ["macos"])).toBe("label macos");
  expect(runnerNeeds(knownHarnesses, ["codex"], ["arm64", "macos"])).toBe("Codex and labels arm64 and macos");
});

test("a queued job says which isolation it waits for, and a runner which it gives", () => {
  expect(runnerNeeds(knownHarnesses, [], [], Isolation.GVISOR)).toBe("at least gVisor isolation");
  expect(runnerNeeds(knownHarnesses, ["codex"], ["gpu"], Isolation.MICROVM)).toBe("Codex and label gpu and at least microVM isolation");
  expect(runnerNeeds(knownHarnesses, [], [], Isolation.NONE), "every runner gives none").toBe("");
  expect(runnerNeeds(knownHarnesses, [], [], Isolation.UNSPECIFIED)).toBe("");
  expect([Isolation.NONE, Isolation.PROCESS, Isolation.CONTAINER, Isolation.GVISOR, Isolation.MICROVM].map(level => isolationName(level))).toStrictEqual([
    "none", "process", "container", "gvisor", "microvm",
  ]);
  expect(isolationName(Isolation.UNSPECIFIED)).toBe("");
});
