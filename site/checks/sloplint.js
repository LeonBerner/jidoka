// Runs Hallmark's sloplint over the source of the site and every page of the built site. A Floor
// failure fails the check. A Reflex finding or a warning is only printed.
import { execFile } from "node:child_process";
import { existsSync, readdirSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";
import { withPreview } from "./preview.js";

const root = fileURLToPath(new URL("..", import.meta.url));
const dist = fileURLToPath(new URL("../dist", import.meta.url));
const sloplint = fileURLToPath(new URL("../node_modules/hallmark/skills/hallmark/scripts/sloplint.mjs", import.meta.url));
// src/layouts is not here, because sloplint cannot see which styles a layout imports, and reports
// them as missing. It still checks the layout on every built page.
const sources = ["src/components", "src/pages", "src/styles"];
const stamp = "src/styles/page.css";
// Each group of guides has a sloplint and a Chrome of its own, because one takes minutes for all of them.
const guideGroups = 4;

process.exitCode = await lint();

async function lint() {
  const pages = existsSync(dist) ? readdirSync(dist, { recursive: true }).filter((path) => path.endsWith(".html")) : [];
  if (pages.length === 0) {
    console.error("site/dist has no pages: run `npm run build` first");
    return 1;
  }

  const findings = [];
  for (const result of await run(pages)) {
    let report;
    try {
      report = JSON.parse(result.stdout);
    } catch {
      console.error(result.stdout, result.stderr);
      console.error("sloplint did not report JSON");
      return 1;
    }
    if (report.summary.render !== "ran") {
      console.error(`sloplint did not render the site (${report.summary.render}). It needs Chrome: set CHROME_PATH if it is not in the usual place`);
      return 1;
    }
    findings.push(...report.findings);
  }

  const failures = findings.filter(({ grade }) => grade === "FAIL");
  console.log(`sloplint: ${failures.length} Floor failures on ${pages.length} pages`);
  for (const { gate, grade, file, line, evidence, fix } of findings) {
    if (["FAIL", "REFLEX", "WARN"].includes(grade)) console.log(`  ${grade} gate ${gate} ${file}:${line} ${evidence}${fix ? ` | fix: ${fix}` : ""}`);
  }
  return failures.length ? 1 : 0;
}

async function run(pages) {
  const guides = pages.filter((page) => page.startsWith("docs/"));
  const others = pages.filter((page) => !page.startsWith("docs/"));
  const groups = Array.from({ length: guideGroups }, (_, group) => guides.filter((_, index) => index % guideGroups === group));
  return withPreview((home) => {
    const lint = (scope, paths, group) => {
      const urls = group.flatMap((page) => ["--url", home + page.replace(/(^|\/)index\.html$/, "$1")]);
      const args = [sloplint, ...paths, "--genre", "modern-minimal", "--scope", scope, "--json", ...urls];
      // sloplint exits with 1 when it finds a failure, and its JSON is still the report.
      return promisify(execFile)(process.execPath, args, { cwd: root, maxBuffer: 64 << 20 }).catch((failure) => failure);
    };
    return Promise.all([
      lint("page", sources, others),
      // The scope "page" is for a page that persuades, and it allows 80 words on a screen. A reader
      // opens a guide to work with it, as an operator opens a screen of the app. sloplint
      // reads the waivers only from a source file, so each group also gets the stamp.
      ...groups.filter((group) => group.length > 0).map((group) => lint("app", [stamp], group)),
    ]);
  });
}
