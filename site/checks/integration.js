import { readdirSync, readFileSync } from "node:fs";
import { join, relative, sep } from "node:path";
import { fileURLToPath } from "node:url";
import { installCommand } from "./install.js";
import { checkConfig, checkFiles, checkRoutes } from "./rules.js";

export default function siteChecks() {
  let config;
  return {
    name: "site-checks",
    hooks: {
      "astro:config:done": (done) => {
        config = done.config;
        report(checkConfig(config));
      },
      "astro:routes:resolved": ({ routes }) => report(checkRoutes(routes)),
      "astro:build:done": ({ dir }) => {
        const install = installCommand(readFileSync(new URL("../../README.md", import.meta.url), "utf8"));
        report(checkFiles(readFiles(fileURLToPath(dir)), { site: config.site, base: config.base, install }));
      },
    },
  };
}

function report(problems) {
  if (problems.length === 0) return;
  if (process.env.GITHUB_ACTIONS) {
    for (const problem of problems) console.log(`::error title=Site checks::${escape(problem)}`);
  }
  throw new Error(`The site has a broken link or breaks a rule of docs/adr/0030-the-public-site-is-static-files.md:\n${problems.map((problem) => `  ${problem}`).join("\n")}`);
}

function escape(message) {
  return message.replaceAll("%", "%25").replaceAll("\r", "%0D").replaceAll("\n", "%0A");
}

function readFiles(root) {
  const files = new Map();
  for (const entry of readdirSync(root, { recursive: true, withFileTypes: true })) {
    if (!entry.isFile()) continue;
    const path = join(entry.parentPath, entry.name);
    files.set(relative(root, path).split(sep).join("/"), readFileSync(path));
  }
  return files;
}
