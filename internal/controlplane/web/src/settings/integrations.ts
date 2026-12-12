import type { GetGitHubSettingsResponse, GetLinearSettingsResponse, LinearProjectRoute, LinearTeamRoute, RepositoryAccess, SetupCheck } from "../gen/jidoka/v1/setup_pb";
import { TokenScope, type Token } from "../gen/jidoka/v1/tokens_pb";
import { sentence } from "../settings";
import { isForgeCheck, isProblem } from "../setup";

// What Integrations says of each integration, what the GitHub and Linear
// pages under it say is wrong, and the guide that fixes each. The control
// plane reports facts and warnings; this decides how each integration stands
// and which guide each problem points at, so every misconfiguration on screen
// links to its fix.

// docs is where the guides live.
export const docs = "https://github.com/LeonBerner/jidoka/blob/main/docs/";

// fixes are the guides a problem on the GitHub or Linear page points at.
export const fixes = {
  handle: `${docs}configuration.md#control-plane-configyaml`,
  app: `${docs}github-app.md#set-it-up`,
  appCheck: `${docs}github-app.md#5-check-it-works`,
  appInstall: `${docs}github-app.md#3-install-it-on-your-repositories`,
  token: `${docs}credentials.md#github-token-scopes`,
  forgejo: `${docs}forgejo.md#3-configure-it`,
  forgejoBot: `${docs}forgejo.md#1-make-a-bot-account`,
  githubIssues: `${docs}github-issues.md#set-it-up`,
  linear: `${docs}linear.md#set-it-up`,
  linearRouting: `${docs}linear.md#which-repository-a-job-runs-in`,
  githubProtection: "https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-protected-branches/managing-a-branch-protection-rule",
  forgejoProtection: "https://forgejo.org/docs/latest/user/protection/",
};

// IntegrationState is how an integration stands: connected, set up but
// failing, or not set up. Only one that is not set up is turned on.
export type IntegrationState = "connected" | "problem" | "off";

// Integration is one card on Integrations: what it is, what it does, how it
// stands, what Jidoka found, and the page or guide its Manage or Turn on opens.
export type Integration = { name: string; kind: string; does: string; state: IntegrationState; detail: string; href: string };

// standing is how one integration's checks stand: a problem when one found
// something, connected when there are some and every one passed, and off
// otherwise, as an optional check that fails is a feature that is off.
function standing(checks: SetupCheck[]): IntegrationState {
  if (checks.some(isProblem)) return "problem";
  return checks.length && checks.every(check => check.ok) ? "connected" : "off";
}

// found is what an integration's card says Jidoka found: what is wrong when
// something is, or what it found when connected.
function found(checks: SetupCheck[], connected: string): string {
  const state = standing(checks);
  if (state === "problem") return checks.find(isProblem)?.detail ?? "";
  return state === "connected" ? connected : "";
}

// isBot is an active token scoped to run or read jobs over MCP and the API.
const isBot = (token: Token) => !token.revokedAt && (token.scope === TokenScope.RUN || token.scope === TokenScope.READ);

// integrations are the cards on Integrations, in order, from the setup checks
// and the tokens. GitHub and Linear open their pages under Integrations.
// Forgejo and OpenTelemetry are set in config.yaml, so theirs open the guide.
// MCP is always served; a bot connects with a token of its own, so it is
// connected once one has one, and its card opens Tokens.
export function integrations({ checks = [], tokens = [] }: { checks?: SetupCheck[]; tokens?: Token[] }): Integration[] {
  const named = (name: string) => checks.filter(check => check.name === name);
  const github = named("GitHub");
  const forges = checks.filter(isForgeCheck);
  const linear = named("Linear");
  const traces = named("OpenTelemetry");
  const bots = tokens.filter(isBot).length;
  return [
    {
      name: "GitHub",
      kind: "Forge and tracker",
      does: "Opens and merges pull requests, and starts jobs from labeled issues",
      state: standing(github),
      detail: found(github, github[0]?.detail ?? ""),
      href: "#/settings/integrations/github",
    },
    {
      name: "Forgejo",
      kind: "Forge and tracker",
      does: "Opens and merges pull requests on a Forgejo server of your own, and starts jobs from its issues",
      state: standing(forges),
      detail: found(forges, forges.map(check => check.name).join(", ")),
      href: `${docs}forgejo.md#set-it-up`,
    },
    {
      name: "Linear",
      kind: "Tracker",
      does: "Starts a job from each issue assigned to the Jidoka app",
      state: standing(linear),
      detail: "",
      href: "#/settings/integrations/linear",
    },
    {
      name: "MCP",
      kind: "Bots and assistants",
      does: "Lets a bot or an assistant list, start and read jobs with a token of its own",
      state: bots ? "connected" : "off",
      detail: bots ? `${bots} bot ${bots === 1 ? "token" : "tokens"}` : "",
      href: "#/settings/tokens",
    },
    {
      name: "OpenTelemetry",
      kind: "Traces",
      does: "Sends each job to your collector as one trace",
      state: standing(traces),
      detail: "",
      href: `${docs}configuration.md#job-traces`,
    },
  ];
}

// integrationsLine says how many integrations are connected, and how many
// need a person.
export function integrationsLine(cards: Pick<Integration, "state">[]): string {
  const connected = cards.filter(card => card.state === "connected").length;
  const problems = cards.filter(card => card.state === "problem").length;
  const line = `${connected} of ${cards.length} connected`;
  return problems ? `${line}, ${problems} ${problems === 1 ? "needs" : "need"} you` : line;
}

// onGitHub is true for owner/name and github.com/owner/name; host/owner/name
// on any other host is a Forgejo.
export function onGitHub(repository: string): boolean {
  const parts = repository.split("/");
  return parts.length < 3 || parts[0] === "github.com";
}

// A BranchProblem is one thing wrong with a default branch, and the guide that
// fixes it.
export type BranchProblem = { state: "stopped" | "attention"; message: string; href: string; fix: string };

// branchProblems lists what is wrong with one project's default branch, each
// with the guide that fixes it. A repository Jidoka could not read has only
// that. The control plane writes the unprotected-branch warning before the
// admin one; any warning it adds later points at the token guide. Warnings
// are shown as written, since one may start with a branch's name.
export function branchProblems(repo: Pick<RepositoryAccess, "repository" | "problem" | "warnings" | "protected" | "admin">, { app = false } = {}): BranchProblem[] {
  const github = onGitHub(repo.repository);
  if (repo.problem) {
    const [href, fix] = !github ? [fixes.forgejo, "Check the Forgejo set-up"] : app ? [fixes.appInstall, "Install the GitHub App on it"] : [fixes.token, "Check the token’s scopes"];
    return [{ state: "stopped", message: sentence(repo.problem), href, fix }];
  }
  const warnings = [...repo.warnings];
  const problems: BranchProblem[] = [];
  if (!repo.protected && warnings.length) {
    problems.push({ state: "attention", message: warnings.shift()!, href: github ? fixes.githubProtection : fixes.forgejoProtection, fix: "Protect the branch" });
  }
  if (repo.admin && warnings.length) {
    problems.push({ state: "attention", message: warnings.shift()!, href: github ? fixes.token : fixes.forgejoBot, fix: "Use a login with write access" });
  }
  for (const message of warnings) problems.push({ state: "attention", message, href: fixes.token, fix: "Read how" });
  return problems;
}

// protection is the badge a project's default branch shows: protected,
// not protected, or not known because Jidoka could not read the repository.
export function protection(repo: Pick<RepositoryAccess, "problem" | "protected">): { state: "stopped" | "done" | "attention"; label: string } {
  if (repo.problem) return { state: "stopped", label: "Can’t check" };
  return repo.protected ? { state: "done", label: "Protected" } : { state: "attention", label: "Not protected" };
}

// githubWarnings counts the repositories with a warning or a problem.
export function githubWarnings(settings: Pick<GetGitHubSettingsResponse, "repositories"> | undefined): number {
  return (settings?.repositories ?? []).filter(repo => repo.problem || repo.warnings.length).length;
}

// githubLine says how runs reach GitHub, and how many repositories need a
// look. One sentence ends without a stop; two keep theirs.
export function githubLine(settings: Pick<GetGitHubSettingsResponse, "app" | "repositories">): string {
  const how = settings.app ? "Runs use short-lived tokens from the GitHub App" : "Runs use each runner’s own GH_TOKEN";
  const count = githubWarnings(settings);
  if (!count) return how;
  return `${how}. ${count} ${count === 1 ? "repository needs" : "repositories need"} a look.`;
}

// linearLine says where Linear jobs come from, or that they don't.
export function linearLine(linear: Pick<GetLinearSettingsResponse, "enabled">): string {
  return linear.enabled ? "Issues assigned to the Jidoka app start jobs" : "Off. Jobs start from the web app, the API and schedules.";
}

// routingNote says how an issue finds its repository, given what is mapped.
export function routingNote(kind: "projects" | "teams", { projects, teams }: { projects: LinearProjectRoute[]; teams: LinearTeamRoute[] }): string {
  if (kind === "projects") {
    return teams.length ? "An issue works in its project’s repository. Project mappings take precedence over team mappings." : "An issue works in its project’s repository. Issues from other projects are ignored.";
  }
  return projects.length ? "An issue whose project is not mapped above works in its team’s repository. Issues matching neither are ignored." : "An issue works in its team’s repository. Issues from other teams are ignored.";
}
