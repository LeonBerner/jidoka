// The Settings area's pages and words, kept apart from the pages so they can be tested.
import type { Timestamp, Duration } from "@bufbuild/protobuf/wkt";
import { UserRole } from "./gen/jidoka/v1/identity_pb";
import { TokenRole, TokenScope, type Token } from "./gen/jidoka/v1/tokens_pb";
import { durationMillis, timestampMillis } from "./lib/timestamp";
import { isForgeCheck } from "./setup";

// SettingsPage is one page of Settings: its address under #/settings/, its
// name, and whether only an admin may open it.
export type SettingsPage = { page: string; label: string; admin: boolean };

// settingsPages are the side nav's pages, in order. A role opens Settings on
// the first one it may see: Projects for an admin, My account for anyone else.
export const settingsPages: SettingsPage[] = [
  { page: "projects", label: "Projects", admin: true },
  { page: "integrations", label: "Integrations", admin: true },
  { page: "team", label: "Team", admin: true },
  { page: "tokens", label: "Tokens", admin: true },
  { page: "account", label: "My account", admin: false },
];

// integrationPages are the pages under Integrations that its Manage opens.
const integrationPages: SettingsPage[] = [
  { page: "integrations/github", label: "GitHub", admin: true },
  { page: "integrations/linear", label: "Linear", admin: true },
];

const mayOpen = (role: UserRole) => (entry: SettingsPage) => role === UserRole.ADMIN || !entry.admin;

// visibleSettingsPages are the side nav's pages a role may see.
export function visibleSettingsPages(role: UserRole = UserRole.ADMIN): SettingsPage[] {
  return settingsPages.filter(mayOpen(role));
}

// openSettingsPages are every Settings page a role may open: the side nav's,
// then the pages under Integrations.
export function openSettingsPages(role: UserRole = UserRole.ADMIN): SettingsPage[] {
  return [...settingsPages, ...integrationPages].filter(mayOpen(role));
}

// defaultSettingsPage is the first page of the side nav a role may see.
export function defaultSettingsPage(role: UserRole = UserRole.ADMIN): string {
  return visibleSettingsPages(role)[0].page;
}

// settingsTopic is the side nav's page an address sits under: GitHub's page
// sits under Integrations.
export function settingsTopic(page: string): string {
  return page.split("/")[0];
}

// The page that holds more about each setup check, and what its link is
// called. Most are Settings pages. Runners and the factory have pages of
// their own.
const checkLinks: Record<string, [string, string]> = {
  GitHub: ["#/settings/integrations/github", "Open GitHub settings"],
  "GitHub Issues": ["#/settings/integrations/github", "Open GitHub settings"],
  Linear: ["#/settings/integrations/linear", "Open Linear settings"],
  OpenTelemetry: ["#/settings/integrations", "Open Integrations"],
  Projects: ["#/settings/projects", "Open Projects settings"],
  Agents: ["#/agents", "Open Agents"],
  Factory: ["#/pipelines", "Open Pipelines"],
  Runner: ["#/runners", "Open Runners"],
};

// checkLink is the page that holds more about a setup check, and what its
// link is called, or nothing for a check with no page. A Forgejo's check
// links to Integrations, where its card is.
export function checkLink(name: string): [string, string] {
  if (isForgeCheck({ name })) return ["#/settings/integrations", "Open Integrations"];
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
// the one asked for when the role may open it, or the role's default.
export function resolveSettingsPage(page: string, role: UserRole = UserRole.ADMIN): string {
  return openSettingsPages(role).some(entry => entry.page === page) ? page : defaultSettingsPage(role);
}
