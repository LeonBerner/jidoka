import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";

const shape = (path) => readFileSync(new URL(path, import.meta.url), "utf8").match(/<mask .*?<\/mask>/s)[0].replace(/ id="[^"]*"/, "");

test("the favicon has the same Kit as the pages", () => {
  assert.equal(shape("../../public/favicon.svg"), shape("kit.svg"));
});
