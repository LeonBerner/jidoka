import { expect, test } from "vitest";
import React from "react";
import { job } from "@/testing/fixtures";
import { staticHtml } from "@/testing/dom";
import { Source } from "./source-mark";
import { orderSources } from "@/shared/jobs";

test("a job from Forgejo issues shows the Forgejo mark and label", () => {
  const mark = staticHtml(React.createElement(Source, { source: "forgejo" }));
  expect(mark).toMatch(/^<span data-slot="badge" class="[^"]*\bsource" data-source="forgejo"><svg[^>]*class="lucide lucide-anvil[^"]*"[^>]*>.*?<\/svg><span>Forgejo<\/span><\/span>$/);
  expect(orderSources(["forgejo", "api", "github"])).toStrictEqual(["api", "github", "forgejo"]);
});
