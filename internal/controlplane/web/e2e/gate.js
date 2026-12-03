// The browser gate: screenshots and DOM checks in Playwright, then Hallmark's
// sloplint against the same build. `node e2e/gate.js --update` rewrites the
// screenshot baselines and the docs screenshots instead of comparing.
// `--no-screenshots` runs every check but the screenshot comparison, which is
// what CI requires; CI compares screenshots in a separate, advisory step.
//
// Baselines are Linux Chromium renders. Anywhere else the gate runs itself in
// the Playwright image pinned below, so a Mac renders what CI renders.
import { spawnSync } from "node:child_process";
import { copyFileSync, mkdirSync, readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { lint } from "./sloplint.js";

const web = fileURLToPath(new URL("..", import.meta.url));
const repo = fileURLToPath(new URL("../../../..", import.meta.url));
const update = process.argv.includes("--update");
const screenshots = !process.argv.includes("--no-screenshots");
const { version } = JSON.parse(readFileSync(new URL("../node_modules/@playwright/test/package.json", import.meta.url), "utf8"));
export const image = `mcr.microsoft.com/playwright:v${version}-noble`;

function run(command, args, options = {}) {
  const result = spawnSync(command, args, { cwd: web, stdio: "inherit", ...options });
  if (result.error) throw result.error;
  return result.status ?? 1;
}

if (process.platform !== "linux" && !process.env.E2E_NATIVE) {
  console.log(`Running the gate in ${image}, so screenshots match the Linux baselines.`);
  process.exit(run("docker", ["run", "--rm", "--ipc=host", "-e", "CI", "-v", `${repo}:/repo`, "-w", "/repo/internal/controlplane/web", image, "node", "e2e/gate.js", ...process.argv.slice(2)]));
}

const playwright = run("npx", ["playwright", "test", ...(update ? ["--update-snapshots=all"] : []), ...(screenshots ? [] : ["--ignore-snapshots"])]);
if (update && playwright === 0) copyDocsScreenshots();
const sloplint = await lint({ update });
process.exit(playwright || sloplint);

// docsScreenshots are the baselines docs/screenshots/readonly-ui/ shows.
function copyDocsScreenshots() {
  const docs = new URL("../../../../docs/screenshots/readonly-ui/", import.meta.url);
  mkdirSync(docs, { recursive: true });
  const shots = {
    "jobs.png": "jobs-board-desktop-dark.png",
    "jobs-phone.png": "jobs-board-phone-dark.png",
    "job.png": "job-gate-desktop-dark.png",
    "job-phone.png": "job-gate-phone-dark.png",
    "failed-attempt.png": "job-retried-desktop-dark.png",
    "step-output.png": "job-long-output-desktop-dark.png",
  };
  for (const [doc, baseline] of Object.entries(shots)) copyFileSync(new URL(`screenshots/${baseline}`, import.meta.url), new URL(doc, docs));
}
