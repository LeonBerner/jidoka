// Settings → GitHub and Linear as redesigned on the design system (#29): facts
// in description lists, on and off as status badges, and every
// misconfiguration saying what is wrong with a link to the guide that fixes
// it. The screens render against the e2e fixtures, so these tests and the
// screenshots read the same data.
import assert from "node:assert/strict";
import { readdir, readFile } from "node:fs/promises";
import test from "node:test";
import React from "react";
import { JSDOM } from "jsdom";
import { renderToStaticMarkup } from "react-dom/server";
import { fromJson } from "@bufbuild/protobuf";
import { contract } from "./test-fixtures.js";
import { testVite } from "./test-vite.js";
import { loadScenario } from "../e2e/fixtures.js";
const { GetGitHubSettingsResponseSchema, GetLinearSettingsResponseSchema } = await contract();
const { branchProblems, fixes, githubLine, githubWarnings, linearLine, onGitHub, protection, routingNote } = await (await testVite()).ssrLoadModule("/src/settings/integrations.ts");

const fixture = (scenario, path) => loadScenario(scenario).responses[`GET ${path}`].body;
const github = scenario => fromJson(GetGitHubSettingsResponseSchema, fixture(scenario, "/api/jidoka.v1.SetupService/GetGitHubSettings"));
const linear = scenario => fromJson(GetLinearSettingsResponseSchema, fixture(scenario, "/api/jidoka.v1.SetupService/GetLinearSettings"));

async function load(context) {
  const server = await testVite();
  const modules = await Promise.all([
    "/src/settings/github/connection.tsx",
    "/src/settings/github/issues.tsx",
    "/src/settings/github/branches.tsx",
    "/src/settings/linear/turn-on.tsx",
    "/src/settings/linear/intake.tsx",
    "/src/settings/linear/routing.tsx",
  ].map(path => server.ssrLoadModule(path)));
  return Object.assign({}, ...modules);
}

const render = (Component, props) => new JSDOM(renderToStaticMarkup(React.createElement(Component, props))).window.document.body;
const linkText = link => link.textContent.replace(" (opens in a new tab)", "");
const problemsOf = element => [...element.querySelectorAll("[data-slot=problem]")].map(problem => ({
  state: problem.dataset.andon,
  text: problem.textContent,
  fix: linkText(problem.querySelector("a")),
  href: problem.querySelector("a").getAttribute("href"),
}));

test("a repository with a warning or a problem counts once", () => {
  assert.equal(githubWarnings({ repositories: [{ warnings: [] }, { warnings: ["a", "b"] }, { warnings: [], problem: "x" }] }), 2);
  assert.equal(githubWarnings(null), 0);
});

test("the GitHub line says how runs reach GitHub, as one sentence without a stop or two with theirs", () => {
  assert.equal(githubLine({ repositories: [] }), "Runs use each runner’s own GH_TOKEN");
  assert.equal(githubLine({ app: { id: 1 }, repositories: [] }), "Runs use short-lived tokens from the GitHub App");
  assert.equal(githubLine({ app: { id: 1 }, repositories: [{ warnings: ["x"] }] }), "Runs use short-lived tokens from the GitHub App. 1 repository needs a look.");
  assert.equal(githubLine({ repositories: [{ warnings: ["x"] }, { warnings: [], problem: "y" }] }), "Runs use each runner’s own GH_TOKEN. 2 repositories need a look.");
});

test("a repository is on GitHub unless another host leads its name", () => {
  assert.equal(onGitHub("acme/api"), true);
  assert.equal(onGitHub("github.com/acme/api"), true);
  assert.equal(onGitHub("git.acme.dev/ops/deploy"), false);
});

test("each thing wrong with a branch points at the guide that fixes it", () => {
  const unprotected = { repository: "acme/web", protected: false, admin: true, warnings: ["main has no branch protection.", "The login is an admin here."] };
  assert.deepEqual(branchProblems(unprotected).map(({ state, href, fix }) => [state, href, fix]), [
    ["attention", fixes.githubProtection, "Protect the branch"],
    ["attention", fixes.token, "Use a login with write access"],
  ]);
  const forgejo = { ...unprotected, repository: "git.acme.dev/ops/deploy" };
  assert.deepEqual(branchProblems(forgejo).map(problem => problem.href), [fixes.forgejoProtection, fixes.forgejoBot]);
  assert.deepEqual(branchProblems({ repository: "acme/api", protected: true, admin: false, warnings: [] }), [], "a protected branch has nothing wrong");
  assert.deepEqual(branchProblems({ repository: "acme/api", protected: true, admin: false, warnings: ["Something new."] }).map(problem => problem.fix), ["Read how"], "a warning the page does not know still links a guide");

  const unreadable = { repository: "acme/billing", protected: false, admin: false, warnings: [], problem: "Jidoka could not read this repository from GitHub: 404" };
  assert.deepEqual(branchProblems(unreadable, { app: true }).map(({ state, href }) => [state, href]), [["stopped", fixes.appInstall]]);
  assert.deepEqual(branchProblems(unreadable).map(problem => problem.href), [fixes.token], "without the app, the token's scopes");
  assert.deepEqual(branchProblems({ ...unreadable, repository: "git.acme.dev/ops/deploy" }).map(problem => problem.href), [fixes.forgejo]);
});

test("a branch's protection is a state: protected is done, not protected needs someone, unreadable has stopped", () => {
  assert.deepEqual(protection({ protected: true }), { state: "done", label: "Protected" });
  assert.deepEqual(protection({ protected: false }), { state: "attention", label: "Not protected" });
  assert.deepEqual(protection({ protected: false, problem: "x" }), { state: "stopped", label: "Can’t check" });
});

test("the Linear line and the routing notes say how an issue finds its repository", () => {
  assert.equal(linearLine({ enabled: true }), "Issues assigned to the Jidoka app start jobs");
  assert.equal(linearLine({ enabled: false }), "Off. Jobs start from the web app, the API and schedules.");
  assert.match(routingNote("projects", { projects: [1], teams: [1] }), /take precedence over team mappings/);
  assert.match(routingNote("projects", { projects: [1], teams: [] }), /Issues from other projects are ignored/);
  assert.match(routingNote("teams", { projects: [1], teams: [1] }), /not mapped above/);
  assert.match(routingNote("teams", { projects: [], teams: [1] }), /Issues from other teams are ignored/);
});

test("GitHub on the factory fixture: the app, auto-merge on, and the one unprotected branch", async context => {
  const { Branches, Connection, Issues } = await load(context);
  const settings = github("factory");

  const connection = render(Connection, { settings });
  const facts = [...connection.querySelectorAll("dt")].map(term => term.textContent);
  assert.deepEqual(facts, ["Handle", "GitHub App", "Auto-merge"]);
  assert.equal(connection.querySelector("[data-slot=description-list]").dataset.layout, "rows");
  assert.match(connection.textContent, /acme-jidoka.*github\.app\.id 918273/);
  const autoMerge = connection.querySelector("[data-slot=status-badge]");
  assert.deepEqual([autoMerge.textContent, autoMerge.dataset.andon], ["On", "done"]);
  assert.deepEqual(problemsOf(connection), [], "nothing is wrong with the connection");

  const issues = render(Issues, { issues: settings.issues });
  assert.deepEqual([issues.querySelector("header [data-slot=status-badge]").textContent, issues.querySelector("header [data-slot=status-badge]").dataset.andon], ["Off", "cancelled"]);
  assert.equal(issues.querySelector("a").getAttribute("href"), settings.issues.docs);

  const branches = render(Branches, { repositories: settings.repositories, app: true });
  assert.equal(branches.querySelector("table").getAttribute("aria-label"), "Default branches");
  assert.deepEqual([...branches.querySelectorAll("thead th")].map(head => head.textContent), ["Repository", "Default branch", "Protection"]);
  assert.deepEqual([...branches.querySelectorAll("[data-branch]")].map(row => [row.dataset.branch, row.querySelector("[data-slot=status-badge]").textContent]), [
    ["acme/api", "Protected"],
    ["acme/web", "Protected"],
    ["acme/docs", "Not protected"],
  ]);
  assert.deepEqual(problemsOf(branches.querySelector('[data-branch="acme/docs"]')), [{
    state: "attention",
    text: "main has no branch protection, and auto-merge is on, so a job can merge its own pull request with no checks. Protect the branch (opens in a new tab)",
    fix: "Protect the branch",
    href: fixes.githubProtection,
  }]);
});

test("GitHub set up wrong: each problem says what is wrong and links its fix", async context => {
  const { Branches, Connection, Issues } = await load(context);
  const settings = github("integrations-misconfigured");

  const connection = render(Connection, { settings });
  assert.deepEqual(problemsOf(connection).map(({ state, fix, href }) => [state, fix, href]), [["stopped", "Check the app", fixes.appCheck]]);
  assert.match(connection.querySelector("[data-slot=problem]").textContent, /^Jidoka cannot reach the GitHub App: the private key was rejected/);

  const issues = render(Issues, { issues: settings.issues });
  assert.equal(issues.querySelector("header [data-slot=status-badge]").dataset.andon, "done");
  assert.deepEqual([...issues.querySelectorAll("dt")].map(term => term.textContent), ["Trigger label", "In-progress label", "Watched repositories", "Allowed users", "Pipeline", "Poll interval", "Limit"]);
  assert.deepEqual([...issues.querySelectorAll('ul[aria-label="Allowed users"] li')].map(user => user.textContent), ["mlindqvist", "priya-acme"]);
  assert.match(issues.textContent, /Every 1m.*10 jobs an hour/);

  const branches = render(Branches, { repositories: settings.repositories, app: true });
  const row = repo => branches.querySelector(`[data-branch="${repo}"]`);
  assert.deepEqual(problemsOf(row("acme/web")).map(({ state, fix }) => [state, fix]), [["attention", "Protect the branch"], ["attention", "Use a login with write access"]]);
  assert.deepEqual([row("acme/billing").querySelector("[data-slot=status-badge]").textContent, row("acme/billing").querySelector("[data-slot=status-badge]").dataset.andon], ["Can’t check", "stopped"]);
  assert.deepEqual(problemsOf(row("acme/billing")).map(({ state, href }) => [state, href]), [["stopped", fixes.appInstall]]);
  assert.deepEqual(problemsOf(row("git.acme.dev/ops/deploy")).map(problem => problem.href), [fixes.forgejoProtection]);
  assert.deepEqual(problemsOf(row("acme/api")), []);
});

test("GitHub on an empty install: no handle is a problem, the app and auto-merge are off, and no branches is an empty state", async context => {
  const { Branches, Connection } = await load(context);
  const settings = github("empty");

  const connection = render(Connection, { settings });
  assert.deepEqual(problemsOf(connection).map(({ fix, href }) => [fix, href]), [["Set github.handle", fixes.handle]]);
  assert.deepEqual([...connection.querySelectorAll("[data-slot=status-badge]")].map(badge => [badge.textContent, badge.dataset.andon]), [["Not set", "cancelled"], ["Observe mode", "cancelled"]]);
  assert.equal(connection.querySelector('a[href$="github-app.md#set-it-up"]').textContent.replace(" (opens in a new tab)", ""), "Read how");

  const branches = render(Branches, { repositories: settings.repositories, app: false });
  const empty = branches.querySelector("[data-slot=empty-state]");
  assert.match(empty.querySelector("h2").textContent, /No projects yet/);
  assert.equal(empty.querySelector("a").getAttribute("href"), "#/settings/projects");
  assert.equal(empty.querySelector("a").textContent, "Add a repository");
  assert.equal(empty.querySelector("[data-slot=figure]"), null, "a screen with facts on it shows no figure");
});

test("Linear on the factory fixture: the intake facts, then projects and teams as tables", async context => {
  const { Intake, Routing } = await load(context);
  const settings = linear("factory");

  const intake = render(Intake, { linear: settings });
  assert.deepEqual([...intake.querySelectorAll("dt")].map(term => term.textContent), ["App user", "Allowed users", "Pipeline", "Poll interval", "Limit", "Sign-in"]);
  assert.match(intake.textContent, /LINEAR_CLIENT_ID and LINEAR_CLIENT_SECRET.*renews its own access token/);

  const routing = render(Routing, { linear: settings });
  const tables = [...routing.querySelectorAll("table")];
  assert.deepEqual(tables.map(table => table.getAttribute("aria-label")), ["Projects", "Teams"]);
  assert.deepEqual([...tables[0].querySelectorAll("tbody tr")].map(row => [...row.children].map(cell => cell.textContent)), [["API Platform", "acme/api"]]);
  assert.deepEqual([...tables[1].querySelectorAll("tbody tr")].map(row => [...row.children].map(cell => cell.textContent)), [["WEB", "acme/web"]]);
  assert.equal(routing.querySelector('[aria-labelledby="teams-title"] h2').textContent, "Teams");
});

test("Linear on with nothing mapped says no issue can start a job, and links the guide that maps them", async context => {
  const { Intake, Routing } = await load(context);
  const settings = linear("integrations-misconfigured");
  const routing = render(Routing, { linear: settings });
  assert.equal(routing.querySelector("table"), null);
  const empty = routing.querySelector("[data-slot=empty-state]");
  assert.match(empty.textContent, /No projects or teams are mapped.*so none start a job/);
  assert.equal(empty.querySelector("a").getAttribute("href"), fixes.linearRouting);
  assert.match(render(Intake, { linear: settings }).textContent, /LINEAR_API_KEY.*A fixed access token/);
});

test("Linear off: the steps that turn it on, then the setup guide", async context => {
  const { TurnOn } = await load(context);
  const settings = linear("empty");
  const howto = render(TurnOn, { linear: settings });
  assert.equal(howto.querySelector("h2").textContent, "Turn on Linear");
  assert.equal(howto.querySelectorAll("ol > li").length, 4);
  assert.match(howto.querySelector("ol > li:nth-child(2)").textContent, /^Set LINEAR_CLIENT_ID and LINEAR_CLIENT_SECRET where/);
  assert.equal(howto.querySelector("a").getAttribute("href"), settings.docs);
});

const screenFiles = async () => {
  const folders = ["./settings/github/", "./settings/linear/"];
  const files = (await Promise.all(folders.map(async folder => (await readdir(new URL(folder, import.meta.url))).map(name => new URL(`${folder}${name}`, import.meta.url))))).flat();
  return [...files, new URL("./settings/facts.tsx", import.meta.url), new URL("./settings/panel-skeleton.tsx", import.meta.url)];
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
      for (const name of classes.split(/\s+/)) assert.doesNotMatch(name, retired, `${file.pathname} uses the retired class ${name}`);
    }
    for (const [pattern, what] of banned) assert.doesNotMatch(source, pattern, `${file.pathname} has ${what}`);
  }
  const files = await screenFiles();
  for (const file of files) assert.ok((await readFile(file, "utf8")).split("\n").length <= 300, `${file.pathname} stays under 300 lines`);
});

test("the GitHub and Linear block is gone from styles.css", async () => {
  const css = await readFile(new URL("./styles.css", import.meta.url), "utf8");
  for (const selector of [".settings-fact", ".settings-facts", ".settings-inline", ".settings-link", ".settings-values", ".settings-warnings", ".settings-map", ".settings-howto", ".skeleton-heading"]) {
    assert.ok(!new RegExp(`${selector.replace(".", "\\.")}\\b(?!-)`).test(css), `${selector} is gone`);
  }
});
