// The Settings area's pages and words, kept apart from the pages so they can be tested.
import type { Timestamp, Duration } from "@bufbuild/protobuf/wkt";
import { UserRole } from "./gen/jidoka/v1/identity_pb";
import { TokenRole, TokenScope, type Token } from "./gen/jidoka/v1/tokens_pb";
import { durationMillis, timestampMillis } from "./lib/timestamp";

// settingsPages lists each page by its route and its name in the side nav.
export const settingsPages: [string, string][] = [
  ["overview", "Overview"],
  ["projects", "Projects"],
  ["github", "GitHub"],
  ["linear", "Linear"],
  ["tokens", "Tokens"],
  ["team", "Team"],
  ["pipelines", "Pipelines and agents"],
  ["account", "My Account"],
];

const adminOnlySettings = new Set(["overview", "projects", "github", "linear", "tokens", "team"]);

// visibleSettingsPages filters Settings tabs by RBAC role.
export function visibleSettingsPages(role: UserRole = UserRole.ADMIN): [string, string][] {
  if (role === UserRole.ADMIN) return settingsPages;
  return settingsPages.filter(([name]) => !adminOnlySettings.has(name));
}

// defaultSettingsPage chooses the default Settings tab for a role.
export function defaultSettingsPage(role: UserRole = UserRole.ADMIN): string {
  return role === UserRole.ADMIN ? "overview" : "account";
}

// The page that holds more about each setup check, and what its link is
// called. Most are Settings pages. Runners have a page of their own.
const checkLinks: Record<string, [string, string]> = {
  GitHub: ["#/settings/github", "Open GitHub settings"],
  "GitHub Issues": ["#/settings/github", "Open GitHub settings"],
  Projects: ["#/settings/projects", "Open Projects settings"],
  Linear: ["#/settings/linear", "Open Linear settings"],
  Agents: ["#/settings/pipelines", "Open Agents settings"],
  Factory: ["#/settings/pipelines", "Open Pipelines and agents"],
  Runner: ["#/runners", "Open Runners"],
};

// checkLink is the page that holds more about a setup check, and what its
// link is called, or nothing for a check with no page.
export function checkLink(name: string): [string, string] {
  return checkLinks[name] ?? ["", ""];
}

// pollLabel says how often an intake is asked, such as "Every 1m 30s", or
// nothing for an interval the control plane left unset.
export function pollLabel(interval: Duration | undefined): string {
  const seconds = Math.round((durationMillis(interval) ?? 0) / 1000);
  if (!seconds) return "";
  const minutes = Math.floor(seconds / 60);
  const rest = seconds % 60;
  if (!minutes) return `Every ${rest}s`;
  return rest ? `Every ${minutes}m ${rest}s` : `Every ${minutes}m`;
}

// TokenKind is one choice in the New token form: the role and scope the token
// is made with, and what it can do.
export type TokenKind = { value: string; label: string; role: TokenRole; scope: TokenScope; hint: string };

// tokenKinds lists the role and scope combinations offered when creating a token.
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

// tokenKind is the kind a form option names, or the first kind for a value it
// does not know.
export function tokenKind(value: string): TokenKind {
  return tokenKinds.find(kind => kind.value === value) ?? tokenKinds[0];
}

// roles says what each role of a token lets it do.
const roles: Partial<Record<TokenRole, [string, string]>> = {
  [TokenRole.OPERATOR]: ["Person", "Signs in to the web app and uses the API, MCP and CLI."],
  [TokenRole.RUNNER]: ["Runner", "Polls for runs and reports on them."],
  [TokenRole.ANY]: ["Person and runner", "Made before roles, so it can do both. Replace it with one of each."],
};

// limitedScopes are the scopes narrower than full access, with the badge each
// shows. A token with one of them is a bot; full access needs no badge.
const limitedScopes: Partial<Record<TokenScope, [string, string]>> = {
  [TokenScope.RUN]: ["Runs jobs", "Can list, inspect, start, rerun, and cancel jobs via MCP and the API."],
  [TokenScope.READ]: ["Read only", "Read-only access to jobs, automations, stats, and output via MCP and the API."],
};

// roleLabel is the badge a token's role shows and what that role lets it do.
// An operator token limited to a scope is a bot.
export function roleLabel(role: TokenRole, scope: TokenScope = TokenScope.UNSPECIFIED): [string, string] {
  if (role === TokenRole.OPERATOR && limitedScopes[scope]) {
    return ["Bot", "Scoped bot token for MCP and the API."];
  }
  return roles[role] ?? ["Token", ""];
}

// scopeLabel is the scope badge of a token limited to a scope, or null for one
// with full access.
export function scopeLabel(scope: TokenScope = TokenScope.UNSPECIFIED): [string, string] | null {
  return limitedScopes[scope] ?? null;
}

// tokenLine says how many tokens are active and how many are revoked.
export function tokenLine(tokens: Pick<Token, "revokedAt">[] = []): string {
  const active = tokens.filter(token => !token.revokedAt).length;
  const revoked = tokens.length - active;
  const words = `${active} active ${active === 1 ? "token" : "tokens"}`;
  return revoked ? `${words}, ${revoked} revoked.` : `${words}.`;
}

// regenerateConsequence says what stops working when a token is regenerated.
export function regenerateConsequence(token: Pick<Token, "current" | "role">): string {
  if (token.current) return "Your old token stops working. This browser stays signed in.";
  if (token.role === TokenRole.RUNNER) return "Its old token stops working, so the runner stops until it has the new one";
  return "Its old token stops working. Whatever uses it needs the new one.";
}

// revokeConsequence says what stops when a token is revoked. A revoked token
// cannot be brought back.
export function revokeConsequence(token: Pick<Token, "current" | "role" | "scope">): string {
  if (token.current) return "This signs you out, and the token can’t be brought back";
  if (token.role === TokenRole.RUNNER) return "Its runner stops taking jobs, and the token can’t be brought back";
  if (token.scope !== TokenScope.UNSPECIFIED) return "Its API and MCP access ends, and the token can’t be brought back";
  return "Its sign-ins end, and the token can’t be brought back";
}

// tokenPrefixLabel formats a token's stored prefix for display, or says when a
// legacy token has none.
export function tokenPrefixLabel(prefix: string): string {
  return prefix ? `${prefix}…` : "No prefix";
}

// validateTokenName trims a token name and reports any problem before sending.
export function validateTokenName(value = ""): { name: string; error: string } {
  const name = value.trim();
  if (!name) return { name: "", error: "" };
  if (name.includes("/")) return { name, error: "Token names cannot contain /." };
  return { name, error: "" };
}

const dateFormat = new Intl.DateTimeFormat("en-US", { month: "short", day: "numeric", year: "numeric", timeZone: "UTC" });

// dayLabel is a date a person reads, such as "Nov 20, 2026", or nothing for a
// time the API left unset.
export function dayLabel(value: Timestamp | undefined): string {
  const time = timestampMillis(value);
  return Number.isFinite(time) ? dateFormat.format(time) : "";
}

// sentence starts a server message with a capital letter and ends it with a stop.
export const sentence = (text: string): string => text.charAt(0).toUpperCase() + text.slice(1).replace(/([^.])$/, "$1.");

// resolveSettingsPage is the page a role lands on for a Settings address:
// the one asked for when the role may see it, or the role's default.
export function resolveSettingsPage(page: string, role: UserRole = UserRole.ADMIN): string {
  return visibleSettingsPages(role).some(([name]) => name === page) ? page : defaultSettingsPage(role);
}
