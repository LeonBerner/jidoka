import type { Harnesses } from "@/shared/harnesses";

export function automationExample(harnesses: Harnesses): string {
  const names = harnesses.map(harness => harness.name);
  const choices = names.length > 1 ? `; ${names.slice(0, -1).join(", ")} or ${names.at(-1)}` : "";
  return `---
schedule: "0 9 * * 1-5"   # optional; omit for manual-only
timezone: UTC
repo: owner/name
pipeline: default
base_branch: develop      # optional; defaults to repository default branch
harness: codex            # optional${choices}
model: gpt-5-codex        # optional
effort: high              # optional; how hard the model thinks
---
Review open pull requests and report any that are ready to merge.`;
}
