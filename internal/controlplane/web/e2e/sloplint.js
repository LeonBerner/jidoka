// Runs Hallmark's sloplint, pinned in package.json, over src/ and the built
// app's screens served from fixtures, at app scope. A Floor failure fails the
// gate unless sloplint-baseline.json lists it: the UI predates the design
// system, and the baseline holds the failures it still has. The list may only
// shrink. `--update` drops the entries that are fixed; it never adds one.
import { execFile } from "node:child_process";
import { promisify } from "node:util";
import { chmodSync, mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { chromium } from "@playwright/test";
import { serve } from "./server.js";

const web = fileURLToPath(new URL("..", import.meta.url));
const sloplint = fileURLToPath(new URL("../node_modules/hallmark/skills/hallmark/scripts/sloplint.mjs", import.meta.url));
const baselineFile = new URL("./sloplint-baseline.json", import.meta.url);
const port = 4174;
const routes = ["#/home", "#/insights", "#/jobs", "#/jobs/j_gate", "#/pipelines", "#/pipelines/default", "#/agents", "#/evals", "#/automations", "#/new", "#/runners", "#/settings/projects", "#/settings/integrations", "#/settings/integrations/github", "#/settings/integrations/linear", "#/settings/tokens", "#/settings/team", "#/settings/account", "#/gallery"];

// key names a finding without its line number or the figures it measured, so
// an edit above it, or a render a pixel wider on another machine, does not make
// it new. The count of findings per key still catches a second one.
const key = finding => `${finding.gate} ${finding.file.replace(`http://127.0.0.1:${port}/`, "")} ${finding.evidence.replace(/\d+(?:\.\d+)?/g, "#")}`;

export async function lint({ update = false } = {}) {
  const server = await serve({ port, scenario: "factory" });
  let report;
  try {
    const args = [sloplint, "src", "--genre", "modern-minimal", "--scope", "app", "--json", ...routes.flatMap(route => ["--url", `http://127.0.0.1:${port}/${route}`])];
    // Asynchronous, because this process serves the pages sloplint opens.
    // sloplint exits 1 when it finds a failure; its JSON is still the report.
    const result = await promisify(execFile)(process.execPath, args, { cwd: web, maxBuffer: 64 << 20, env: { ...process.env, CHROME_PATH: chrome() } }).catch(failure => failure);
    try {
      report = JSON.parse(result.stdout);
    } catch {
      console.error(result.stdout, result.stderr);
      console.error("sloplint did not report JSON");
      return 1;
    }
  } finally {
    server.close();
  }

  if (report.summary.render !== "ran") {
    console.error(`sloplint did not render the app (${report.summary.render}); its render gates did not run`);
    return 1;
  }
  const floor = report.findings.filter(finding => finding.tier === "floor" && finding.grade === "FAIL");
  const known = JSON.parse(readFileSync(baselineFile, "utf8"));
  const found = {};
  for (const finding of floor) found[key(finding)] = (found[key(finding)] || 0) + 1;

  const added = floor.filter(finding => (found[key(finding)] || 0) > (known[key(finding)] || 0));
  const fixed = Object.keys(known).filter(name => (found[name] || 0) < known[name]);

  console.log(`sloplint: ${floor.length} Floor failures, ${Object.values(known).reduce((sum, count) => sum + count, 0)} known in e2e/sloplint-baseline.json`);
  for (const finding of added) console.error(`  new Floor failure: gate ${finding.gate} ${finding.file}:${finding.line} ${finding.evidence}${finding.fix ? ` | fix: ${finding.fix}` : ""}`);
  if (fixed.length && update) {
    const next = Object.fromEntries(Object.entries(known).flatMap(([name, count]) => (found[name] ? [[name, Math.min(count, found[name])]] : [])));
    writeFileSync(baselineFile, `${JSON.stringify(next, null, 2)}\n`);
    console.log(`  dropped ${fixed.length} fixed entries from e2e/sloplint-baseline.json`);
  } else {
    for (const name of fixed) console.error(`  fixed, remove from e2e/sloplint-baseline.json (npm run e2e:update): ${name}`);
  }
  return added.length || (fixed.length && !update) ? 1 : 0;
}

// chrome is the Chromium Playwright installed. Chromium refuses to run as root
// without --no-sandbox, as it is in a CI container, and sloplint passes no
// flags, so as root it gets a wrapper that adds the flag.
function chrome() {
  const path = chromium.executablePath();
  if (process.getuid?.() !== 0) return path;
  const wrapper = join(mkdtempSync(join(tmpdir(), "sloplint-")), "chromium");
  writeFileSync(wrapper, `#!/bin/sh\nexec "${path}" --no-sandbox "$@"\n`);
  chmodSync(wrapper, 0o755);
  return wrapper;
}

if (process.argv[1] === fileURLToPath(import.meta.url)) process.exit(await lint({ update: process.argv.includes("--update") }));
