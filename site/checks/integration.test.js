import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { after, test } from "node:test";
import { fileURLToPath } from "node:url";
import { build } from "astro";

const root = fileURLToPath(new URL("..", import.meta.url));
const scratch = mkdtempSync(join(tmpdir(), "jidoka-site-"));
// Without this, the failures that these tests expect would show as errors on the pull request.
delete process.env.GITHUB_ACTIONS;
after(() => rmSync(scratch, { recursive: true, force: true }));

function buildSite(name, page, config = {}) {
  const directory = join(scratch, name);
  mkdirSync(join(directory, "src/pages"), { recursive: true });
  writeFileSync(join(directory, "src/pages/index.astro"), page);
  const directories = { srcDir: join(directory, "src"), outDir: join(directory, "dist"), cacheDir: join(directory, "cache") };
  return build({ root, logLevel: "silent", ...directories, ...config });
}

test("a broken link fails the build", async () => {
  const page = `<html lang="en"><head><title>x</title></head><body><a href="/none/">x</a></body></html>`;
  await assert.rejects(buildSite("link", page), /links to \/none\/, which is outside the base path/);
});

test("a server adapter fails the build", async () => {
  await assert.rejects(buildSite("adapter", "<p>x</p>", { adapter: { name: "server", hooks: {} } }), /has the server adapter server/);
});

test("an on-demand page fails the build", async () => {
  await assert.rejects(buildSite("on-demand", "---\nexport const prerender = false;\n---\n<p>x</p>"), /is an on-demand page/);
});
