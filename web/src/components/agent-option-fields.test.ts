import { clone } from "@bufbuild/protobuf";
import { createElement, useEffect } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { expect, test } from "vitest";
import { HarnessSchema } from "@/gen/jidoka/v1/runners_pb";
import { AdvisorInput, EffortSelect } from "./agent-option-fields";
import { HarnessesProvider, useLoadedHarnesses, type Harnesses } from "@/shared/harnesses";
import { render } from "@/testing/dom";
import { knownHarnesses } from "@/testing/fixtures";

const fields = (harnesses: Harnesses, harness: string) => renderToStaticMarkup(createElement(HarnessesProvider, { value: harnesses },
  createElement(EffortSelect, { harness, value: "", onValue: () => {} }),
  createElement(AdvisorInput, { harness, value: "", onValue: () => {} })));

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
