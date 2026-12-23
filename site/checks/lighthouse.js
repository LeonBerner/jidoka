// Runs Lighthouse over the landing page and one long guide of the built site, in its mobile profile. A
// score or a first load outside its budget fails the check.
import { execFile } from "node:child_process";
import { existsSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";
import { withPreview } from "./preview.js";

const landing = fileURLToPath(new URL("../dist/index.html", import.meta.url));
const lighthouse = fileURLToPath(new URL("../node_modules/lighthouse/cli/index.js", import.meta.url));
const pages = ["", "docs/configuration/reference/"];
const scores = { performance: 95, accessibility: 95, "best-practices": 95, seo: 95 };
const firstLoad = 500_000;

process.exitCode = await check();

async function check() {
  if (!existsSync(landing)) {
    console.error("site/dist has no landing page: run `npm run build` first");
    return 1;
  }

  const failures = await withPreview(async (home) => {
    const found = [];
    // One page at a time, because two would slow each other down.
    for (const page of pages) found.push(...judge(page || "landing page", await run(home + page)));
    return found;
  });
  for (const failure of failures) console.error(process.env.GITHUB_ACTIONS ? `::error title=Lighthouse::${failure}` : failure);
  return failures.length ? 1 : 0;
}

function judge(page, { categories, audits }) {
  const failures = [];
  console.log(page);
  for (const [id, least] of Object.entries(scores)) {
    const { title, score, auditRefs } = categories[id];
    const points = Math.round(score * 100);
    console.log(`  ${title}: ${points} (at least ${least})`);
    if (points >= least) continue;
    const causes = auditRefs.filter(({ id, weight }) => weight > 0 && audits[id].score < 0.9).map(({ id }) => audits[id].title);
    failures.push(`${page}: ${title} is ${points}, and must be at least ${least}: ${causes.join(", ")}`);
  }
  const bytes = audits["total-byte-weight"].numericValue;
  console.log(`  First load: ${Math.round(bytes / 1000)} KB (under ${firstLoad / 1000} KB)`);
  if (!(bytes < firstLoad)) failures.push(`${page}: the first load is ${bytes} bytes, and must be under ${firstLoad}`);
  return failures;
}

async function run(address) {
  const args = [
    lighthouse,
    address,
    "--output=json",
    "--quiet",
    "--no-enable-error-reporting",
    "--chrome-flags=--headless=new",
    `--only-categories=${Object.keys(scores)}`,
  ];
  const { stdout } = await promisify(execFile)(process.execPath, args, { maxBuffer: 64 << 20 });
  const report = JSON.parse(stdout);
  if (report.runtimeError) throw new Error(`Lighthouse did not load the page: ${report.runtimeError.message}`);
  return report;
}
