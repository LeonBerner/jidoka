import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { expect, test } from "vitest";
import { AgentOptionFields } from "./agent-option-fields";
import { noOptions, optionNames } from "@/shared/agent-options";
import { HarnessesProvider, type Harnesses } from "@/shared/harnesses";
import { knownHarnesses } from "@/testing/fixtures";

const fields = (harnesses: Harnesses, harness: string) => renderToStaticMarkup(createElement(HarnessesProvider, { value: harnesses },
  createElement(AgentOptionFields, { id: "job", options: { ...noOptions, harness }, onOptions: () => {}, offered: [], disabled: false })));

test("every option has a field", () => {
  for (const name of optionNames) expect(fields(knownHarnesses, "")).toContain(`id="job-${name}"`);
});

test("a harness without an effort or an advisor says so", () => {
  expect(fields(knownHarnesses, "agy")).toContain("Not available");
  expect(fields(knownHarnesses, "agy")).toContain("Claude Code only");
});

test("no field claims to be unavailable before the harnesses load", () => {
  for (const harness of ["", "claude", "agy"]) {
    expect(fields([], harness)).not.toContain("Not available");
    expect(fields([], harness)).not.toContain("disabled=\"\"");
  }
});
