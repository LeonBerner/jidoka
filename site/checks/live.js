// Checks the live site after a deploy: `npm run live -- <address of the landing page>`.
import { readFileSync } from "node:fs";
import { setTimeout as sleep } from "node:timers/promises";
import { fileURLToPath } from "node:url";
import { installCommand } from "./install.js";
import { checkInstallCommand } from "./rules.js";

const MISSING = "no-such-page/";
const PAUSE = 15_000;
// GitHub Pages can answer with the old site for some minutes after a deploy.
const PATIENCE = 10 * 60_000;

if (process.argv[1] === fileURLToPath(import.meta.url)) process.exitCode = await main(process.argv[2]);

async function main(address) {
  if (!URL.canParse(address)) {
    console.error("usage: npm run live -- <address of the landing page>");
    return 2;
  }
  const install = installCommand(readFileSync(new URL("../../README.md", import.meta.url), "utf8"));
  const problems = await retry(() => checkLive(address, install), { pause: PAUSE, patience: PATIENCE });
  for (const problem of problems) console.error(process.env.GITHUB_ACTIONS ? `::error title=Live site::${problem}` : problem);
  if (problems.length === 0) console.log(`${address} is live`);
  return problems.length ? 1 : 0;
}

export async function retry(check, { pause, patience }) {
  const end = Date.now() + patience;
  for (;;) {
    const problems = await check();
    if (problems.length === 0 || Date.now() + pause > end) return problems;
    console.log(`Not right yet: ${problems.join(", ")}`);
    await sleep(pause);
  }
}

export async function checkLive(address, install) {
  const home = new URL(address.replace(/\/?$/, "/"));
  const problems = [];
  const request = async (path, status) => {
    const { href } = new URL(path, home);
    try {
      const answer = await fetch(href, { redirect: "manual", signal: AbortSignal.timeout(30_000) });
      const body = await answer.text();
      if (answer.status === status) return body;
      problems.push(`${href} answers ${answer.status}, not ${status}`);
    } catch (error) {
      problems.push(`${href} does not answer: ${error.cause?.message ?? error.message}`);
    }
  };

  const landing = await request("", 200);
  if (landing !== undefined) {
    if (!/<h1[^>]*>\s*Tsune\s*<\/h1>/.test(landing)) problems.push(`${home.href} does not have the heading Tsune`);
    problems.push(...checkInstallCommand(landing, install).map((problem) => `${home.href} ${problem}`));
    const stylesheet = landing.match(/[^"'\s]*\/_astro\/[^"'\s]+\.css/)?.[0];
    if (stylesheet) await request(stylesheet, 200);
    else problems.push(`${home.href} loads no stylesheet`);
  }
  await request(MISSING, 404);
  return problems;
}
