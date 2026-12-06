// Settings → GitHub and Linear as redesigned on the design system (#29): facts
// in description lists, on and off as status badges, and every
// misconfiguration saying what is wrong with a link to the guide that fixes
// it. The screens render against the e2e fixtures, so these tests and the
// screenshots read the same data.
import { readdir, readFile } from "node:fs/promises";
import { expect, test } from "vitest";
import React, { type ComponentType } from "react";
import { JSDOM } from "jsdom";
import { renderToStaticMarkup } from "react-dom/server";
import { fromJson, type JsonValue, type MessageInitShape } from "@bufbuild/protobuf";
import { create, GetGitHubSettingsResponseSchema, GetLinearSettingsResponseSchema, githubSettings, linearSettings, RepositoryAccessSchema } from "./test-fixtures";
import { loadScenario } from "../e2e/fixtures.js";
import { branchProblems, fixes, githubLine, githubWarnings, linearLine, onGitHub, protection, routingNote } from "@/settings/integrations";
import { srcDir } from "./test-files";
import { query, queryAll } from "./test-dom";

const fixture = (scenario: string, path: string): JsonValue => {
  const { body } = loadScenario(scenario).responses[`GET ${path}`];
  if (body === undefined) throw new Error(`${scenario} has no body for ${path}`);
  return body;
};
const github = (scenario: string) => fromJson(GetGitHubSettingsResponseSchema, fixture(scenario, "/api/jidoka.v1.SetupService/GetGitHubSettings"));
const linear = (scenario: string) => fromJson(GetLinearSettingsResponseSchema, fixture(scenario, "/api/jidoka.v1.SetupService/GetLinearSettings"));

async function load() {
  const [connection, issues, branches, turnOn, intake, routing] = await Promise.all([
    import("@/settings/github/connection"),
    import("@/settings/github/issues"),
    import("@/settings/github/branches"),
    import("@/settings/linear/turn-on"),
    import("@/settings/linear/intake"),
    import("@/settings/linear/routing"),
  ]);
  return { ...connection, ...issues, ...branches, ...turnOn, ...intake, ...routing };
}

const access = (init: MessageInitShape<typeof RepositoryAccessSchema>) => create(RepositoryAccessSchema, init);
const render = <Props extends object>(Component: ComponentType<Props>, props: Props) => new JSDOM(renderToStaticMarkup(React.createElement(Component, props))).window.document.body;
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

test("GitHub on the factory fixture: the app, auto-merge on, and the one unprotected branch", async context => {
  const { Branches, Connection, Issues } = await load();
  const settings = github("factory");

  const connection = render(Connection, { settings });
  const facts = queryAll("dt", connection).map(term => term.textContent);
  expect(facts).toStrictEqual(["Handle", "GitHub App", "Auto-merge"]);
  expect(query("[data-slot=description-list]", connection).dataset.layout).toBe("rows");
  expect(connection.textContent).toMatch(/acme-jidoka.*github\.app\.id 918273/);
  const autoMerge = query("[data-slot=status-badge]", connection);
  expect([autoMerge.textContent, autoMerge.dataset.andon]).toStrictEqual(["On", "done"]);
  expect(problemsOf(connection), "nothing is wrong with the connection").toStrictEqual([]);

  const issues = render(Issues, { issues: settings.issues });
  expect([query("header [data-slot=status-badge]", issues).textContent, query("header [data-slot=status-badge]", issues).dataset.andon]).toStrictEqual(["Off", "cancelled"]);
  expect(query("a", issues).getAttribute("href")).toBe(settings.issues?.docs);

  const branches = render(Branches, { repositories: settings.repositories, app: true });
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

test("GitHub set up wrong: each problem says what is wrong and links its fix", async context => {
  const { Branches, Connection, Issues } = await load();
  const settings = github("integrations-misconfigured");

  const connection = render(Connection, { settings });
  expect(problemsOf(connection).map(({ state, fix, href }) => [state, fix, href])).toStrictEqual([["stopped", "Check the app", fixes.appCheck]]);
  expect(query("[data-slot=problem]", connection).textContent).toMatch(/^Jidoka cannot reach the GitHub App: the private key was rejected/);

  const issues = render(Issues, { issues: settings.issues });
  expect(query("header [data-slot=status-badge]", issues).dataset.andon).toBe("done");
  expect(queryAll("dt", issues).map(term => term.textContent)).toStrictEqual(["Trigger label", "In-progress label", "Watched repositories", "Allowed users", "Pipeline", "Poll interval", "Limit"]);
  expect(queryAll('ul[aria-label="Allowed users"] li', issues).map(user => user.textContent)).toStrictEqual(["mlindqvist", "priya-acme"]);
  expect(issues.textContent).toMatch(/Every 1m.*10 jobs an hour/);

  const branches = render(Branches, { repositories: settings.repositories, app: true });
  const row = (repo: string) => query(`[data-branch="${repo}"]`, branches);
  expect(problemsOf(row("acme/web")).map(({ state, fix }) => [state, fix])).toStrictEqual([["attention", "Protect the branch"], ["attention", "Use a login with write access"]]);
  expect([query("[data-slot=status-badge]", row("acme/billing")).textContent, query("[data-slot=status-badge]", row("acme/billing")).dataset.andon]).toStrictEqual(["Can’t check", "stopped"]);
  expect(problemsOf(row("acme/billing")).map(({ state, href }) => [state, href])).toStrictEqual([["stopped", fixes.appInstall]]);
  expect(problemsOf(row("git.acme.dev/ops/deploy")).map(problem => problem.href)).toStrictEqual([fixes.forgejoProtection]);
  expect(problemsOf(row("acme/api"))).toStrictEqual([]);
});

test("GitHub on an empty install: no handle is a problem, the app and auto-merge are off, and no branches is an empty state", async context => {
  const { Branches, Connection } = await load();
  const settings = github("empty");

  const connection = render(Connection, { settings });
  expect(problemsOf(connection).map(({ fix, href }) => [fix, href])).toStrictEqual([["Set github.handle", fixes.handle]]);
  expect(queryAll("[data-slot=status-badge]", connection).map(badge => [badge.textContent, badge.dataset.andon])).toStrictEqual([["Not set", "cancelled"], ["Observe mode", "cancelled"]]);
  expect(query('a[href$="github-app.md#set-it-up"]', connection).textContent.replace(" (opens in a new tab)", "")).toBe("Read how");

  const branches = render(Branches, { repositories: settings.repositories, app: false });
  const empty = query("[data-slot=empty-state]", branches);
  expect(query("h2", empty).textContent).toMatch(/No projects yet/);
  expect(query("a", empty).getAttribute("href")).toBe("#/settings/projects");
  expect(query("a", empty).textContent).toBe("Add a repository");
  expect(empty.querySelector("[data-slot=figure]"), "a screen with facts on it shows no figure").toBe(null);
});

test("Linear on the factory fixture: the intake facts, then projects and teams as tables", async context => {
  const { Intake, Routing } = await load();
  const settings = linear("factory");

  const intake = render(Intake, { linear: settings });
  expect(queryAll("dt", intake).map(term => term.textContent)).toStrictEqual(["App user", "Allowed users", "Pipeline", "Poll interval", "Limit", "Sign-in"]);
  expect(intake.textContent).toMatch(/LINEAR_CLIENT_ID and LINEAR_CLIENT_SECRET.*renews its own access token/);

  const routing = render(Routing, { linear: settings });
  const tables = queryAll("table", routing);
  expect(tables.map(table => table.getAttribute("aria-label"))).toStrictEqual(["Projects", "Teams"]);
  expect(queryAll("tbody tr", tables[0]).map(row => [...row.children].map(cell => cell.textContent))).toStrictEqual([["API Platform", "acme/api"]]);
  expect(queryAll("tbody tr", tables[1]).map(row => [...row.children].map(cell => cell.textContent))).toStrictEqual([["WEB", "acme/web"]]);
  expect(query('[aria-labelledby="teams-title"] h2', routing).textContent).toBe("Teams");
});

test("Linear on with nothing mapped says no issue can start a job, and links the guide that maps them", async context => {
  const { Intake, Routing } = await load();
  const settings = linear("integrations-misconfigured");
  const routing = render(Routing, { linear: settings });
  expect(routing.querySelector("table")).toBe(null);
  const empty = query("[data-slot=empty-state]", routing);
  expect(empty.textContent).toMatch(/No projects or teams are mapped.*so none start a job/);
  expect(query("a", empty).getAttribute("href")).toBe(fixes.linearRouting);
  expect(render(Intake, { linear: settings }).textContent).toMatch(/LINEAR_API_KEY.*A fixed access token/);
});

test("Linear off: the steps that turn it on, then the setup guide", async context => {
  const { TurnOn } = await load();
  const settings = linear("empty");
  const howto = render(TurnOn, { linear: settings });
  expect(query("h2", howto).textContent).toBe("Turn on Linear");
  expect(howto.querySelectorAll("ol > li").length).toBe(4);
  expect(query("ol > li:nth-child(2)", howto).textContent).toMatch(/^Set LINEAR_CLIENT_ID and LINEAR_CLIENT_SECRET where/);
  expect(query("a", howto).getAttribute("href")).toBe(settings.docs);
});

const screenFiles = async () => {
  const folders = ["./settings/github/", "./settings/linear/"];
  const files = (await Promise.all(folders.map(async folder => (await readdir(new URL(folder, srcDir))).map(name => new URL(`${folder}${name}`, srcDir))))).flat();
  return [...files, new URL("./settings/facts.tsx", srcDir), new URL("./settings/panel-skeleton.tsx", srcDir)];
};

test("the screen is drawn from primitives and tokens: no retired class, no raw colour or size", async () => {
  const retired = /^(settings-(?:fact|facts|inline|link|values|warnings|map|howto|section|row|row-main|skeleton|body)|page-note|page-sub|pill(?:-\w+)?|skeleton(?:-\w+)?|form-error|ticket-meta|chart-title|list|empty)$/;
  const banned = [
    [/#[0-9a-f]{3,8}\b/i, "a hex colour"],
    [/\b(?:rgba?|hsla?|oklch|oklab|color-mix)\(/, "a colour function"],
    [/\d(?:px|rem|em)\b/, "a raw length"],
    [/style=\{/, "an inline style"],
  ];
  for (const file of await screenFiles()) {
    const source = (await readFile(file, "utf8")).replace(/\/\/.*$/gm, "").replace(/\/\*[\s\S]*?\*\//g, "");
    for (const [, classes] of source.matchAll(/className="([^"]*)"/g)) {
      for (const name of classes.split(/\s+/)) expect(name, `${file.pathname} uses the retired class ${name}`).not.toMatch(retired);
    }
    for (const [pattern, what] of banned) expect(source, `${file.pathname} has ${what}`).not.toMatch(pattern);
  }
  const files = await screenFiles();
  for (const file of files) expect((await readFile(file, "utf8")).split("\n").length <= 300, `${file.pathname} stays under 300 lines`).toBeTruthy();
});

test("the GitHub and Linear block is gone from styles.css", async () => {
  const css = await readFile(new URL("./styles.css", srcDir), "utf8");
  for (const selector of [".settings-fact", ".settings-facts", ".settings-inline", ".settings-link", ".settings-values", ".settings-warnings", ".settings-map", ".settings-howto", ".skeleton-heading"]) {
    expect(!new RegExp(`${selector.replace(".", "\\.")}\\b(?!-)`).test(css), `${selector} is gone`).toBeTruthy();
  }
});
