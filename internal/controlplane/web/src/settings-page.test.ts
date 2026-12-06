import { expect, test, type TestContext } from "vitest";
import { act } from "react";
import { JSDOM } from "jsdom";
import type { Root } from "react-dom/client";
import { fromJson } from "@bufbuild/protobuf";
import { connectFailure, connectRequest, isAgentsCall, isListRunners, isPipelinesCall, type FetchInput, type Friendly } from "./test-fixtures";

import * as c from "./test-fixtures";
import { query, queryAll } from "./test-dom";

// The factory's files as the API names their state, for the ones a test marks.
const fileStatuses = { edited: c.FactoryFileStatus.EDITED, outdated: c.FactoryFileStatus.OUTDATED, missing: c.FactoryFileStatus.MISSING };
type FactoryFile = { path: string; status: keyof typeof fileStatuses };
const updatesOf = (files: FactoryFile[]) => files.map(file => ({ path: file.path, status: fileStatuses[file.status] }));

type Session = { signedIn: boolean };
type Token = Friendly<typeof c.TokenSchema>;

// required is the value a lookup found, or a failure naming what it did not.
function required<T>(found: T | undefined | null, what: string): T {
  if (found === undefined || found === null) throw new Error(`nothing is ${what}`);
  return found;
}

const check = (name: string, ok: boolean, required = true) => ({ name, ok, required, detail: `${name} detail`, fix: ok ? "" : `Fix ${name}` });

// procedureOf names the method a request calls, such as "SetupService/GetSetup".
// A Connect read carries its request in the query, so the path alone names it.
const procedureOf = (url: FetchInput) => String(url).split("?")[0].replace("/api/jidoka.v1.", "");

// shell answers what the app asks outside Settings: who is signed in, and the
// pages the shell polls. It returns nothing for any other call. A session that
// is not signed in is refused every call but the ones that sign in.
function shell(url: FetchInput, session: Session) {
  const name = procedureOf(url);
  if (name === "IdentityService/GetAuthStatus") return c.reply(c.GetAuthStatusResponseSchema, c.authStatus({ authenticated: session.signedIn }));
  if (name === "IdentityService/SignIn") { session.signedIn = true; return c.reply(c.SignInResponseSchema, c.create(c.SignInResponseSchema, { tokenName: "alice" })); }
  if (name === "IdentityService/SignOut") { session.signedIn = false; return c.reply(c.SignOutResponseSchema, c.create(c.SignOutResponseSchema)); }
  if (!session.signedIn) return connectFailure("unauthenticated", "a token is required");
  if (name === "IdentityService/GetMe") return c.reply(c.GetMeResponseSchema, c.me());
  if (name === "SetupService/ListRepositories") return c.reply(c.ListRepositoriesResponseSchema, c.listRepositories());
  if (isListRunners(url)) return c.reply(c.ListRunnersResponseSchema, c.create(c.ListRunnersResponseSchema, { queue: c.runQueue({ waiting: 0 }) }));
  if (name === "JobService/ListJobs") return c.reply(c.ListJobsResponseSchema, c.listJobs({ doneTotal: 0 }));
  return undefined;
}

// mountApp starts the app in a fresh DOM at url, every request answered by
// fetchImpl, and unmounts it when the test ends.
async function mountApp(context: TestContext, { url, fetchImpl, copied }: { url: string; fetchImpl: typeof fetch; copied?: { text: string } }) {
  const dom = new JSDOM('<div id="root"></div>', { url, pretendToBeVisual: true });
  const previous = new Map<string, PropertyDescriptor | undefined>();
  for (const name of ["window", "document", "navigator", "localStorage", "Event", "MouseEvent", "HTMLElement", "getComputedStyle", "requestAnimationFrame", "cancelAnimationFrame", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }
  if (copied) Object.defineProperty(dom.window.navigator, "clipboard", { configurable: true, value: { writeText: async (value: string) => { copied.text = value; } } });
  globalThis.fetch = fetchImpl;
  let root: Root | undefined;
  context.onTestFinished(async () => {
    Reflect.set(globalThis, "IS_REACT_ACT_ENVIRONMENT", true);
    await act(async () => root?.unmount());
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else Reflect.deleteProperty(globalThis, name);
    }
  });
  Reflect.set(globalThis, "IS_REACT_ACT_ENVIRONMENT", false);
  root = (await (await import("@/main"))).appRoot;
  Reflect.set(globalThis, "IS_REACT_ACT_ENVIRONMENT", true);
}

const heading = () => document.querySelector("h1")?.textContent;
const go = async (hash: string) => act(async () => {
  window.location.hash = hash;
  window.dispatchEvent(new window.HashChangeEvent("hashchange"));
});

test("Settings: a new install opens on the overview, each page has a route, and projects and tokens change", { timeout: 30000 }, async context => {
  const session: Session = { signedIn: true };
  let projects: Friendly<typeof c.ProjectSchema>[] = [];
  let runner = false;
  let linear = false;
  let factoryUpdates: FactoryFile[] = [];
  const added: string[] = [];
  const created: { name: string; role: string; scope?: string }[] = [];
  const regenerated: string[] = [];
  const revoked: string[] = [];
  const copied = { text: "" };
  const setup = () => c.setupPage({
    ready: projects.length > 0,
    checks: [
      check("GitHub", true),
      check("Runner", runner),
      check("Projects", projects.length > 0),
      check("Linear", false, false),
      ...(factoryUpdates.length ? [{
        name: "Factory",
        ok: false,
        required: false,
        warning: true,
        detail: `${factoryUpdates.length} factory files are out of date: ${factoryUpdates.map(file => file.path).join(", ")}.`,
        fix: "Run jidoka factory upgrade, then jidoka reload.",
      }] : []),
    ],
    projects,
    installUrl: "https://github.com/apps/jidokaagent/installations/new",
    ...(factoryUpdates.length ? { factoryUpdates: updatesOf(factoryUpdates) } : {}),
  });
  const now = new Date().toISOString();
  let tokens: Token[] = [
    { name: "alice", role: c.TokenRole.OPERATOR, prefix: "mch_1a2b", createdAt: "2026-11-01T12:00:00Z", lastUsedAt: now, current: true },
    { name: "vm-runner", role: c.TokenRole.RUNNER, createdAt: "2026-11-02T12:00:00Z" },
    { name: "old", role: c.TokenRole.ANY, createdAt: "2026-10-01T12:00:00Z", revokedAt: "2026-10-05T12:00:00Z" },
  ];
  const tokenList = () => c.reply(c.ListTokensResponseSchema, c.create(c.ListTokensResponseSchema, { tokens: tokens.map(token => c.apiToken(token)) }));
  await mountApp(context, {
    url: "http://localhost/#/",
    copied,
    fetchImpl: async (url, options = {}) => {
      const answered = shell(url, session);
      if (answered) return answered;
      switch (procedureOf(url)) {
        case "SetupService/GetSetup": return c.reply(c.GetSetupResponseSchema, c.create(c.GetSetupResponseSchema, { setup: setup() }));
        case "SetupService/AddProject": {
          const { repository } = connectRequest<{ repository: string }>(url, options);
          added.push(repository);
          if (repository === "owner/missing") return connectFailure("invalid_argument", "the GitHub App is not installed on owner/missing");
          projects = [{ repository, source: c.ProjectSource.APP, addedBy: "alice" }];
          return c.reply(c.AddProjectResponseSchema, c.create(c.AddProjectResponseSchema, { setup: setup() }));
        }
        case "SetupService/RemoveProject":
          projects = [];
          return c.reply(c.RemoveProjectResponseSchema, c.create(c.RemoveProjectResponseSchema, { setup: setup() }));
        case "SetupService/GetGitHubSettings": return c.reply(c.GetGitHubSettingsResponseSchema, c.githubSettings({
          handle: "jidoka-bot", autoMerge: true, app: { id: 42n, name: "jidokaagent[bot]", installUrl: "https://github.com/apps/jidokaagent/installations/new" },
          repositories: [
            { repository: "owner/web", defaultBranch: "main", protected: true, admin: false, warnings: [] },
            { repository: "owner/api", defaultBranch: "trunk", protected: false, admin: true, warnings: ["trunk has no branch protection, and auto-merge is on.", "The login is an admin here."] },
          ],
        }));
        case "SetupService/GetLinearSettings": return c.reply(c.GetLinearSettingsResponseSchema, c.linearSettings(linear
          ? { enabled: true, appUserId: "app-1", allowedUsers: ["alice@example.com"], pipeline: "default", pollInterval: 60000, maxJobsPerHour: 10, credentialEnv: ["LINEAR_CLIENT_ID", "LINEAR_CLIENT_SECRET"], renews: true, docs: "https://example.com/linear.md#set-it-up" }
          : { enabled: false, credentialEnv: ["LINEAR_CLIENT_ID", "LINEAR_CLIENT_SECRET"], renews: true, docs: "https://example.com/linear.md#set-it-up" }));
        case "TokenService/ListTokens": return tokenList();
        case "TokenService/CreateToken": {
          const request = connectRequest<{ name: string; role: string; scope?: string }>(url, options);
          const { name, scope } = request;
          created.push(scope ? { name, role: request.role, scope } : { name, role: request.role });
          if (tokens.some(token => token.name === name && !token.revokedAt)) return connectFailure("already_exists", "an active token with this name exists");
          const { role, scope: tokenScope } = fromJson(c.CreateTokenRequestSchema, request);
          const secret = `mch_abcd${"0".repeat(60)}`;
          const entry: Token = { name, role, ...(tokenScope ? { scope: tokenScope } : {}), prefix: secret.slice(0, 8), createdAt: now };
          tokens = [...tokens, entry];
          return c.reply(c.CreateTokenResponseSchema, c.create(c.CreateTokenResponseSchema, { secret, token: c.apiToken(entry), tokens: tokens.map(token => c.apiToken(token)) }));
        }
        case "TokenService/RegenerateToken": {
          const { name } = connectRequest<{ name: string }>(url, options);
          regenerated.push(name);
          const existing = tokens.find(token => token.name === name && !token.revokedAt);
          if (!existing) return connectFailure("not_found", `no active token is named ${name}`);
          const secret = `mch_ef99${"1".repeat(60)}`;
          const entry: Token = { name, role: existing.role, ...(existing.scope ? { scope: existing.scope } : {}), prefix: secret.slice(0, 8), createdAt: now, ...(existing.current ? { current: true } : {}) };
          tokens = [...tokens.map(token => token === existing ? { ...token, revokedAt: now, current: false } : token), entry];
          return c.reply(c.RegenerateTokenResponseSchema, c.create(c.RegenerateTokenResponseSchema, { secret, token: c.apiToken(entry), tokens: tokens.map(token => c.apiToken(token)) }));
        }
        case "TokenService/RevokeToken": {
          const { name } = connectRequest<{ name: string }>(url, options);
          revoked.push(name);
          tokens = tokens.map(token => token.name === name && !token.revokedAt ? { ...token, revokedAt: now } : token);
          if (name === "alice") session.signedIn = false;
          return c.reply(c.RevokeTokenResponseSchema, c.create(c.RevokeTokenResponseSchema, { tokens: tokens.map(token => c.apiToken(token)) }));
        }
        default:
      }
      if (isPipelinesCall(url, "ListPipelines")) return c.reply(c.ListPipelinesResponseSchema, c.listPipelines({
        defaultPipeline: "default",
        pipelines: [
          c.pipelineSpec({
            name: "default",
            description: "Implement and open a pull request.",
            timeout: 3600000,
            steps: [
              { name: "checkout", run: "checkout.sh", scripts: [{ path: "scripts/checkout.sh", content: "#!/bin/sh\ngit clone repo\n" }], timeout: 300000 },
              { name: "implement", run: "jidoka agent implement", agents: [{ name: "implement", harness: "claude", model: "opus" }] },
              { name: "review", run: "review.sh", scripts: [{ path: "scripts/review.sh", content: "#!/bin/sh\njidoka agent review\n" }], agents: [{ name: "review", harness: "claude", model: "sonnet" }] },
            ],
          }),
          c.pipelineSpec({
            name: "neon",
            description: "Default pipeline on Antigravity.",
            extends: "default",
            harness: "agy",
            model: "gemini-4-neon-high",
            timeout: 3600000,
            steps: [
              { name: "checkout", run: "checkout.sh", scripts: [{ path: "scripts/checkout.sh", content: "#!/bin/sh\ngit clone repo\n" }], timeout: 300000 },
              { name: "implement", run: "jidoka agent implement", agents: [{ name: "implement", harness: "agy", model: "gemini-4-neon-high" }] },
              { name: "review", run: "review.sh", scripts: [{ path: "scripts/review.sh", content: "#!/bin/sh\njidoka agent review\n" }], agents: [{ name: "review", harness: "claude", model: "opus" }] },
            ],
          }),
        ],
        factoryUpdates: updatesOf(factoryUpdates),
      }));
      if (isAgentsCall(url, "ListAgents")) return c.reply(c.ListAgentsResponseSchema, c.listAgents([
          c.agent({
            name: "implement",
            harness: "claude",
            model: "opus",
            prompt: "Implement the requested change with tests.",
            uses: [
              { pipeline: "default", step: "implement", harness: "claude", model: "opus" },
              { pipeline: "neon", step: "implement", harness: "agy", model: "gemini-4-neon-high" },
            ],
          }),
          c.agent({
            name: "review",
            harness: "claude",
            model: "sonnet",
            prompt: "Review the diff carefully.",
            uses: [
              { pipeline: "default", step: "review", harness: "claude", model: "sonnet" },
              { pipeline: "neon", step: "review", harness: "claude", model: "opus" },
            ],
          }),
          c.agent({
            name: "implement-legacy",
            harness: "codex",
            model: "gpt-5",
            prompt: "Implement the requested change with tests.",
            uses: [{ pipeline: "legacy", step: "implement", harness: "codex", model: "gpt-5" }],
          }),
          c.agent({
            name: "spec-writer",
            harness: "agy",
            prompt: "Write a detailed specification.",
            uses: [{ pipeline: "spec", step: "write", harness: "agy" }],
          }),
          c.agent({
            name: "unused-codex",
            harness: "codex",
            prompt: "Legacy unused instructions.",
          }),
        ]));
      return connectFailure("not_found", `no route ${url}`);
    },
  });

  const marked = () => document.querySelector('[data-settings-nav] a[aria-current="page"]')?.textContent;

  // A new install opens on the overview until every required step is done.
  await eventually(() => expect(window.location.hash).toBe("#/settings/overview"));
  window.dispatchEvent(new window.HashChangeEvent("hashchange"));
  await eventually(() => expect(heading()).toBe("Overview"));
  expect(marked()).toBe("Overview");
  expect(query("[data-settings-nav] [data-settings-attention]").getAttribute("aria-label"), "the overview topic says setup waits, with an icon and words").toBe("Setup needs attention");
  expect(query('nav[aria-label="Primary"] a[aria-current="page"]').textContent).toBe("Settings");
  expect(queryAll("[data-settings-nav] a").map(link => link.getAttribute("href"))).toStrictEqual(["#/settings/overview", "#/settings/projects", "#/settings/github", "#/settings/linear", "#/settings/tokens", "#/settings/team", "#/settings/pipelines", "#/settings/account"]);
  await eventually(() => expect(query("[data-settings-sub]").textContent).toMatch(/1 of 3 required steps/));
  expect(document.querySelector('[aria-label="Settings need attention"]')).toBeTruthy();
  expect(document.querySelector('a[aria-label="Open Projects settings"][href="#/settings/projects"]')).toBeTruthy();
  expect(document.querySelector('a[aria-label="Open Runners"][href="#/runners"]'), "the runner check links to the runners page").toBeTruthy();

  // A runner started elsewhere shows up when the window comes back into focus.
  runner = true;
  await act(async () => window.dispatchEvent(new window.Event("focus")));
  await eventually(() => expect(query("[data-settings-sub]").textContent).toMatch(/2 of 3 required steps/));
  expect(query("[data-setup-checks]").textContent).toMatch(/Fix Projects/);

  // The old setup page redirects to the overview.
  await go("#/jobs");
  await eventually(() => expect(heading()).toBe("Jobs"));
  await go("#/setup");
  await eventually(() => expect(window.location.hash).toBe("#/settings/overview"));
  await eventually(() => expect(heading()).toBe("Overview"));

  // Projects: add and remove.
  await go("#/settings/projects");
  await eventually(() => expect(heading()).toBe("Projects"));
  expect(marked()).toBe("Projects");
  await eventually(() => expect(document.querySelector("#project-repo")).toBeTruthy());
  await type("#project-repo", "not a repo");
  expect(query<HTMLButtonElement>("form[data-project-add] button").disabled).toBe(true);
  await type("#project-repo", "owner/missing");
  await act(async () => query("form[data-project-add] button").click());
  await eventually(() => expect(query('[role="alert"]').textContent).toMatch(/not installed on owner\/missing/));
  await type("#project-repo", "https://github.com/owner/web");
  await act(async () => query("form[data-project-add] button").click());
  await eventually(() => expect(document.querySelector("[data-project]")?.textContent || "").toMatch(/owner\/webAdded by alice/));
  expect(added).toStrictEqual(["owner/missing", "owner/web"]);
  expect(document.querySelector('[aria-label="Settings need attention"]')).toBe(null);
  await act(async () => query('[aria-label="Remove owner/web"]').click());
  await confirmIn("Remove owner/web?", "Remove repository");
  await eventually(() => expect(query('[data-slot="empty-state"]').textContent).toMatch(/No projects yet/));

  // GitHub: on the tokens, the app, auto-merge, and each misconfigured branch
  // saying what is wrong with a link to the guide that fixes it.
  await go("#/settings/github");
  await eventually(() => expect(heading()).toBe("GitHub"));
  expect(marked()).toBe("GitHub");
  const connection = () => document.querySelector("[data-github-connection]")?.textContent || "";
  await eventually(() => expect(connection()).toMatch(/jidokaagent\[bot\]/));
  expect(query("[data-settings-sub]").textContent).toMatch(/1 repository needs a look/);
  expect(connection()).toMatch(/Auto-merge.*On/);
  expect(query("[data-github-connection] [data-slot=status-badge]").dataset.andon, "on is a StatusBadge in the done colours").toBe("done");
  const install = required(queryAll("header a").find(link => /Install the GitHub App/.test(link.textContent ?? "")), "a link to install the GitHub App");
  expect(install.getAttribute("href")).toBe("https://github.com/apps/jidokaagent/installations/new");
  expect(queryAll("[data-branch]").map(row => query("[data-slot=status-badge]", row)).map(badge => [badge.textContent, badge.dataset.andon])).toStrictEqual([["Protected", "done"], ["Not protected", "attention"]]);
  const problems = queryAll('[data-branch="owner/api"] [data-slot=problem]');
  expect(problems.map(problem => (query("a", problem).textContent ?? "").replace(" (opens in a new tab)", ""))).toStrictEqual(["Protect the branch", "Use a login with write access"]);
  expect(query("a", problems[0]).getAttribute("href")).toMatch(/docs\.github\.com.*branch-protection-rule/);
  expect(query("a", problems[1]).getAttribute("href")).toMatch(/credentials\.md#github-token-scopes/);
  expect(document.querySelector('[data-branch="owner/web"] [data-slot=problem]'), "a protected branch says nothing is wrong").toBe(null);

  // Linear: off, and how to turn it on.
  await go("#/settings/linear");
  await eventually(() => expect(heading()).toBe("Linear"));
  expect(marked()).toBe("Linear");
  await eventually(() => expect(document.querySelector("[data-linear-howto]")?.textContent || "").toMatch(/LINEAR_CLIENT_ID and LINEAR_CLIENT_SECRET/));
  expect(query("header [data-slot=status-badge]").textContent).toBe("Off");
  expect(query("header [data-slot=status-badge]").dataset.andon, "off is the grey of something stopped on purpose").toBe("cancelled");
  const guide = query("[data-linear-howto] a");
  expect(guide.getAttribute("href")).toBe("https://example.com/linear.md#set-it-up");
  expect(guide.textContent).toMatch(/setup guide/);

  // Linear on, with no projects or teams mapped, says so, and links the guide that maps them.
  linear = true;
  await go("#/settings/github");
  await eventually(() => expect(heading()).toBe("GitHub"));
  await go("#/settings/linear");
  await eventually(() => expect(document.querySelector("[data-linear-intake]")?.textContent || "").toMatch(/app-1/));
  expect(document.querySelector("[data-linear-mapping]")).toBe(null);
  const unmapped = query("[data-slot=empty-state]");
  expect(unmapped.textContent).toMatch(/No projects or teams are mapped/);
  expect(query("a", unmapped).getAttribute("href")).toMatch(/linear\.md#which-repository-a-job-runs-in/);

  await go("#/settings/presets");
  await eventually(() => expect(window.location.hash).toBe("#/settings/pipelines"));
  await eventually(() => expect(heading()).toBe("Pipelines and agents"));
  expect(marked()).toBe("Pipelines and agents");
  await eventually(() => expect(document.querySelectorAll("[data-pipeline-card]").length).toBe(2));
  expect(document.querySelector("[data-factory-warning]"), "no factory warning when up to date").toBe(null);

  // Outdated factory files warn on Settings overview and on Pipelines and agents.
  factoryUpdates = [
    { path: "agents/publish.md", status: "edited" },
    { path: "scripts/publish.sh", status: "outdated" },
    { path: "scripts/revise.sh", status: "missing" },
  ];
  await go("#/settings/overview");
  await eventually(() => expect(heading()).toBe("Overview"));
  await eventually(() => expect(document.querySelector("[data-setup-checks]")?.textContent || "").toMatch(/Out of dateFactory/));
  expect(query("[data-setup-checks]").textContent).toMatch(/jidoka factory upgrade/);
  expect(document.querySelector('a[aria-label="Open Pipelines and agents"][href="#/settings/pipelines"]')).toBeTruthy();
  expect(document.querySelector('[aria-label="Factory files are out of date"]')).toBeTruthy();
  await go("#/settings/pipelines");
  await eventually(() => expect(heading()).toBe("Pipelines and agents"));
  await eventually(() => expect(document.querySelector("[data-factory-warning]")).toBeTruthy());
  const warningText = query("[data-factory-warning]").textContent;
  expect(warningText).toMatch(/3 factory files are out of date/);
  expect(warningText).toMatch(/jidoka factory upgrade/);
  expect(warningText).toMatch(/jidoka reload/);
  expect(warningText).not.toMatch(/restart the control plane/);
  expect(query("[data-settings-page] > p").textContent).toMatch(/jidoka reload/);
  expect(query("[data-settings-page] > p").textContent).not.toMatch(/restart the control plane/);
  expect(warningText).toMatch(/agents\/publish\.md \(edited locally\)/);
  expect(warningText).toMatch(/scripts\/publish\.sh/);
  expect(warningText).toMatch(/scripts\/revise\.sh \(missing\)/);
  factoryUpdates = [];

  // Tokens: active tokens are a table, revoked ones fold away, prefixes and "No prefix" show on rows, and tokens can be created, regenerated and revoked.
  const activeRows = () => queryAll('table[aria-label="Tokens"] tbody tr[data-token]');
  const confirmButton = (group: string, name: string) => required(queryAll(`[aria-label="${group}"] button`).find(button => button.textContent === name), `a ${name} button in ${group}`);
  const revokedFold = () => required(queryAll<HTMLDetailsElement>("details").find(details => query("summary", details).textContent?.includes("Revoked tokens")), "the fold of revoked tokens");
  await go("#/settings/tokens");
  await eventually(() => expect(heading()).toBe("Tokens"));
  expect(marked()).toBe("Tokens");
  await eventually(() => expect(activeRows().length).toBe(2));
  expect(revokedFold().open, "revoked tokens are folded away by default").toBe(false);
  expect(query("[data-settings-sub]").textContent).toMatch(/2 active tokens, 1 revoked/);
  expect(activeRows()[0].textContent).toMatch(/alice.*You.*Person.*mch_1a2b…/);
  expect(activeRows()[1].textContent).toMatch(/vm-runner.*Runner.*No prefix/);

  // Opening the fold shows revoked tokens without actions; closing it folds them away again.
  expect(query("summary", revokedFold()).textContent).toMatch(/Revoked tokens1 token/);
  await act(async () => query("summary", revokedFold()).click());
  expect(revokedFold().open).toBe(true);
  expect(document.querySelectorAll('table[aria-label="Revoked tokens"] tr[data-revoked]').length).toBe(1);
  expect(query('table[aria-label="Revoked tokens"] tr[data-revoked]').textContent).toMatch(/old.*Person and runner/);
  expect(document.querySelector('[aria-label="Revoke old"]'), "a revoked token cannot be revoked again").toBe(null);
  await act(async () => query("summary", revokedFold()).click());
  expect(revokedFold().open).toBe(false);

  // Creating a new token offers Person, two bots and Runner, shows the full value once in a read-only field with a CopyButton, and adds its row with a prefix.
  const newToken = () => queryAll("button").find(button => button.textContent === "New token");
  const pressNewToken = () => required(newToken(), "a New token button").click();
  await act(async () => pressNewToken());
  expect(newToken(), "New token hides while its form is open").toBe(undefined);
  expect(document.activeElement, "the form takes the focus").toBe(document.querySelector("#token-name"));
  expect(queryAll("#token-role option").map(option => option.textContent)).toStrictEqual(["Person (full access)", "Bot that runs jobs (MCP and API)", "Bot that reads (MCP and API)", "Runner"]);
  await type("#token-name", "a/b");
  expect(query("#token-name-note").textContent).toMatch(/cannot contain \//);
  expect(query("#token-name").getAttribute("aria-invalid")).toBe("true");
  expect(query<HTMLButtonElement>("[data-token-form] button[type=submit]").disabled).toBe(true);
  await type("#token-name", "mac-mini");
  await act(async () => {
    const select = query<HTMLSelectElement>("#token-role");
    select.value = "runner";
    select.dispatchEvent(new window.Event("change", { bubbles: true }));
  });
  expect(query("#token-role-note").textContent).toMatch(/Polls for runs/);
  await act(async () => query("[data-token-form] button[type=submit]").click());
  await eventually(() => expect(document.querySelector('[aria-label="New token value"]')).toBeTruthy());
  expect(created).toStrictEqual([{ name: "mac-mini", role: "TOKEN_ROLE_RUNNER" }]);
  expect(document.querySelector("[data-token-form]"), "the form closes once the token is made").toBe(null);
  const reveal = query('[aria-label="New token value"]');
  expect(reveal.textContent).toMatch(/Copy the token for mac-mini now/);
  expect(reveal.textContent).toMatch(/won’t be shown again/);
  expect(query('[data-slot="banner"]', reveal).dataset.andon, "the secret leads on the attention tint").toBe("attention");
  const secretField = query<HTMLInputElement>('input[aria-label="Token for mac-mini"]', reveal);
  expect(secretField.value).toBe(`mch_abcd${"0".repeat(60)}`);
  expect(secretField.readOnly).toBe(true);
  expect(document.activeElement, "the secret takes the focus").toBe(secretField);
  await act(async () => query('button[aria-label="Copy token"]', reveal).click());
  expect(copied.text).toBe(`mch_abcd${"0".repeat(60)}`);
  await eventually(() => expect(query('[data-slot="copy-status"]', reveal).textContent).toMatch(/Copied/));
  expect(activeRows().length).toBe(3);
  expect(activeRows()[2].textContent).toMatch(/mac-mini.*Runner.*mch_abcd…/);
  await act(async () => secretField.dispatchEvent(new window.KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
  expect(document.querySelector('[aria-label="New token value"]'), "Escape does not throw the secret away").toBeTruthy();
  const done = () => required(queryAll('[aria-label="New token value"] button').find(button => button.textContent === "Done"), "a Done button");
  await act(async () => done().click());
  expect(document.querySelector('[aria-label="New token value"]')).toBe(null);
  expect(document.activeElement, "putting the secret away gives the focus to New token").toBe(newToken());

  // Cancel, or Escape in the form, closes it and gives the focus back to New token.
  await act(async () => pressNewToken());
  await act(async () => query("#token-name").dispatchEvent(new window.KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
  expect(document.querySelector("[data-token-form]")).toBe(null);
  expect(document.activeElement).toBe(newToken());

  // Creating scoped bot tokens sends the operator role with the run or read scope and shows scope badges on each row.
  await act(async () => pressNewToken());
  await type("#token-name", "grokbot");
  await act(async () => {
    const select = query<HTMLSelectElement>("#token-role");
    select.value = "operator:run";
    select.dispatchEvent(new window.Event("change", { bubbles: true }));
  });
  await act(async () => query("[data-token-form] button[type=submit]").click());
  await eventually(() => expect(activeRows().length).toBe(4));
  expect(created[1]).toStrictEqual({ name: "grokbot", role: "TOKEN_ROLE_OPERATOR", scope: "TOKEN_SCOPE_RUN" });
  expect(activeRows()[3].textContent).toMatch(/grokbot.*Bot.*Runs jobs.*mch_abcd…/);
  await act(async () => done().click());

  await act(async () => pressNewToken());
  await type("#token-name", "watcher");
  await act(async () => {
    const select = query<HTMLSelectElement>("#token-role");
    select.value = "operator:read";
    select.dispatchEvent(new window.Event("change", { bubbles: true }));
  });
  await act(async () => query("[data-token-form] button[type=submit]").click());
  await eventually(() => expect(activeRows().length).toBe(5));
  expect(created[2]).toStrictEqual({ name: "watcher", role: "TOKEN_ROLE_OPERATOR", scope: "TOKEN_SCOPE_READ" });
  expect(activeRows()[4].textContent).toMatch(/watcher.*Bot.*Read only.*mch_abcd…/);
  await act(async () => done().click());

  // A failed create says why in an ErrorBanner and keeps the form open with what was typed.
  await act(async () => pressNewToken());
  await type("#token-name", "alice");
  await act(async () => query("[data-token-form] button[type=submit]").click());
  await eventually(() => expect(document.querySelector('[data-slot="error-banner"]')?.textContent || "").toMatch(/An active token with this name exists\./));
  expect(query<HTMLInputElement>("#token-name").value).toBe("alice");
  await act(async () => required(queryAll("[data-token-form] button").find(button => button.textContent === "Cancel"), "a Cancel button").click());
  expect(document.querySelector('[data-slot="error-banner"]'), "cancelling the form takes its error with it").toBe(null);

  // Regenerating asks first in a row under the token, says what stops working, reveals the new token once, and updates its prefix.
  await act(async () => query('[aria-label="Regenerate vm-runner"]').click());
  expect(regenerated, "regenerating asks first").toStrictEqual([]);
  const regenerateQuestion = query('[aria-label="Regenerate vm-runner?"]');
  expect(regenerateQuestion.closest("tr[data-confirm-row]"), "the question sits in its own row").toBeTruthy();
  expect(regenerateQuestion.textContent).toMatch(/runner stops until it has the new one/);
  expect(document.activeElement?.textContent, "the question takes the focus to Keep").toBe("Keep");
  expect(query<HTMLButtonElement>('[aria-label="Revoke alice"]').disabled, "other rows wait while a question is open").toBe(true);
  await act(async () => confirmButton("Regenerate vm-runner?", "Regenerate token").click());
  await eventually(() => expect(document.querySelector<HTMLInputElement>('[aria-label="New token value"] input')?.value).toBe(`mch_ef99${"1".repeat(60)}`));
  expect(query('[aria-label="New token value"]').textContent).toMatch(/Copy the new token for vm-runner now/);
  expect(regenerated).toStrictEqual(["vm-runner"]);
  expect(document.querySelector('[aria-label="Regenerate vm-runner?"]')).toBe(null);
  const vmRow = required(activeRows().find(row => row.textContent?.includes("vm-runner")), "the vm-runner row");
  expect(vmRow.textContent).toMatch(/mch_ef99…/);
  expect(vmRow.textContent).not.toMatch(/No prefix/);
  expect(query("summary", revokedFold()).textContent).toMatch(/2 tokens/);

  // Navigating away and back never shows the plaintext token again.
  await go("#/settings/github");
  await eventually(() => expect(heading()).toBe("GitHub"));
  await go("#/settings/tokens");
  await eventually(() => expect(heading()).toBe("Tokens"));
  await eventually(() => expect(activeRows().length).toBe(5));
  expect(document.querySelector('[aria-label="New token value"]')).toBe(null);

  // Revoking asks first and says what stops; Keep puts the focus back on Revoke.
  const revokeRunner = () => query('[aria-label="Revoke vm-runner"]');
  await act(async () => revokeRunner().click());
  expect(revoked, "revoking asks first").toStrictEqual([]);
  expect(query('[aria-label="Revoke vm-runner?"]').textContent).toMatch(/Its runner stops taking jobs, and the token can’t be brought back/);
  await act(async () => confirmButton("Revoke vm-runner?", "Keep").click());
  expect(document.querySelector('[aria-label="Revoke vm-runner?"]')).toBe(null);
  expect(document.activeElement).toBe(revokeRunner());
  await act(async () => revokeRunner().click());
  await act(async () => confirmButton("Revoke vm-runner?", "Revoke token").click());
  await eventually(() => expect(activeRows().length).toBe(4));
  expect(query("summary", revokedFold()).textContent).toMatch(/3 tokens/);
  expect(revoked).toStrictEqual(["vm-runner"]);

  // Revoking your own token warns that it signs you out, then does.
  await act(async () => query('[aria-label="Revoke alice"]').click());
  expect(query('[aria-label="Revoke alice?"]').textContent).toMatch(/This signs you out/);
  await act(async () => confirmButton("Revoke alice?", "Revoke token").click());
  await eventually(() => expect(document.querySelector("#token"), "signed out").toBeTruthy());
});

test("Settings: cold loads show layout-matched skeletons, cached tab switches render immediately while revalidating, errors show cleanly, and sign-out clears the cache", { timeout: 30000 }, async context => {
  const session: Session = { signedIn: true };
  let githubHandle = "jidoka-bot";
  let setupVersion = 1;
  const allHeld = ["SetupService/GetSetup", "SetupService/GetGitHubSettings", "SetupService/GetLinearSettings", "TokenService/ListTokens", "PipelineService/ListPipelines", "AgentService/ListAgents"];
  let holdRoutes = new Set(allHeld);
  const failRoutes = new Map<string, string>();
  const pending = new Map<string, (() => void)[]>();

  const makeSetup = () => c.reply(c.GetSetupResponseSchema, c.getSetup({
    ready: true,
    checks: [check("GitHub", true), check("Runner", true), check("Projects", true)],
    projects: [{ repository: `owner/web-v${setupVersion}`, source: c.ProjectSource.APP, addedBy: "alice" }],
    installUrl: "https://github.com/apps/jidokaagent/installations/new",
  }));
  const makeGitHub = () => c.reply(c.GetGitHubSettingsResponseSchema, c.githubSettings({
    handle: githubHandle,
    app: { id: 42n, name: "jidokaagent[bot]", installUrl: "https://github.com/apps/jidokaagent/installations/new" },
    repositories: [{ repository: "owner/web", defaultBranch: "main", protected: true, admin: false, warnings: [] }],
  }));
  const makeLinear = () => c.reply(c.GetLinearSettingsResponseSchema, c.linearSettings({
    enabled: false,
    credentialEnv: ["LINEAR_CLIENT_ID", "LINEAR_CLIENT_SECRET"],
    renews: true,
    docs: "https://example.com/linear.md",
  }));
  const makeTokens = () => c.reply(c.ListTokensResponseSchema, c.create(c.ListTokensResponseSchema, {
    tokens: [c.apiToken({ name: "alice", role: c.TokenRole.OPERATOR, prefix: "mch_1a2b", createdAt: "2026-11-01T12:00:00Z", current: true })],
  }));
  const makePipelines = () => c.reply(c.ListPipelinesResponseSchema, c.listPipelines({
    defaultPipeline: "default",
    pipelines: [c.pipelineSpec({ name: "default", description: "Default pipeline.", steps: [{ name: "checkout", run: "checkout.sh" }] })],
  }));
  const makeAgents = () => c.reply(c.ListAgentsResponseSchema, c.listAgents([
    c.agent({ name: "implement", harness: "claude", model: "opus", prompt: "Implement.", uses: [{ pipeline: "default", step: "checkout", harness: "claude", model: "opus" }] }),
  ]));

  const respond = (route: string) => {
    const failure = failRoutes.get(route);
    if (failure !== undefined) return connectFailure("internal", failure);
    switch (route) {
      case "SetupService/GetSetup": return makeSetup();
      case "SetupService/GetGitHubSettings": return makeGitHub();
      case "SetupService/GetLinearSettings": return makeLinear();
      case "TokenService/ListTokens": return makeTokens();
      case "PipelineService/ListPipelines": return makePipelines();
      case "AgentService/ListAgents": return makeAgents();
      default: return connectFailure("not_found", `no route ${route}`);
    }
  };

  await mountApp(context, {
    url: "http://localhost/#/settings/overview",
    fetchImpl: async url => {
      const answered = shell(url, session);
      if (answered) return answered;
      const route = procedureOf(url);
      if (holdRoutes.has(route)) {
        return new Promise<Response>(resolve => {
          if (!pending.has(route)) pending.set(route, []);
          pending.get(route)?.push(() => resolve(respond(route)));
        });
      }
      return respond(route);
    },
  });

  const release = async (route: string) => {
    await eventually(() => expect((pending.get(route) || []).length > 0, `expected pending request for ${route}`).toBeTruthy());
    const resolvers = (pending.get(route) ?? []).splice(0);
    await act(async () => { for (const resolve of resolvers) resolve(); });
  };

  // Cold load on Overview: shows layout-matched skeleton with subtitle skeleton and role="status", no bare page-note.
  await eventually(() => expect(heading()).toBe("Overview"));
  expect(document.querySelector('[data-settings-sub] [data-slot="skeleton"]'), "subtitle geometry reserved while loading").toBeTruthy();
  expect(document.querySelector("[data-settings-skeleton]")?.getAttribute("role")).toBe("status");
  expect(query("[data-settings-skeleton]").textContent).toMatch(/Checking setup/);
  expect(document.querySelectorAll("[data-settings-skeleton] [data-skeleton-row]").length).toBe(4);
  expect(document.querySelector("[data-settings-refresh]"), "no refresh indicator during cold load").toBe(null);

  // Cold load on Projects (while setup is still held): shows layout-matched projects skeleton.
  await go("#/settings/projects");
  await eventually(() => expect(heading()).toBe("Projects"));
  expect(document.querySelector('[data-settings-sub] [data-slot="skeleton"]')).toBeTruthy();
  expect(query("[data-settings-skeleton]").textContent).toMatch(/Loading projects/);
  expect(document.querySelectorAll("[data-settings-skeleton] [data-skeleton-row]").length).toBe(2);

  // Cold load on GitHub, Linear, Tokens, Presets: each shows layout-matched skeletons and header action placeholders.
  await go("#/settings/github");
  await eventually(() => expect(heading()).toBe("GitHub"));
  expect(document.querySelector('[data-settings-sub] [data-slot="skeleton"]')).toBeTruthy();
  expect(document.querySelector("[data-settings-skeleton]")?.getAttribute("role")).toBe("status");
  expect(query("[data-settings-skeleton]").textContent).toMatch(/Asking GitHub/);
  expect(document.querySelectorAll("[data-settings-skeleton] [data-skeleton-row]").length, "three facts and two branches").toBe(5);

  await go("#/settings/linear");
  await eventually(() => expect(heading()).toBe("Linear"));
  expect(document.querySelector('[data-settings-sub] [data-slot="skeleton"]')).toBeTruthy();
  expect(query("[data-settings-skeleton]").textContent).toMatch(/Loading Linear/);
  expect(document.querySelectorAll("[data-settings-skeleton] [data-skeleton-row]").length, "six facts and one mapping").toBe(7);

  await go("#/settings/tokens");
  await eventually(() => expect(heading()).toBe("Tokens"));
  expect(document.querySelector('[data-settings-sub] [data-slot="skeleton"]')).toBeTruthy();
  expect(queryAll("button").find(button => button.textContent === "New token"), "New token waits for the list").toBe(undefined);
  expect(document.querySelector("[data-settings-skeleton]")?.getAttribute("role")).toBe("status");
  expect(query("[data-settings-skeleton]").textContent).toMatch(/Loading tokens/);
  expect(document.querySelectorAll("[data-settings-skeleton] [data-skeleton-row]").length, "three rows of the tokens table").toBe(3);

  await go("#/settings/pipelines");
  await eventually(() => expect(heading()).toBe("Pipelines and agents"));
  expect(document.querySelector("[data-settings-sub] [data-slot=skeleton]"), "the subtitle holds its line while it loads").toBeTruthy();
  expect(query("[data-settings-skeleton]").textContent).toMatch(/Loading pipelines/);
  expect(document.querySelectorAll("[data-settings-skeleton] [data-skeleton-node]").length, "two pipelines of three steps").toBe(6);
  expect(document.querySelectorAll("[data-settings-skeleton] [data-skeleton-row]").length, "and three agent rows").toBe(3);

  // Cold error state replaces the skeleton with role="alert" without leaving a loading status behind.
  failRoutes.set("SetupService/GetGitHubSettings", "github rate limit exceeded");
  holdRoutes.delete("SetupService/GetGitHubSettings");
  await go("#/settings/github");
  await eventually(() => expect(document.querySelector('[role="alert"]')?.textContent || "").toMatch(/Github rate limit exceeded\./));
  expect(document.querySelector("[data-settings-skeleton]")).toBe(null);
  expect(document.querySelector("[data-settings-sub]"), "header keeps subtitle row height on error").toBeTruthy();
  failRoutes.delete("SetupService/GetGitHubSettings");

  // Populate caches for all tabs by releasing requests cleanly.
  holdRoutes = new Set();
  for (const resolvers of pending.values()) {
    await act(async () => { for (const resolve of resolvers.splice(0)) resolve(); });
  }
  await go("#/settings/overview");
  await eventually(() => expect(document.querySelector("[data-settings-sub]")?.textContent || "").toMatch(/^Jidoka is ready to take jobs$/));
  await go("#/settings/github");
  await eventually(() => expect(document.querySelector("[data-github-connection]")?.textContent || "").toMatch(/jidoka-bot/));
  expect(query("[data-github-connection]").textContent).toMatch(/Auto-merge.*Observe mode/);
  await go("#/settings/linear");
  await eventually(() => expect(document.querySelector("[data-linear-howto]")?.textContent || "").toMatch(/LINEAR_CLIENT_ID/));
  await go("#/settings/tokens");
  await eventually(() => expect(document.querySelectorAll('table[aria-label="Tokens"] tr[data-token]').length).toBe(1));
  await go("#/settings/pipelines");
  await eventually(() => expect(document.querySelectorAll("[data-pipeline-card]").length).toBe(1));

  // Now hold requests again and switch between cached tabs: cached data renders immediately with no skeleton flash.
  holdRoutes = new Set(allHeld);
  setupVersion = 2;
  await go("#/settings/projects");
  expect(heading()).toBe("Projects");
  expect(document.querySelector("[data-settings-skeleton]"), "Projects renders from setup prop immediately").toBe(null);
  expect(document.querySelector("[data-project]")?.textContent || "").toMatch(/owner\/web-v1/);
  expect(query<HTMLButtonElement>('[aria-label="Remove owner/web-v1"]').disabled, "background refresh does not disable actions").toBe(false);
  expect(document.querySelector('[data-settings-refresh][aria-label="Refreshing Projects"]'), "shows subtle refresh indicator").toBeTruthy();
  await release("SetupService/GetSetup");
  await eventually(() => expect(document.querySelector("[data-project]")?.textContent || "").toMatch(/owner\/web-v2/));
  await eventually(() => expect(document.querySelector("[data-settings-refresh]")).toBe(null));

  githubHandle = "jidoka-bot-v2";
  await go("#/settings/github");
  expect(heading()).toBe("GitHub");
  expect(document.querySelector("[data-settings-skeleton]"), "GitHub renders cached data immediately").toBe(null);
  expect(query("[data-github-connection]").textContent).toMatch(/jidoka-bot/);
  expect(document.querySelector('[data-settings-refresh][aria-label="Refreshing GitHub"]')).toBeTruthy();
  await release("SetupService/GetGitHubSettings");
  await eventually(() => expect(query("[data-github-connection]").textContent).toMatch(/jidoka-bot-v2/));
  await eventually(() => expect(document.querySelector("[data-settings-refresh]")).toBe(null));

  // Background revalidation error on a cached tab shows an alert while keeping cached content visible.
  failRoutes.set("SetupService/GetLinearSettings", "linear api unavailable");
  await go("#/settings/linear");
  expect(document.querySelector("[data-settings-skeleton]")).toBe(null);
  expect(query("[data-linear-howto]").textContent).toMatch(/LINEAR_CLIENT_ID/);
  await release("SetupService/GetLinearSettings");
  await eventually(() => expect(document.querySelector('[role="alert"]')?.textContent || "").toMatch(/Linear api unavailable\./));
  expect(query("[data-linear-howto]").textContent, "cached Linear view stays visible on refresh failure").toMatch(/LINEAR_CLIENT_ID/);
  failRoutes.delete("SetupService/GetLinearSettings");

  // Tokens and Presets also render immediately from SWR cache while background refresh is pending.
  await go("#/settings/tokens");
  expect(document.querySelector("[data-settings-skeleton]")).toBe(null);
  expect(document.querySelectorAll('table[aria-label="Tokens"] tr[data-token]').length).toBe(1);
  expect(document.querySelector('[data-settings-refresh][aria-label="Refreshing Tokens"]')).toBeTruthy();
  await release("TokenService/ListTokens");
  await eventually(() => expect(document.querySelector("[data-settings-refresh]")).toBe(null));

  await go("#/settings/pipelines");
  expect(document.querySelector("[data-settings-skeleton]")).toBe(null);
  expect(document.querySelectorAll("[data-pipeline-card]").length).toBe(1);
  expect(document.querySelector('[data-settings-refresh][aria-label="Refreshing Pipelines and agents"]')).toBeTruthy();
  await release("PipelineService/ListPipelines");
  await release("AgentService/ListAgents");
  await eventually(() => expect(document.querySelector("[data-settings-refresh]")).toBe(null));

  // Signing out clears both the SWR resource cache and setup state so the next session cold-loads with skeletons.
  await act(async () => query('button[aria-label="Sign out"]').click());
  await eventually(() => expect(document.querySelector("#token")).toBeTruthy());
  await type("#token", "good");
  await act(async () => query("form button").click());
  await eventually(() => expect(heading()).toBe("Pipelines and agents"));
  expect(document.querySelector("[data-settings-skeleton]"), "Pipelines cache was cleared on sign-out").toBeTruthy();
  expect(document.querySelector("[data-pipeline-card]")).toBe(null);

  await go("#/settings/overview");
  await eventually(() => expect(heading()).toBe("Overview"));
  expect(document.querySelector("[data-settings-skeleton]"), "setup state was cleared on sign-out").toBeTruthy();
});

test("Settings: mutations on cached Projects and Tokens tabs are not overwritten by stale in-flight background GETs", { timeout: 30000 }, async context => {
  const session: Session = { signedIn: true };
  const now = new Date().toISOString();
  let projects: Friendly<typeof c.ProjectSchema>[] = [{ repository: "owner/web", source: c.ProjectSource.APP, addedBy: "alice" }];
  let tokens: Token[] = [{ name: "alice", role: c.TokenRole.OPERATOR, prefix: "mch_1a2b", createdAt: "2026-11-01T12:00:00Z", current: true }];
  let holdRoutes = new Set<string>();
  const pending = new Map<string, (() => void)[]>();

  const makeSetup = () => c.setupPage({
    ready: projects.length > 0,
    checks: [check("GitHub", true), check("Runner", true), check("Projects", projects.length > 0)],
    projects: projects.map(project => ({ ...project })),
    installUrl: "https://github.com/apps/jidokaagent/installations/new",
  });
  const tokenList = () => c.reply(c.ListTokensResponseSchema, c.create(c.ListTokensResponseSchema, { tokens: tokens.map(token => c.apiToken(token)) }));
  // holdOrReply snapshots the pre-mutation response when a read starts, and
  // holds it back while its route is held.
  const holdOrReply = (route: string, snapshot: Response) => {
    if (!holdRoutes.has(route)) return snapshot;
    return new Promise<Response>(resolve => {
      if (!pending.has(route)) pending.set(route, []);
      pending.get(route)?.push(() => resolve(snapshot));
    });
  };

  await mountApp(context, {
    url: "http://localhost/#/settings/tokens",
    fetchImpl: async (url, options = {}) => {
      const answered = shell(url, session);
      if (answered) return answered;
      switch (procedureOf(url)) {
        case "SetupService/GetGitHubSettings": return c.reply(c.GetGitHubSettingsResponseSchema, c.githubSettings({ handle: "jidoka-bot", app: { id: 42n, name: "jidokaagent[bot]" }, repositories: [] }));
        case "SetupService/GetSetup": return holdOrReply("SetupService/GetSetup", c.reply(c.GetSetupResponseSchema, c.create(c.GetSetupResponseSchema, { setup: makeSetup() })));
        case "SetupService/AddProject": {
          const { repository } = connectRequest<{ repository: string }>(url, options);
          projects = [...projects, { repository, source: c.ProjectSource.APP, addedBy: "alice" }];
          return c.reply(c.AddProjectResponseSchema, c.create(c.AddProjectResponseSchema, { setup: makeSetup() }));
        }
        case "SetupService/RemoveProject": {
          const { repository } = connectRequest<{ repository: string }>(url, options);
          projects = projects.filter(project => project.repository !== repository);
          return c.reply(c.RemoveProjectResponseSchema, c.create(c.RemoveProjectResponseSchema, { setup: makeSetup() }));
        }
        case "TokenService/ListTokens": return holdOrReply("TokenService/ListTokens", tokenList());
        case "TokenService/CreateToken": {
          const { name, role } = fromJson(c.CreateTokenRequestSchema, connectRequest(url, options));
          const secret = `mch_abcd${"0".repeat(60)}`;
          const entry: Token = { name, role, prefix: secret.slice(0, 8), createdAt: now };
          tokens = [...tokens, entry];
          return c.reply(c.CreateTokenResponseSchema, c.create(c.CreateTokenResponseSchema, { secret, token: c.apiToken(entry), tokens: tokens.map(token => c.apiToken(token)) }));
        }
        default: return connectFailure("not_found", `no route ${url}`);
      }
    },
  });

  const releaseAll = async (route: string) => {
    await eventually(() => expect((pending.get(route) || []).length > 0, `expected pending request for ${route}`).toBeTruthy());
    const resolvers = (pending.get(route) ?? []).splice(0);
    await act(async () => { for (const resolve of resolvers) resolve(); });
  };

  // Warm the Tokens cache and App's setup state.
  await eventually(() => expect(heading()).toBe("Tokens"));
  await eventually(() => expect(document.querySelectorAll('table[aria-label="Tokens"] tr[data-token]').length).toBe(1));
  await go("#/settings/github");
  await eventually(() => expect(heading()).toBe("GitHub"));

  // Tokens: return to cached tab with mount-time GET held, create a token before the GET resolves.
  holdRoutes = new Set(["TokenService/ListTokens", "SetupService/GetSetup"]);
  await go("#/settings/tokens");
  expect(heading()).toBe("Tokens");
  expect(document.querySelectorAll('table[aria-label="Tokens"] tr[data-token]').length).toBe(1);
  await eventually(() => expect((pending.get("TokenService/ListTokens") || []).length).toBe(1));

  await act(async () => required(queryAll("button").find(button => button.textContent?.includes("New token")), "a New token button").click());
  await type("#token-name", "mac-mini");
  await act(async () => query('[data-token-form] button[type="submit"]').click());
  await eventually(() => expect(document.querySelectorAll('table[aria-label="Tokens"] tr[data-token]').length).toBe(2));
  expect(query('[aria-label="Tokens"]').textContent).toMatch(/mac-mini/);

  // Resolving the stale pre-mutation GET must not clobber component state or resourceCache.
  await releaseAll("TokenService/ListTokens");
  await act(async () => new Promise(resolve => setTimeout(resolve, 40)));
  expect(document.querySelectorAll('table[aria-label="Tokens"] tr[data-token]').length).toBe(2);
  expect(query('[aria-label="Tokens"]').textContent).toMatch(/mac-mini/);

  await go("#/settings/github");
  await eventually(() => expect(heading()).toBe("GitHub"));
  await go("#/settings/tokens");
  expect(heading()).toBe("Tokens");
  expect(document.querySelectorAll('table[aria-label="Tokens"] tr[data-token]').length, "resourceCache kept the created token").toBe(2);
  expect(query('[aria-label="Tokens"]').textContent).toMatch(/mac-mini/);
  await releaseAll("TokenService/ListTokens");

  // Projects: mount with cached setup while mount-time GET is held, add a project before the GET resolves.
  await go("#/settings/projects");
  expect(heading()).toBe("Projects");
  expect(document.querySelectorAll("[data-project]").length).toBe(1);
  await eventually(() => expect((pending.get("SetupService/GetSetup") || []).length).toBe(1));

  await type("#project-repo", "owner/api");
  await act(async () => query("form[data-project-add] button").click());
  await eventually(() => expect(document.querySelectorAll("[data-project]").length).toBe(2));
  expect(query("section[aria-label='Projects']").textContent).toMatch(/owner\/api/);

  // Resolving the stale mount-time GET must not clobber local or App setup state.
  await releaseAll("SetupService/GetSetup");
  await act(async () => new Promise(resolve => setTimeout(resolve, 40)));
  expect(document.querySelectorAll("[data-project]").length).toBe(2);
  expect(query("section[aria-label='Projects']").textContent).toMatch(/owner\/api/);

  // Switching away and back proves App's setup state also retained the mutation.
  await go("#/settings/github");
  await eventually(() => expect(heading()).toBe("GitHub"));
  await go("#/settings/projects");
  expect(heading()).toBe("Projects");
  expect(document.querySelectorAll("[data-project]").length, "App setup state kept the added project").toBe(2);
  expect(query("section[aria-label='Projects']").textContent).toMatch(/owner\/api/);
  await releaseAll("SetupService/GetSetup");

  // Projects: trigger a focus refresh() GET, remove a project before it resolves, then resolve the stale refresh().
  await act(async () => window.dispatchEvent(new window.Event("focus")));
  await eventually(() => expect((pending.get("SetupService/GetSetup") || []).length).toBe(1));

  await act(async () => query('[aria-label="Remove owner/api"]').click());
  await confirmIn("Remove owner/api?", "Remove repository");
  await eventually(() => expect(document.querySelectorAll("[data-project]").length).toBe(1));
  expect(query("section[aria-label='Projects']").textContent).not.toMatch(/owner\/api/);

  await releaseAll("SetupService/GetSetup");
  await act(async () => new Promise(resolve => setTimeout(resolve, 40)));
  expect(document.querySelectorAll("[data-project]").length, "stale focus refresh did not re-add removed project").toBe(1);
  expect(query("section[aria-label='Projects']").textContent).not.toMatch(/owner\/api/);

  // A subsequent focus refresh started after the mutation still applies newer server state.
  holdRoutes = new Set();
  projects = [...projects, { repository: "owner/mobile", source: c.ProjectSource.APP, addedBy: "alice" }];
  await act(async () => window.dispatchEvent(new window.Event("focus")));
  await eventually(() => expect(query("section[aria-label='Projects']").textContent).toMatch(/owner\/mobile/));
});

test("Settings surfaces linear.projects, github_issues and reload copy", { timeout: 30000 }, async context => {
  const session: Session = { signedIn: true };
  let linearMode = "projects_only";
  let githubIssuesEnabled = true;

  await mountApp(context, {
    url: "http://localhost/#/settings/overview",
    fetchImpl: async url => {
      const answered = shell(url, session);
      if (answered) return answered;
      switch (procedureOf(url)) {
        case "SetupService/ListRepositories": return c.reply(c.ListRepositoriesResponseSchema, c.listRepositories(["owner/app"]));
        case "SetupService/GetSetup": return c.reply(c.GetSetupResponseSchema, c.getSetup({
          ready: true,
          checks: [
            check("GitHub", true),
            check("Runner", true),
            check("Projects", true),
            { name: "Linear", ok: true, required: false, detail: "On. Issues assigned to the Jidoka app start jobs." },
            githubIssuesEnabled
              ? { name: "GitHub Issues", ok: true, required: false, detail: 'On. Open issues labeled "jidoka" in 2 watched repositories start jobs.' }
              : { name: "GitHub Issues", ok: false, required: false, detail: "Off. This is optional.", fix: "Add a github_issues section to config.yaml with allowed_users to start jobs from labeled GitHub issues.", link: "https://example.com/github-issues.md#set-it-up" },
          ],
          projects: [{ repository: "owner/app", source: c.ProjectSource.CONFIG }],
        }));
        case "SetupService/GetGitHubSettings": return c.reply(c.GetGitHubSettingsResponseSchema, c.githubSettings({
          handle: "jidoka-bot",
          autoMerge: true,
          issues: githubIssuesEnabled
            ? {
                enabled: true,
                label: "jidoka",
                inProgressLabel: "in-progress",
                allowedUsers: ["alice", "bob"],
                repositories: ["owner/app", "owner/docs"],
                pipeline: "default",
                pollInterval: 60000,
                maxJobsPerHour: 10,
                docs: "https://example.com/github-issues.md#set-it-up",
              }
            : { enabled: false, docs: "https://example.com/github-issues.md#set-it-up" },
          repositories: [{ repository: "owner/app", defaultBranch: "main", protected: true, admin: false, warnings: [] }],
        }));
        case "SetupService/GetLinearSettings": return c.reply(c.GetLinearSettingsResponseSchema, c.linearSettings({
          enabled: true,
          appUserId: "app-1",
          allowedUsers: ["alice-id"],
          pipeline: "default",
          projects: [{ project: "Jidoka", repository: "owner/app" }],
          teams: linearMode === "projects_only" ? [] : [{ team: "ENG", repository: "owner/eng" }],
          pollInterval: 60000,
          maxJobsPerHour: 20,
          credentialEnv: ["LINEAR_CLIENT_ID", "LINEAR_CLIENT_SECRET"],
          renews: true,
          docs: "https://example.com/linear.md#set-it-up",
        }));
        default:
      }
      if (isPipelinesCall(url, "ListPipelines")) return c.reply(c.ListPipelinesResponseSchema, c.listPipelines({
        defaultPipeline: "release",
        pipelines: [
          c.pipelineSpec({
            name: "release",
            description: "Build, pause for approval, and trigger deploy.",
            runsOn: ["macos", "release"],
            timeout: 3600000,
            inputs: [
              { name: "channel", description: "Target channel", defaultValue: "stable" },
              { name: "notes", defaultValue: "" },
              { name: "version", description: "Release tag to build" },
            ],
            onMerge: [{ pipeline: "notify", inputs: { env: "prod", channel: "releases" } }],
            steps: [
              { name: "build", run: "build.sh" },
              { name: "approve-prod", gate: { message: "Promote to production?", timeout: 86400000, details: "smoke.md" } },
              { name: "deploy-staging", trigger: { pipeline: "deploy", inputs: { region: "us-east", env: "staging" } } },
            ],
          }),
        ],
      }));
      if (isAgentsCall(url, "ListAgents")) return c.reply(c.ListAgentsResponseSchema, c.listAgents());
      return connectFailure("not_found", `no route ${url}`);
    },
  });

  // Overview shows the optional GitHub Issues check linking to GitHub settings.
  await eventually(() => expect(heading()).toBe("Overview"));
  await eventually(() => expect(document.querySelector("[data-setup-checks]")?.textContent || "").toMatch(/GitHub Issues.*Open issues labeled "jidoka" in 2 watched repositories/));
  expect(document.querySelectorAll('a[aria-label="Open GitHub settings"][href="#/settings/github"]').length >= 2).toBeTruthy();

  // Settings → GitHub shows github_issues configuration when enabled and setup instructions when disabled.
  await go("#/settings/github");
  await eventually(() => expect(heading()).toBe("GitHub"));
  await eventually(() => expect(document.querySelector('[aria-labelledby="github-issues-title"]')).toBeTruthy());
  const issuesSection = () => query('[aria-labelledby="github-issues-title"]').textContent;
  expect(issuesSection()).toMatch(/GitHub Issues.*On/);
  expect(issuesSection()).toMatch(/Trigger label.*jidoka/);
  expect(issuesSection()).toMatch(/In-progress label.*in-progress/);
  expect(issuesSection()).toMatch(/Watched repositories.*owner\/app.*owner\/docs/);
  expect(issuesSection()).toMatch(/Allowed users.*alice.*bob/);
  expect(issuesSection()).toMatch(/Pipeline.*default/);
  expect(issuesSection()).toMatch(/Poll interval.*Every 1m/);
  expect(issuesSection()).toMatch(/Limit.*10 jobs an hour/);

  githubIssuesEnabled = false;
  await go("#/settings/overview");
  await eventually(() => expect(document.querySelector("[data-setup-checks]")?.textContent || "").toMatch(/Not set upGitHub Issues.*Off\. This is optional\./));
  await go("#/settings/github");
  await eventually(() => expect(issuesSection()).toMatch(/GitHub Issues.*Off/));
  expect(issuesSection()).toMatch(/github_issues.*allowed_users.*jidoka reload/);

  // Settings → Linear shows linear.projects without a misleading "No teams are mapped" message.
  await go("#/settings/linear");
  await eventually(() => expect(heading()).toBe("Linear"));
  await eventually(() => expect(document.querySelector('[aria-labelledby="linear-projects-title"]')).toBeTruthy());
  expect(query('[aria-labelledby="linear-projects-title"]').textContent).toMatch(/Jidoka.*owner\/app/);
  expect(document.querySelector('[aria-labelledby="teams-title"]'), "project-only config hides empty teams section").toBe(null);
  expect(query('[data-settings-page="linear"]').textContent).not.toMatch(/No teams are mapped/);

  // When both projects and teams are mapped, both sections render with precedence copy.
  linearMode = "both";
  await go("#/settings/github");
  await eventually(() => expect(heading()).toBe("GitHub"));
  await go("#/settings/linear");
  await eventually(() => expect(document.querySelector('[aria-labelledby="teams-title"]')).toBeTruthy());
  expect(query('[aria-labelledby="linear-projects-title"]').textContent).toMatch(/take precedence over team mappings/);
  expect(query('[aria-labelledby="linear-projects-title"]').textContent).toMatch(/Jidoka.*owner\/app/);
  expect(query('[aria-labelledby="teams-title"]').textContent).toMatch(/ENG.*owner\/eng/);
});

async function type(selector: string, value: string) {
  const element = query<HTMLInputElement>(selector);
  const setter = required(Object.getOwnPropertyDescriptor(Object.getPrototypeOf(element), "value")?.set, "a value setter");
  await act(async () => {
    setter.call(element, value);
    element.dispatchEvent(new window.Event("input", { bubbles: true }));
  });
}

// confirmIn presses a button inside the confirm-in-place group named label.
async function confirmIn(label: string, button: string) {
  await eventually(() => expect(document.querySelector(`[role="group"][aria-label="${label}"]`), `expected to be asked "${label}"`).toBeTruthy());
  await act(async () => required(queryAll("button", query(`[role="group"][aria-label="${label}"]`)).find(found => found.textContent === button), `a ${button} button`).click());
}

async function eventually(check: () => void, attempts = 60) {
  for (let i = 0; i < attempts; i++) {
    try { check(); return; } catch (error) { if (i === attempts - 1) throw error; }
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }
}
