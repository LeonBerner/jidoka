// The setup checklist's words, kept apart from the page so they can be tested.
import type { FactoryUpdate } from "./gen/jidoka/v1/pipelines_pb";
import type { Setup, SetupCheck } from "./gen/jidoka/v1/setup_pb";

// setupProblems lists the checks that found something a person must fix: a
// required step that fails, or a problem an optional one found. An optional
// feature that is off is not a problem.
export function setupProblems(setup: Pick<Setup, "checks"> | null | undefined): SetupCheck[] {
  return (setup?.checks ?? []).filter(check => !check.ok && (check.required || check.warning));
}

// missingSteps lists the required checks that fail.
export function missingSteps(setup: Pick<Setup, "checks"> | null | undefined): SetupCheck[] {
  return (setup?.checks ?? []).filter(check => check.required && !check.ok);
}

// setupLine says how far setup has got, in one short caption.
export function setupLine(setup: Pick<Setup, "checks"> | null | undefined): string {
  const required = (setup?.checks ?? []).filter(check => check.required);
  const done = required.filter(check => check.ok).length;
  if (done === required.length) return "Jidoka is ready to take jobs";
  return `${done} of ${required.length} required steps are done`;
}

const segment = "[A-Za-z0-9][A-Za-z0-9_.-]{0,99}";
const ownerName = new RegExp(`^${segment}/${segment}$`);
const host = /^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+(:[0-9]{1,5})?$/;

// repoName turns what a person typed or pasted into the name Jidoka stores:
// owner/name on GitHub, host/owner/name on another forge. It returns "" when
// the text is not a repository.
export function repoName(text: string): string {
  const value = text.trim().replace(/^https?:\/\//i, "").replace(/\/+$/, "").replace(/\.git$/i, "");
  if (ownerName.test(value)) return value;
  const slash = value.indexOf("/");
  const server = value.slice(0, slash).toLowerCase();
  const rest = value.slice(slash + 1);
  if (slash < 0 || !host.test(server) || !ownerName.test(rest)) return "";
  return server === "github.com" ? rest : `${server}/${rest}`;
}

// factoryUpdates lists shipped factory files that are out of date or missing.
export function factoryUpdates(setup: Pick<Setup, "factoryUpdates"> | null | undefined): FactoryUpdate[] {
  return setup?.factoryUpdates ?? [];
}

// settingsNeedAttention is true when a required setup step is missing or
// shipped factory files are out of date.
export function settingsNeedAttention(setup: Pick<Setup, "checks" | "factoryUpdates"> | null | undefined): boolean {
  return missingSteps(setup).length > 0 || factoryUpdates(setup).length > 0;
}
