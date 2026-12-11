// Settings → Integrations, and the GitHub and Linear pages under it, as
// redesigned on the design system (#29, #284): a card per integration that
// says how it stands, facts in description lists, on and off as status
// badges, and every misconfiguration saying what is wrong with a link to the
// guide that fixes it. The screens render against the e2e fixtures, so these
// tests and the screenshots read the same data.
import { expect, test } from "vitest";
import React from "react";
import { fromJson, type JsonValue, type MessageInitShape } from "@bufbuild/protobuf";
import { create, GetGitHubSettingsResponseSchema, GetLinearSettingsResponseSchema, GetSetupResponseSchema, githubSettings, linearSettings, RepositoryAccessSchema } from "./test-fixtures";
import { ListTokensResponseSchema } from "@/gen/jidoka/v1/tokens_pb";
import { loadScenario } from "../e2e/fixtures.js";
import { branchProblems, fixes, githubLine, githubWarnings, integrations, integrationsLine, linearLine, onGitHub, protection, routingNote } from "@/settings/integrations";
import { appStyles, scanned } from "./test-files";
import { markup, query, queryAll } from "./test-dom";
import { Branches } from "@/settings/github/branches";
import { Connection } from "@/settings/github/connection";
import { Issues } from "@/settings/github/issues";
import { Intake } from "@/settings/linear/intake";
import { Routing } from "@/settings/linear/routing";
import { TurnOn } from "@/settings/linear/turn-on";

const fixture = (scenario: string, path: string): JsonValue => {
  const { body } = loadScenario(scenario).responses[`GET ${path}`];
  if (body === undefined) throw new Error(`${scenario} has no body for ${path}`);
  return body;
};
const github = (scenario: string) => fromJson(GetGitHubSettingsResponseSchema, fixture(scenario, "/api/jidoka.v1.SetupService/GetGitHubSettings"));
const linear = (scenario: string) => fromJson(GetLinearSettingsResponseSchema, fixture(scenario, "/api/jidoka.v1.SetupService/GetLinearSettings"));

const cardsOf = (scenario: string) => integrations({
  checks: fromJson(GetSetupResponseSchema, fixture(scenario, "/api/jidoka.v1.SetupService/GetSetup")).setup?.checks,
  tokens: fromJson(ListTokensResponseSchema, fixture(scenario, "/api/jidoka.v1.TokenService/ListTokens")).tokens,
});
const standings = (scenario: string) => cardsOf(scenario).map(card => [card.name, card.state, card.detail]);

test("Integrations has a card for GitHub, Forgejo, Linear, MCP and OpenTelemetry, each read from the setup and the tokens", () => {
  expect(standings("factory")).toStrictEqual([
    ["GitHub", "connected", "Connected as acme-jidoka."],
    ["Forgejo", "connected", "git.acme.dev"],
    ["Linear", "connected", ""],
    ["MCP", "connected", "2 bot tokens"],
    ["OpenTelemetry", "off", ""],
  ]);
  expect(integrationsLine(cardsOf("factory"))).toBe("4 of 5 connected");
});

test("a new install has GitHub to fix and the rest to turn on, and a person's token is no bot", () => {
  expect(standings("empty")).toStrictEqual([
    ["GitHub", "problem", "Neither a GitHub App nor GH_TOKEN is configured."],
    ["Forgejo", "off", ""],
    ["Linear", "off", ""],
    ["MCP", "off", ""],
    ["OpenTelemetry", "off", ""],
  ]);
  expect(integrationsLine(cardsOf("empty"))).toBe("0 of 5 connected, 1 needs you");
});

test("an integration whose check fails says what is wrong, and a revoked bot token connects nothing", () => {
  expect(standings("integrations-misconfigured").filter(([, state]) => state === "problem")).toStrictEqual([
    ["GitHub", "problem", "Jidoka cannot reach the GitHub App: the private key was rejected: 401 A JSON web token could not be decoded"],
    ["Forgejo", "problem", "Jidoka cannot sign in to git.acme.dev: 401 Unauthorized"],
  ]);
  const revoked = integrations({ tokens: fromJson(ListTokensResponseSchema, { tokens: [{ name: "grafana", role: "TOKEN_ROLE_OPERATOR", scope: "TOKEN_SCOPE_READ", revokedAt: "2026-05-01T00:00:00Z" }] }).tokens });
  expect(revoked.find(card => card.name === "MCP")?.state).toBe("off");
});

test("Manage and Turn on open the integration's page, or the guide to the setting that configures it", () => {
  expect(cardsOf("factory").map(card => [card.name, card.href])).toStrictEqual([
    ["GitHub", "#/settings/integrations/github"],
    ["Forgejo", "https://github.com/LeonBerner/jidoka/blob/main/docs/forgejo.md#set-it-up"],
    ["Linear", "#/settings/integrations/linear"],
    ["MCP", "#/settings/tokens"],
    ["OpenTelemetry", "https://github.com/LeonBerner/jidoka/blob/main/docs/configuration.md#job-traces"],
  ]);
});

const access = (init: MessageInitShape<typeof RepositoryAccessSchema>) => create(RepositoryAccessSchema, init);
const linkText = (link: Element) => link.textContent.replace(" (opens in a new tab)", "");
const problemsOf = (element: ParentNode) => queryAll("[data-slot=problem]", element).map(problem => ({
  state: problem.dataset.andon,
  text: problem.textContent,
  fix: linkText(query("a", problem)),
  href: query("a", problem).getAttribute("href"),
}));

test("a repository with a warning or a problem counts once", () => {
  expect(githubWarnings(githubSettings({ repositories: [{ warnings: [] }, { warnings: ["a", "b"] }, { warnings: [], problem: "x" }] }))).toBe(2);
  expect(githubWarnings(undefined)).toBe(0);
});

test("the GitHub line says how runs reach GitHub, as one sentence without a stop or two with theirs", () => {
  expect(githubLine(githubSettings({ repositories: [] }))).toBe("Runs use each runner’s own GH_TOKEN");
  expect(githubLine(githubSettings({ app: { id: 1n }, repositories: [] }))).toBe("Runs use short-lived tokens from the GitHub App");
  expect(githubLine(githubSettings({ app: { id: 1n }, repositories: [{ warnings: ["x"] }] }))).toBe("Runs use short-lived tokens from the GitHub App. 1 repository needs a look.");
  expect(githubLine(githubSettings({ repositories: [{ warnings: ["x"] }, { warnings: [], problem: "y" }] }))).toBe("Runs use each runner’s own GH_TOKEN. 2 repositories need a look.");
});

test("a repository is on GitHub unless another host leads its name", () => {
  expect(onGitHub("acme/api")).toBe(true);
  expect(onGitHub("github.com/acme/api")).toBe(true);
  expect(onGitHub("git.acme.dev/ops/deploy")).toBe(false);
});

test("each thing wrong with a branch points at the guide that fixes it", () => {
  const unprotected = { repository: "acme/web", protected: false, admin: true, warnings: ["main has no branch protection.", "The login is an admin here."] };
  expect(branchProblems(access(unprotected)).map(({ state, href, fix }) => [state, href, fix])).toStrictEqual([
    ["attention", fixes.githubProtection, "Protect the branch"],
    ["attention", fixes.token, "Use a login with write access"],
  ]);
  const forgejo = { ...unprotected, repository: "git.acme.dev/ops/deploy" };
  expect(branchProblems(access(forgejo)).map(problem => problem.href)).toStrictEqual([fixes.forgejoProtection, fixes.forgejoBot]);
  expect(branchProblems(access({ repository: "acme/api", protected: true, admin: false, warnings: [] })), "a protected branch has nothing wrong").toStrictEqual([]);
  expect(branchProblems(access({ repository: "acme/api", protected: true, admin: false, warnings: ["Something new."] })).map(problem => problem.fix), "a warning the page does not know still links a guide").toStrictEqual(["Read how"]);

  const unreadable = { repository: "acme/billing", protected: false, admin: false, warnings: [], problem: "Jidoka could not read this repository from GitHub: 404" };
  expect(branchProblems(access(unreadable), { app: true }).map(({ state, href }) => [state, href])).toStrictEqual([["stopped", fixes.appInstall]]);
  expect(branchProblems(access(unreadable)).map(problem => problem.href), "without the app, the token's scopes").toStrictEqual([fixes.token]);
  expect(branchProblems(access({ ...unreadable, repository: "git.acme.dev/ops/deploy" })).map(problem => problem.href)).toStrictEqual([fixes.forgejo]);
});

test("a branch's protection is a state: protected is done, not protected needs someone, unreadable has stopped", () => {
  expect(protection(access({ protected: true }))).toStrictEqual({ state: "done", label: "Protected" });
  expect(protection(access({ protected: false }))).toStrictEqual({ state: "attention", label: "Not protected" });
  expect(protection(access({ protected: false, problem: "x" }))).toStrictEqual({ state: "stopped", label: "Can’t check" });
});

test("the Linear line and the routing notes say how an issue finds its repository", () => {
  expect(linearLine(linearSettings({ enabled: true }))).toBe("Issues assigned to the Jidoka app start jobs");
  expect(linearLine(linearSettings({ enabled: false }))).toBe("Off. Jobs start from the web app, the API and schedules.");
  expect(routingNote("projects", linearSettings({ projects: [{}], teams: [{}] }))).toMatch(/take precedence over team mappings/);
  expect(routingNote("projects", linearSettings({ projects: [{}], teams: [] }))).toMatch(/Issues from other projects are ignored/);
  expect(routingNote("teams", linearSettings({ projects: [{}], teams: [{}] }))).toMatch(/not mapped above/);
  expect(routingNote("teams", linearSettings({ projects: [], teams: [{}] }))).toMatch(/Issues from other teams are ignored/);
});

test("GitHub on the factory fixture: the app, auto-merge on, and the one unprotected branch", () => {
  const settings = github("factory");

  const connection = markup(React.createElement(Connection, { settings }));
  const facts = queryAll("dt", connection).map(term => term.textContent);
  expect(facts).toStrictEqual(["Handle", "GitHub App", "Auto-merge"]);
  expect(query("[data-slot=description-list]", connection).dataset.layout).toBe("rows");
  expect(connection.textContent).toMatch(/acme-jidoka.*github\.app\.id 918273/);
  const autoMerge = query("[data-slot=status-badge]", connection);
  expect([autoMerge.textContent, autoMerge.dataset.andon]).toStrictEqual(["On", "done"]);
  expect(problemsOf(connection), "nothing is wrong with the connection").toStrictEqual([]);

  const issues = markup(React.createElement(Issues, { issues: settings.issues }));
  expect([query("header [data-slot=status-badge]", issues).textContent, query("header [data-slot=status-badge]", issues).dataset.andon]).toStrictEqual(["Off", "cancelled"]);
  expect(query("a", issues).getAttribute("href")).toBe(settings.issues?.docs);

  const branches = markup(React.createElement(Branches, { repositories: settings.repositories, app: true }));
  expect(query("table", branches).getAttribute("aria-label")).toBe("Default branches");
  expect(queryAll("thead th", branches).map(head => head.textContent)).toStrictEqual(["Repository", "Default branch", "Protection"]);
  expect(queryAll("[data-branch]", branches).map(row => [row.dataset.branch, query("[data-slot=status-badge]", row).textContent])).toStrictEqual([
    ["acme/api", "Protected"],
    ["acme/web", "Protected"],
    ["acme/docs", "Not protected"],
  ]);
  expect(problemsOf(query('[data-branch="acme/docs"]', branches))).toStrictEqual([{
    state: "attention",
    text: "main has no branch protection, and auto-merge is on, so a job can merge its own pull request with no checks. Protect the branch (opens in a new tab)",
    fix: "Protect the branch",
    href: fixes.githubProtection,
  }]);
});

test("GitHub set up wrong: each problem says what is wrong and links its fix", () => {
  const settings = github("integrations-misconfigured");

  const connection = markup(React.createElement(Connection, { settings }));
  expect(problemsOf(connection).map(({ state, fix, href }) => [state, fix, href])).toStrictEqual([["stopped", "Check the app", fixes.appCheck]]);
  expect(query("[data-slot=problem]", connection).textContent).toMatch(/^Jidoka cannot reach the GitHub App: the private key was rejected/);

  const issues = markup(React.createElement(Issues, { issues: settings.issues }));
  expect(query("header [data-slot=status-badge]", issues).dataset.andon).toBe("done");
  expect(queryAll("dt", issues).map(term => term.textContent)).toStrictEqual(["Trigger label", "In-progress label", "Watched repositories", "Allowed users", "Pipeline", "Poll interval", "Limit"]);
  expect(queryAll('ul[aria-label="Allowed users"] li', issues).map(user => user.textContent)).toStrictEqual(["mlindqvist", "priya-acme"]);
  expect(issues.textContent).toMatch(/Every 1m.*10 jobs an hour/);

  const branches = markup(React.createElement(Branches, { repositories: settings.repositories, app: true }));
  const row = (repo: string) => query(`[data-branch="${repo}"]`, branches);
  expect(problemsOf(row("acme/web")).map(({ state, fix }) => [state, fix])).toStrictEqual([["attention", "Protect the branch"], ["attention", "Use a login with write access"]]);
  expect([query("[data-slot=status-badge]", row("acme/billing")).textContent, query("[data-slot=status-badge]", row("acme/billing")).dataset.andon]).toStrictEqual(["Can’t check", "stopped"]);
  expect(problemsOf(row("acme/billing")).map(({ state, href }) => [state, href])).toStrictEqual([["stopped", fixes.appInstall]]);
  expect(problemsOf(row("git.acme.dev/ops/deploy")).map(problem => problem.href)).toStrictEqual([fixes.forgejoProtection]);
  expect(problemsOf(row("acme/api"))).toStrictEqual([]);
});

test("GitHub on an empty install: no handle is a problem, the app and auto-merge are off, and no branches is an empty state", () => {
  const settings = github("empty");

  const connection = markup(React.createElement(Connection, { settings }));
  expect(problemsOf(connection).map(({ fix, href }) => [fix, href])).toStrictEqual([["Set github.handle", fixes.handle]]);
  expect(queryAll("[data-slot=status-badge]", connection).map(badge => [badge.textContent, badge.dataset.andon])).toStrictEqual([["Not set", "cancelled"], ["Observe mode", "cancelled"]]);
  expect(query('a[href$="github-app.md#set-it-up"]', connection).textContent.replace(" (opens in a new tab)", "")).toBe("Read how");

  const branches = markup(React.createElement(Branches, { repositories: settings.repositories, app: false }));
  const empty = query("[data-slot=empty-state]", branches);
  expect(query("h2", empty).textContent).toMatch(/No projects yet/);
  expect(query("a", empty).getAttribute("href")).toBe("#/settings/projects");
  expect(query("a", empty).textContent).toBe("Add a repository");
  expect(empty.querySelector("[data-slot=figure]"), "a screen with facts on it shows no figure").toBe(null);
});

test("Linear on the factory fixture: the intake facts, then projects and teams as tables", () => {
  const settings = linear("factory");

  const intake = markup(React.createElement(Intake, { linear: settings }));
  expect(queryAll("dt", intake).map(term => term.textContent)).toStrictEqual(["App user", "Allowed users", "Pipeline", "Poll interval", "Limit", "Sign-in"]);
  expect(intake.textContent).toMatch(/LINEAR_CLIENT_ID and LINEAR_CLIENT_SECRET.*renews its own access token/);

  const routing = markup(React.createElement(Routing, { linear: settings }));
  const tables = queryAll("table", routing);
  expect(tables.map(table => table.getAttribute("aria-label"))).toStrictEqual(["Projects", "Teams"]);
  expect(queryAll("tbody tr", tables[0]).map(row => [...row.children].map(cell => cell.textContent))).toStrictEqual([["API Platform", "acme/api"]]);
  expect(queryAll("tbody tr", tables[1]).map(row => [...row.children].map(cell => cell.textContent))).toStrictEqual([["WEB", "acme/web"]]);
  expect(query('[aria-labelledby="teams-title"] h2', routing).textContent).toBe("Teams");
});

test("Linear on with nothing mapped says no issue can start a job, and links the guide that maps them", () => {
  const settings = linear("integrations-misconfigured");
  const routing = markup(React.createElement(Routing, { linear: settings }));
  expect(routing.querySelector("table")).toBe(null);
  const empty = query("[data-slot=empty-state]", routing);
  expect(empty.textContent).toMatch(/No projects or teams are mapped.*so none start a job/);
  expect(query("a", empty).getAttribute("href")).toBe(fixes.linearRouting);
  expect(markup(React.createElement(Intake, { linear: settings })).textContent).toMatch(/LINEAR_API_KEY.*A fixed access token/);
});

test("Linear off: the steps that turn it on, then the setup guide", () => {
  const settings = linear("empty");
  const howto = markup(React.createElement(TurnOn, { linear: settings }));
  expect(query("h2", howto).textContent).toBe("Turn on Linear");
  expect(howto.querySelectorAll("ol > li").length).toBe(4);
  expect(query("ol > li:nth-child(2)", howto).textContent).toMatch(/^Set LINEAR_CLIENT_ID and LINEAR_CLIENT_SECRET where/);
  expect(query("a", howto).getAttribute("href")).toBe(settings.docs);
});

const screens = () => scanned(import.meta.glob<string>(["./settings/github/*", "./settings/linear/*", "./settings/integrations-page.tsx", "./settings/facts.tsx", "./settings/panel-skeleton.tsx"], { query: "?raw", import: "default", eager: true }),
  "./settings/github/", "./settings/linear/", "./settings/integrations-page.tsx", "./settings/facts.tsx", "./settings/panel-skeleton.tsx");

test("the screen is drawn from primitives and tokens: no retired class, no raw colour or size", () => {
  const retired = /^(settings-(?:fact|facts|inline|link|values|warnings|map|howto|section|row|row-main|skeleton|body)|page-note|page-sub|pill(?:-\w+)?|skeleton(?:-\w+)?|form-error|chart-title|list|empty)$/;
  const banned = [
    [/#[0-9a-f]{3,8}\b/i, "a hex colour"],
    [/\b(?:rgba?|hsla?|oklch|oklab|color-mix)\(/, "a colour function"],
    [/\d(?:px|rem|em)\b/, "a raw length"],
    [/style=\{/, "an inline style"],
  ];
  for (const [file, code] of screens()) {
    const source = code.replace(/\/\/.*$/gm, "").replace(/\/\*[\s\S]*?\*\//g, "");
    for (const [, classes] of source.matchAll(/className="([^"]*)"/g)) {
      for (const name of classes.split(/\s+/)) expect(name, `${file} uses the retired class ${name}`).not.toMatch(retired);
    }
    for (const [pattern, what] of banned) expect(source, `${file} has ${what}`).not.toMatch(pattern);
  }
  for (const [file, code] of screens()) expect(code.split("\n").length <= 300, `${file} stays under 300 lines`).toBeTruthy();
});

test("the GitHub and Linear block is gone from styles.css", () => {
  for (const selector of [".settings-fact", ".settings-facts", ".settings-inline", ".settings-link", ".settings-values", ".settings-warnings", ".settings-map", ".settings-howto", ".skeleton-heading"]) {
    expect(!new RegExp(`${selector.replace(".", "\\.")}\\b(?!-)`).test(appStyles), `${selector} is gone`).toBeTruthy();
  }
});
