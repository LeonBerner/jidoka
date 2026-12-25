import { clone } from "@bufbuild/protobuf";
import { createElement, useEffect } from "react";
import { expect, test } from "vitest";
import { HarnessSchema } from "@/gen/jidoka/v1/runners_pb";
import { effortLevels, harnessLabel, harnessList, harnessOptions, modelPlaceholder, takesAdvisor, useLoadedHarnesses, type Harnesses } from "./harnesses";
import { render } from "@/testing/dom";
import { knownHarnesses } from "@/testing/fixtures";

test("a harness goes by its title, an acp agent by its program, and an unknown one by its name", () => {
  expect(harnessLabel(knownHarnesses, "claude")).toBe("Claude Code");
  expect(harnessLabel(knownHarnesses, "acp:opencode")).toBe("opencode (ACP)");
  expect(harnessLabel(knownHarnesses, "mystery")).toBe("mystery");
  expect(harnessLabel([], "claude"), "before the harnesses load").toBe("claude");
});

test("several harnesses read as a list", () => {
  expect(harnessList(knownHarnesses, [])).toBe("");
  expect(harnessList(knownHarnesses, ["codex"])).toBe("Codex");
  expect(harnessList(knownHarnesses, ["agy", "claude", "codex"])).toBe("Antigravity, Claude Code and Codex");
});

test("a form offers each harness, and says which no online runner has", () => {
  expect(harnessOptions(knownHarnesses).map(option => option.label)).toStrictEqual(["Antigravity", "Claude Code", "Codex", "Pi"]);
  expect(harnessOptions(knownHarnesses, "", new Set(["claude"])).map(option => option.label)).toStrictEqual(["Antigravity (no online runner)", "Claude Code", "Codex (no online runner)", "Pi (no online runner)"]);
  expect(harnessOptions(knownHarnesses, "codex").map(option => option.name)).toStrictEqual(["agy", "claude", "codex", "pi"]);
  expect(harnessOptions([], "codex"), "the chosen one stays when the list did not load").toStrictEqual([{ name: "codex", label: "codex" }]);
});

test("the model field gives examples for the chosen harness", () => {
  expect(modelPlaceholder(knownHarnesses)).toBe("Pipeline / harness default");
  expect(modelPlaceholder(knownHarnesses, "claude")).toBe("Harness default (e.g. sonnet, opus, haiku)");
});

test("each harness offers the efforts it takes, and only Claude Code an advisor", () => {
  expect(effortLevels(knownHarnesses, "claude")).toStrictEqual(["low", "medium", "high", "xhigh", "max"]);
  expect(effortLevels(knownHarnesses), "the pipeline's harness is not known, so only what every harness takes").toStrictEqual(["low", "medium", "high", "xhigh", "max"]);
  expect(effortLevels(knownHarnesses, "codex")).toContain("ultra");
  expect(effortLevels(knownHarnesses, "pi")).toContain("off");
  expect(effortLevels(knownHarnesses, "agy")).toStrictEqual([]);
  expect(["", "agy", "claude", "codex", "pi"].filter(name => takesAdvisor(knownHarnesses, name))).toStrictEqual(["", "claude"]);
});

test("a poll with the same harnesses keeps the array that readers have", async () => {
  const seen = new Set<Harnesses>();
  function Reader({ loaded }: { loaded: Harnesses }) {
    const harnesses = useLoadedHarnesses(loaded);
    useEffect(() => { seen.add(harnesses); }, [harnesses]);
    return null;
  }
  const poll = () => knownHarnesses.map(harness => clone(HarnessSchema, harness));
  await render(createElement(Reader, { loaded: poll() }));
  await render(createElement(Reader, { loaded: poll() }));
  expect(seen.size).toBe(1);
  await render(createElement(Reader, { loaded: poll().slice(1) }));
  expect(seen.size).toBe(2);
});
