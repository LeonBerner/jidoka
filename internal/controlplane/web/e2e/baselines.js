// The screenshot baselines are an artifact of the CI run of each commit on main, and not files in Git.
// In CI, this writes the run to compare with to $GITHUB_OUTPUT. On your machine, it downloads that
// artifact into e2e/screenshots with the GitHub CLI.
import { execFileSync } from "node:child_process";
import { appendFileSync, rmSync } from "node:fs";
import { fileURLToPath } from "node:url";

export const artifact = "web-screenshots";
export const folder = fileURLToPath(new URL("./screenshots/", import.meta.url));

// An artifact of a fork can have the same name and come from a branch called main.
export function baselineRun(artifacts, base) {
  const usable = artifacts
    .filter(({ expired, workflow_run: run }) => !expired && run.head_branch === "main" && run.head_repository_id === run.repository_id)
    .sort((a, b) => b.created_at.localeCompare(a.created_at));
  return (usable.find(({ workflow_run: run }) => run.head_sha === base) ?? usable[0])?.workflow_run.id;
}

async function main() {
  const repository = process.env.GITHUB_REPOSITORY || "LeonBerner/jidoka";
  const token = process.env.GITHUB_TOKEN || execFileSync("gh", ["auth", "token"], { encoding: "utf8" }).trim();
  const response = await fetch(`${process.env.GITHUB_API_URL || "https://api.github.com"}/repos/${repository}/actions/artifacts?name=${artifact}&per_page=100`, {
    headers: { Accept: "application/vnd.github+json", Authorization: `Bearer ${token}` },
  });
  if (!response.ok) throw new Error(`GitHub answers ${response.status} for the artifacts of ${repository}`);
  const run = baselineRun((await response.json()).artifacts, process.env.BASE_SHA);
  if (process.env.GITHUB_OUTPUT) {
    if (run) appendFileSync(process.env.GITHUB_OUTPUT, `run-id=${run}\n`);
    else console.log("::notice title=No screenshot baselines::No run on main has kept its screenshots, so this run compares nothing.");
    return;
  }
  if (!run) throw new Error(`no run on main has the artifact ${artifact}`);
  rmSync(folder, { recursive: true, force: true });
  execFileSync("gh", ["run", "download", String(run), "--repo", repository, "--name", artifact, "--dir", folder], { stdio: "inherit" });
  console.log(`The baselines of run ${run} are in e2e/screenshots.`);
}

if (process.argv[1] === fileURLToPath(import.meta.url)) await main();
