import { expect, test } from "vitest";
import { knownHarnesses } from "@/testing/fixtures";
import { automationExample } from "./automation-example";

test("the example of an automation file names the harnesses", () => {
  expect(automationExample(knownHarnesses)).toMatch(/schedule:.*\ntimezone:.*\nrepo:.*\npipeline:/);
  expect(automationExample(knownHarnesses)).toMatch(/^harness: .*# optional; agy, claude, codex or pi$/m);
  expect(automationExample([]), "before the harnesses load").toMatch(/^harness: .*# optional$/m);
});
