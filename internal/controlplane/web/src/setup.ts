// What the setup checks say, and how a repository is named, kept apart from
// the pages so they can be tested.
import type { Setup, SetupCheck } from "./gen/jidoka/v1/setup_pb";

// isProblem is true for a check that found something a person must fix: a
// required step that fails, or a problem an optional one found. An optional
// feature that is off is not a problem.
export function isProblem(check: Pick<SetupCheck, "ok" | "required" | "warning">): boolean {
  return !check.ok && (check.required || check.warning);
}

// setupProblems lists the checks that found a problem, in the order the
// control plane checked them.
export function setupProblems(setup: Pick<Setup, "checks"> | null | undefined): SetupCheck[] {
  return (setup?.checks ?? []).filter(isProblem);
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

// isForgeCheck is true for the check of a Forgejo, which the control plane
// names after the forge's host, such as git.example.com. No other check's
// name is a host.
export function isForgeCheck(check: Pick<SetupCheck, "name">): boolean {
  return host.test(check.name);
}
