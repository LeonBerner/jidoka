// The Settings area's pages and words, kept apart from the pages so they can be tested.

// settingsPages lists each page by its route and its name in the side nav.
export const settingsPages = [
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
export function visibleSettingsPages(role = "admin") {
  if (role === "admin") return settingsPages;
  return settingsPages.filter(([name]) => !adminOnlySettings.has(name));
}

// defaultSettingsPage chooses the default Settings tab for a role.
export function defaultSettingsPage(role = "admin") {
  return role === "admin" ? "overview" : "account";
}

// checkLink is the page that holds more about a setup check, and what its
// link is called. Most are Settings pages. Runners have a page of their own.
const checkLinks = {
  GitHub: ["#/settings/github", "Open GitHub settings"],
  "GitHub Issues": ["#/settings/github", "Open GitHub settings"],
  Projects: ["#/settings/projects", "Open Projects settings"],
  Linear: ["#/settings/linear", "Open Linear settings"],
  Agents: ["#/settings/pipelines", "Open Agents settings"],
  Factory: ["#/settings/pipelines", "Open Pipelines and agents"],
  Runner: ["#/runners", "Open Runners"],
};
export function checkLink(name) {
  return checkLinks[name] || ["", ""];
}

// pollLabel says how often Linear is asked, such as "Every 1m 30s".
export function pollLabel(seconds) {
  if (!seconds) return "";
  const minutes = Math.floor(seconds / 60);
  const rest = seconds % 60;
  if (!minutes) return `Every ${rest}s`;
  return rest ? `Every ${minutes}m ${rest}s` : `Every ${minutes}m`;
}

// tokenKinds lists the role and scope combinations offered when creating a token.
export const tokenKinds = [
  {
    value: "operator",
    label: "Person (full access)",
    role: "operator",
    scope: "",
    hint: "Signs in to the web app and uses the API, MCP and CLI.",
  },
  {
    value: "operator:run",
    label: "Bot that runs jobs (MCP and API)",
    role: "operator",
    scope: "run",
    hint: "Lists and inspects jobs, reads output, and starts, reruns or cancels jobs via MCP and the API. Cannot sign in to the web app or manage settings.",
  },
  {
    value: "operator:read",
    label: "Bot that reads (MCP and API)",
    role: "operator",
    scope: "read",
    hint: "Lists and inspects jobs, automations, stats and output via MCP and the API. Cannot start, rerun or cancel jobs.",
  },
  {
    value: "runner",
    label: "Runner",
    role: "runner",
    scope: "",
    hint: "Polls for runs and reports on them.",
  },
];

export function tokenKind(value) {
  return tokenKinds.find(kind => kind.value === value) || tokenKinds[0];
}

// roleLabel says what a token's role lets it do.
const roles = {
  operator: ["Person", "Signs in to the web app and uses the API, MCP and CLI."],
  runner: ["Runner", "Polls for runs and reports on them."],
  all: ["Person and runner", "Made before roles, so it can do both. Replace it with one of each."],
};
export function roleLabel(role, scope = "") {
  if (role === "operator" && scope) {
    return ["Bot", "Scoped bot token for MCP and the API."];
  }
  return roles[role] || [role, ""];
}

// scopeLabel describes an operator token's scope badge, or returns null when unscoped.
const scopes = {
  run: ["Runs jobs", "Can list, inspect, start, rerun, and cancel jobs via MCP and the API."],
  read: ["Read only", "Read-only access to jobs, automations, stats, and output via MCP and the API."],
};
export function scopeLabel(scope = "") {
  if (!scope) return null;
  return scopes[scope] || [`scope: ${scope}`, ""];
}

// tokenLine says how many tokens are active and how many are revoked.
export function tokenLine(tokens = []) {
  const active = tokens.filter(token => !token.revoked_at).length;
  const revoked = tokens.length - active;
  const words = `${active} active ${active === 1 ? "token" : "tokens"}`;
  return revoked ? `${words}, ${revoked} revoked.` : `${words}.`;
}

// regenerateConsequence says what stops working when a token is regenerated.
export function regenerateConsequence(token) {
  if (token.current) return "Your old token stops working. This browser stays signed in.";
  if (token.role === "runner") return "Its old token stops working, so the runner stops until it has the new one";
  return "Its old token stops working. Whatever uses it needs the new one.";
}

// revokeConsequence says what stops when a token is revoked. A revoked token
// cannot be brought back.
export function revokeConsequence(token) {
  if (token.current) return "This signs you out, and the token can’t be brought back";
  if (token.role === "runner") return "Its runner stops taking jobs, and the token can’t be brought back";
  if (token.scope) return "Its API and MCP access ends, and the token can’t be brought back";
  return "Its sign-ins end, and the token can’t be brought back";
}

// tokenPrefixLabel formats a token's stored prefix for display, or says when a
// legacy token has none.
export function tokenPrefixLabel(prefix) {
  return prefix ? `${prefix}…` : "No prefix";
}

// validateTokenName trims a token name and reports any problem before sending.
export function validateTokenName(value = "") {
  const name = value.trim();
  if (!name) return { name: "", error: "" };
  if (name.includes("/")) return { name, error: "Token names cannot contain /." };
  return { name, error: "" };
}

const dateFormat = new Intl.DateTimeFormat("en-US", { month: "short", day: "numeric", year: "numeric", timeZone: "UTC" });

// dayLabel is a date a person reads, such as "Nov 20, 2026".
export function dayLabel(value) {
  const time = Date.parse(value);
  return Number.isFinite(time) ? dateFormat.format(time) : "";
}

// sentence starts a server message with a capital letter and ends it with a stop.
export const sentence = text => text.charAt(0).toUpperCase() + text.slice(1).replace(/([^.])$/, "$1.");

// resolveSettingsPage is the page a role lands on for a Settings address:
// the one asked for when the role may see it, or the role's default.
export function resolveSettingsPage(page, role = "admin") {
  return visibleSettingsPages(role).some(([name]) => name === page) ? page : defaultSettingsPage(role);
}
