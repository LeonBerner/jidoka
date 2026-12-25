import { TokenRole, TokenScope, type Token } from "@/gen/jidoka/v1/tokens_pb";

export type TokenKind = { value: string; label: string; role: TokenRole; scope: TokenScope; hint: string };

export const tokenKinds: TokenKind[] = [
  {
    value: "operator",
    label: "Person (full access)",
    role: TokenRole.OPERATOR,
    scope: TokenScope.FULL,
    hint: "Signs in to the web app and uses the API, MCP and CLI.",
  },
  {
    value: "operator:run",
    label: "Bot that runs jobs (MCP and API)",
    role: TokenRole.OPERATOR,
    scope: TokenScope.RUN,
    hint: "Lists and inspects jobs, reads output, and starts, reruns or cancels jobs via MCP and the API. Cannot sign in to the web app or manage settings.",
  },
  {
    value: "operator:read",
    label: "Bot that reads (MCP and API)",
    role: TokenRole.OPERATOR,
    scope: TokenScope.READ,
    hint: "Lists and inspects jobs, automations, stats and output via MCP and the API. Cannot start, rerun or cancel jobs.",
  },
  {
    value: "runner",
    label: "Runner",
    role: TokenRole.RUNNER,
    scope: TokenScope.UNSPECIFIED,
    hint: "Polls for runs and reports on them.",
  },
];

export function tokenKind(value: string): TokenKind {
  return tokenKinds.find(kind => kind.value === value) ?? tokenKinds[0];
}

const roles: Partial<Record<TokenRole, [string, string]>> = {
  [TokenRole.OPERATOR]: ["Person", "Signs in to the web app and uses the API, MCP and CLI."],
  [TokenRole.RUNNER]: ["Runner", "Polls for runs and reports on them."],
  [TokenRole.FORGE]: ["Forge access", "Reads repositories on their forge as its owner, for a coding agent outside Jidoka."],
  [TokenRole.ANY]: ["Person and runner", "Made before roles, so it can do both. Replace it with one of each."],
};

const limitedScopes: Partial<Record<TokenScope, [string, string]>> = {
  [TokenScope.RUN]: ["Runs jobs", "Can list, inspect, start, rerun, and cancel jobs via MCP and the API."],
  [TokenScope.READ]: ["Read only", "Read-only access to jobs, automations, stats, and output via MCP and the API."],
};

export function roleLabel(role: TokenRole, scope: TokenScope = TokenScope.UNSPECIFIED): [string, string] {
  if (role === TokenRole.OPERATOR && limitedScopes[scope]) {
    return ["Bot", "Scoped bot token for MCP and the API."];
  }
  return roles[role] ?? ["Token", ""];
}

export function scopeLabel(scope: TokenScope = TokenScope.UNSPECIFIED): [string, string] | null {
  return limitedScopes[scope] ?? null;
}

export function tokenLine(tokens: Pick<Token, "revokedAt">[] = []): string {
  const active = tokens.filter(token => !token.revokedAt).length;
  const revoked = tokens.length - active;
  const words = `${active} active ${active === 1 ? "token" : "tokens"}`;
  return revoked ? `${words}, ${revoked} revoked.` : `${words}.`;
}

export function regenerateConsequence(token: Pick<Token, "current" | "role">): string {
  if (token.current) return "Your old token stops working. This browser stays signed in.";
  if (token.role === TokenRole.RUNNER) return "Its old token stops working, so the runner stops until it has the new one";
  return "Its old token stops working. Whatever uses it needs the new one.";
}

export function revokeConsequence(token: Pick<Token, "current" | "role" | "scope">): string {
  if (token.current) return "This signs you out, and the token can’t be brought back";
  if (token.role === TokenRole.RUNNER) return "Its runner stops taking jobs, and the token can’t be brought back";
  if (token.role === TokenRole.FORGE) return "Its agent can’t read repositories any more, and the token can’t be brought back";
  if (token.scope !== TokenScope.UNSPECIFIED) return "Its API and MCP access ends, and the token can’t be brought back";
  return "Its sign-ins end, and the token can’t be brought back";
}

export function tokenPrefixLabel(prefix: string): string {
  return prefix ? `${prefix}…` : "No prefix";
}

export function validateTokenName(value = ""): { name: string; error: string } {
  const name = value.trim();
  if (!name) return { name: "", error: "" };
  if (name.includes("/")) return { name, error: "Token names cannot contain /." };
  return { name, error: "" };
}
