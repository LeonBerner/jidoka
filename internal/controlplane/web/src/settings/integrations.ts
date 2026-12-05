import type { GetGitHubSettingsResponse, GetLinearSettingsResponse, LinearProjectRoute, LinearTeamRoute, RepositoryAccess } from "../gen/jidoka/v1/setup_pb";
import { sentence } from "../settings";

// What the GitHub and Linear Settings pages say is wrong, and the page that
// fixes each. The control plane reports facts and warnings; this decides which
// guide each one points at, so every misconfiguration on screen links to its fix.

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
