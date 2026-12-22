import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { followSystemTheme } from "./theme.js";

const tokens = readFileSync(new URL("../docs/design-system/tokens.css", import.meta.url), "utf8");

test("every dark token applies when the system is dark, and no value changes", () => {
  const css = followSystemTheme(tokens);
  const [, dark] = tokens.match(/\[data-theme="dark"\] \{([^}]*)\}/);
  assert.match(dark, /--color-text-primary/);
  assert.ok(css.includes(`@media (prefers-color-scheme: dark) {\n:root {${dark}}\n}`));
  assert.doesNotMatch(css, /\[data-theme="dark"\]\s*\{/);
  assert.equal(css.replace(`@media (prefers-color-scheme: dark) {\n:root {${dark}}\n}`, `[data-theme="dark"] {${dark}}`), tokens);
});

test("tokens with no dark block fail", () => {
  assert.throws(() => followSystemTheme(":root { --color-text-primary: black; }"), /has 0 blocks/);
});
