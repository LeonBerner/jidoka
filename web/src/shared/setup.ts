import type { Setup, SetupCheck } from "@/gen/jidoka/v1/setup_pb";

export function isProblem(check: Pick<SetupCheck, "ok" | "required" | "warning">): boolean {
  return !check.ok && (check.required || check.warning);
}

export function setupProblems(setup: Pick<Setup, "checks"> | null | undefined): SetupCheck[] {
  return (setup?.checks ?? []).filter(isProblem);
}

const segment = "[A-Za-z0-9][A-Za-z0-9_.-]{0,99}";
const ownerName = new RegExp(`^${segment}/${segment}$`);
const host = /^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+(:[0-9]{1,5})?$/;

export function repoName(text: string): string {
  const value = text.trim().replace(/^https?:\/\//i, "").replace(/\/+$/, "").replace(/\.git$/i, "");
  if (ownerName.test(value)) return value;
  const slash = value.indexOf("/");
  const server = value.slice(0, slash).toLowerCase();
  const rest = value.slice(slash + 1);
  if (slash < 0 || !host.test(server) || !ownerName.test(rest)) return "";
  return server === "github.com" ? rest : `${server}/${rest}`;
}

// The control plane names a Forgejo's check after the forge's host, such as
// git.example.com. No other check's name is a host.
export function isForgeCheck(check: Pick<SetupCheck, "name">): boolean {
  return host.test(check.name);
}

export function setupOf(reply: { setup?: Setup }): Setup {
  if (!reply.setup) throw new Error("The control plane sent no setup.");
  return reply.setup;
}
