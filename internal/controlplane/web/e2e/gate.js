// Baselines are Linux Chromium renders. Anywhere else the gate runs itself in
// the Playwright image pinned below, so a Mac renders what CI renders.
import { spawnSync } from "node:child_process";
import { existsSync, readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { folder } from "./baselines.js";
import { lint } from "./sloplint.js";

const web = fileURLToPath(new URL("..", import.meta.url));
const repo = fileURLToPath(new URL("../../../..", import.meta.url));
const update = process.argv.includes("--update");
// CI takes the baselines on main with --take, and warns about a changed screen with --warn.
const take = update || process.argv.includes("--take");
const warn = process.argv.includes("--warn");
const screenshots = take || existsSync(folder);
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

if (!screenshots) {
  console.log("No baselines in e2e/screenshots, so the gate compares no screenshots. Get those of main with: npm run e2e:baselines");
}
const mode = !screenshots ? ["--ignore-snapshots"] : take ? ["--update-snapshots=all"] : warn ? ["--update-snapshots=none"] : [];
const playwright = run("npx", ["playwright", "test", ...mode], { env: { ...process.env, E2E_WARN_ON_CHANGE: warn ? "1" : "" } });
const sloplint = await lint({ update });
process.exit(playwright || sloplint);
