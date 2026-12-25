import { expect, test } from "vitest";
import { changedOptions, fileKey, noOptions, optionNames, readOptions, withHarness } from "./agent-options";

const options = { harness: "claude", model: "opus", effort: "high", advisor: "fable" };

test("the options hold every name, without the spaces around a value", () => {
  expect(readOptions({ model: " opus " })).toStrictEqual({ ...noOptions, model: "opus" });
  expect(readOptions({ ...options, name: "implement" } as typeof options)).toStrictEqual(options);
  expect(noOptions).toStrictEqual({ harness: "", model: "", effort: "", advisor: "" });
  expect(changedOptions(noOptions, options)).toStrictEqual([...optionNames]);
});

test("another harness clears the other options, and the same one keeps them", () => {
  expect(withHarness(options, "codex")).toStrictEqual({ ...noOptions, harness: "codex" });
  expect(withHarness(options, "claude")).toBe(options);
});

test("a factory file spells an option in snake case", () => {
  expect(["effort", "fallbackModel"].map(fileKey)).toStrictEqual(["effort", "fallback_model"]);
});
