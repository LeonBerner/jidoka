import type { Setup, SetupCheck } from "@/gen/jidoka/v1/setup_pb";

export function isProblem(check: Pick<SetupCheck, "ok" | "required" | "warning">): boolean {
  return !check.ok && (check.required || check.warning);
}

export function setupProblems(setup: Pick<Setup, "checks"> | null | undefined): SetupCheck[] {
  return (setup?.checks ?? []).filter(isProblem);
}

export const host = /^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+(:[0-9]{1,5})?$/;

// The control plane names a Forgejo's check after the forge's host, such as
// git.example.com. No other check's name is a host.
export function isForgeCheck(check: Pick<SetupCheck, "name">): boolean {
  return host.test(check.name);
}

export function setupOf(reply: { setup?: Setup }): Setup {
  if (!reply.setup) throw new Error("The control plane sent no setup.");
  return reply.setup;
}
