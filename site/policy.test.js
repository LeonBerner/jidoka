import assert from "node:assert/strict";
import { test } from "node:test";
import { movePolicyFirst } from "./policy.js";

const policy = `<meta http-equiv="content-security-policy" content="default-src 'none'">`;

test("the policy moves in front of what the page loads, after the character set", () => {
  const html = `<head><meta charset="utf-8"><link rel="icon" href="/x.svg">${policy}</head>`;
  assert.equal(movePolicyFirst(html), `<head><meta charset="utf-8">${policy}<link rel="icon" href="/x.svg"></head>`);
});

test("a page with no policy or no character set stays the same, so the checks can report it", () => {
  for (const html of [`<head><meta charset="utf-8"></head>`, `<head><title>x</title>${policy}</head>`]) {
    assert.equal(movePolicyFirst(html), html);
  }
});
