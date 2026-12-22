import { readdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

const CHARSET = /<meta charset="utf-8">/i;
const POLICY = /<meta http-equiv="content-security-policy"[^>]*>/i;

/**
 * Puts the Content Security Policy before everything that a page loads. Astro writes it at the end of
 * the head, and a policy does not cover what comes before it. The character set stays first, because
 * a browser looks for it only in the first 1,024 bytes.
 */
export function movePolicyFirst(html) {
  const policy = html.match(POLICY)?.[0];
  if (!policy || !CHARSET.test(html)) return html;
  return html.replace(POLICY, "").replace(CHARSET, (charset) => charset + policy);
}

export default function policyFirst() {
  return {
    name: "policy-first",
    hooks: {
      "astro:build:done": ({ dir }) => {
        const root = fileURLToPath(dir);
        for (const path of readdirSync(root, { recursive: true })) {
          if (!path.endsWith(".html")) continue;
          const file = join(root, path);
          writeFileSync(file, movePolicyFirst(readFileSync(file, "utf8")));
        }
      },
    },
  };
}
