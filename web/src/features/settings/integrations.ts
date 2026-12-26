import type { GetGitHubSettingsResponse, GetLinearSettingsResponse, LinearProjectRoute, LinearTeamRoute, RepositoryAccess, SetupCheck } from "@/gen/jidoka/v1/setup_pb";
import { TokenScope, type Token } from "@/gen/jidoka/v1/tokens_pb";
import { sentence } from "@/shared/sentence";
import { isForgeCheck, isProblem } from "@/shared/setup";

export const docs = "https://github.com/LeonBerner/tsune/blob/main/docs/";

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

export type IntegrationState = "connected" | "problem" | "off";

export type Integration = { name: string; kind: string; does: string; state: IntegrationState; detail: string; href: string };

function standing(checks: SetupCheck[]): IntegrationState {
  if (checks.some(isProblem)) return "problem";
  return checks.length && checks.every(check => check.ok) ? "connected" : "off";
}

function found(checks: SetupCheck[], connected: string): string {
  const state = standing(checks);
  if (state === "problem") return checks.find(isProblem)?.detail ?? "";
  return state === "connected" ? connected : "";
}

const isBot = (token: Token) => !token.revokedAt && (token.scope === TokenScope.RUN || token.scope === TokenScope.READ);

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
      href: `${docs}monitoring.md#turn-on-job-traces`,
    },
  ];
}

export function integrationsLine(cards: Pick<Integration, "state">[]): string {
  const connected = cards.filter(card => card.state === "connected").length;
  const problems = cards.filter(card => card.state === "problem").length;
  const line = `${connected} of ${cards.length} connected`;
  return problems ? `${line}, ${problems} ${problems === 1 ? "needs" : "need"} you` : line;
}

export function onGitHub(repository: string): boolean {
  const parts = repository.split("/");
  return parts.length < 3 || parts[0] === "github.com";
}

export type BranchProblem = { state: "stopped" | "attention"; message: string; href: string; fix: string };

// The control plane writes the unprotected-branch warning before the admin
// one. Warnings are shown as written, since one may start with a branch's name.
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

export function protection(repo: Pick<RepositoryAccess, "problem" | "protected">): { state: "stopped" | "done" | "attention"; label: string } {
  if (repo.problem) return { state: "stopped", label: "Can’t check" };
  return repo.protected ? { state: "done", label: "Protected" } : { state: "attention", label: "Not protected" };
}

export function githubWarnings(settings: Pick<GetGitHubSettingsResponse, "repositories"> | undefined): number {
  return (settings?.repositories ?? []).filter(repo => repo.problem || repo.warnings.length).length;
}

export function githubLine(settings: Pick<GetGitHubSettingsResponse, "app" | "repositories">): string {
  const how = settings.app ? "Runs use short-lived tokens from the GitHub App" : "Runs use each runner’s own GH_TOKEN";
  const count = githubWarnings(settings);
  if (!count) return how;
  return `${how}. ${count} ${count === 1 ? "repository needs" : "repositories need"} a look.`;
}

export function linearLine(linear: Pick<GetLinearSettingsResponse, "enabled">): string {
  return linear.enabled ? "Issues assigned to the Jidoka app start jobs" : "Off. Jobs start from the web app, the API and schedules.";
}

export function routingNote(kind: "projects" | "teams", { projects, teams }: { projects: LinearProjectRoute[]; teams: LinearTeamRoute[] }): string {
  if (kind === "projects") {
    return teams.length ? "An issue works in its project’s repository. Project mappings take precedence over team mappings." : "An issue works in its project’s repository. Issues from other projects are ignored.";
  }
  return projects.length ? "An issue whose project is not mapped above works in its team’s repository. Issues matching neither are ignored." : "An issue works in its team’s repository. Issues from other teams are ignored.";
}
