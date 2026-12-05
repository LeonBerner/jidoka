import assert from "node:assert/strict";
import test from "node:test";
import { act } from "react";
import { JSDOM } from "jsdom";
import { testVite } from "./test-vite.js";
import { connectFailure, connectReply, connectRequest, contract, isAgentsCall, isListRunners, isPipelinesCall } from "./test-fixtures.js";

const c = await contract();

// The factory's files as the API names their state, for the ones a test marks.
const fileStatuses = { edited: "FACTORY_FILE_STATUS_EDITED", outdated: "FACTORY_FILE_STATUS_OUTDATED", missing: "FACTORY_FILE_STATUS_MISSING" };

const check = (name, ok, required = true) => ({ name, ok, required, detail: `${name} detail`, fix: ok ? "" : `Fix ${name}` });

// procedureOf names the method a request calls, such as "SetupService/GetSetup".
// A Connect read carries its request in the query, so the path alone names it.
const procedureOf = url => String(url).split("?")[0].replace("/api/jidoka.v1.", "");

// shell answers what the app asks outside Settings: who is signed in, and the
// pages the shell polls. It returns nothing for any other call. A session that
// is not signed in is refused every call but the ones that sign in.
function shell(url, session) {
  const name = procedureOf(url);
  if (name === "IdentityService/GetAuthStatus") return c.reply(c.GetAuthStatusResponseSchema, c.authStatus({ authenticated: session.signedIn }));
  if (name === "IdentityService/SignIn") { session.signedIn = true; return connectReply({ tokenName: "alice" }); }
  if (name === "IdentityService/SignOut") { session.signedIn = false; return connectReply({}); }
  if (!session.signedIn) return connectFailure("unauthenticated", "a token is required");
  if (name === "IdentityService/GetMe") return c.reply(c.GetMeResponseSchema, c.me());
  if (name === "SetupService/ListRepositories") return connectReply({ repositories: [] });
  if (isListRunners(url)) return connectReply({ runners: [], queue: { waiting: 0 } });
  if (name === "JobService/ListJobs") return connectReply({ doneTotal: 0 });
  return undefined;
}

// mountApp starts the app in a fresh DOM at url, every request answered by
// fetchImpl, and unmounts it when the test ends.
async function mountApp(context, { url, fetchImpl, copied }) {
  const dom = new JSDOM('<div id="root"></div>', { url, pretendToBeVisual: true });
  const previous = new Map();
  for (const name of ["window", "document", "navigator", "localStorage", "Event", "MouseEvent", "HTMLElement", "getComputedStyle", "requestAnimationFrame", "cancelAnimationFrame", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }
  if (copied) Object.defineProperty(dom.window.navigator, "clipboard", { configurable: true, value: { writeText: async value => { copied.text = value; } } });
  globalThis.fetch = fetchImpl;
  const server = await testVite();
  let root;
  context.after(async () => {
    globalThis.IS_REACT_ACT_ENVIRONMENT = true;
    await act(async () => root?.unmount());
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else delete globalThis[name];
    }
  });
  globalThis.IS_REACT_ACT_ENVIRONMENT = false;
  root = (await server.ssrLoadModule("/src/main.tsx")).appRoot;
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;
}

const heading = () => document.querySelector("h1")?.textContent;
const go = async hash => act(async () => {
  window.location.hash = hash;
  window.dispatchEvent(new window.HashChangeEvent("hashchange"));
});

test("Settings: a new install opens on the overview, each page has a route, and projects and tokens change", { timeout: 30000 }, async context => {
  const session = { signedIn: true };
  let projects = [];
  let runner = false;
  let linear = false;
  let factoryUpdates = [];
  const added = [];
  const created = [];
  const regenerated = [];
  const revoked = [];
  const copied = { text: "" };
  const setup = () => ({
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
    ...(factoryUpdates.length ? { factoryUpdates: factoryUpdates.map(file => ({ path: file.path, status: fileStatuses[file.status] })) } : {}),
  });
  const now = new Date().toISOString();
  let tokens = [
    { name: "alice", role: "TOKEN_ROLE_OPERATOR", prefix: "mch_1a2b", createdAt: "2026-11-01T12:00:00Z", lastUsedAt: now, current: true },
    { name: "vm-runner", role: "TOKEN_ROLE_RUNNER", createdAt: "2026-11-02T12:00:00Z" },
    { name: "old", role: "TOKEN_ROLE_ANY", createdAt: "2026-10-01T12:00:00Z", revokedAt: "2026-10-05T12:00:00Z" },
  ];
  await mountApp(context, {
    url: "http://localhost/#/",
    copied,
    fetchImpl: async (url, options = {}) => {
      const answered = shell(url, session);
      if (answered) return answered;
      switch (procedureOf(url)) {
        case "SetupService/GetSetup": return connectReply({ setup: setup() });
        case "SetupService/AddProject": {
          const { repository } = connectRequest(url, options);
          added.push(repository);
          if (repository === "owner/missing") return connectFailure("invalid_argument", "the GitHub App is not installed on owner/missing");
          projects = [{ repository, source: "PROJECT_SOURCE_APP", addedBy: "alice" }];
          return connectReply({ setup: setup() });
        }
        case "SetupService/RemoveProject":
          projects = [];
          return connectReply({ setup: setup() });
        case "SetupService/GetGitHubSettings": return connectReply({
          handle: "jidoka-bot", autoMerge: true, app: { id: "42", name: "jidokaagent[bot]", installUrl: "https://github.com/apps/jidokaagent/installations/new" },
          repositories: [
            { repository: "owner/web", defaultBranch: "main", protected: true, admin: false, warnings: [] },
            { repository: "owner/api", defaultBranch: "trunk", protected: false, admin: true, warnings: ["trunk has no branch protection, and auto-merge is on.", "The login is an admin here."] },
          ],
        });
        case "SetupService/GetLinearSettings": return connectReply(linear
          ? { enabled: true, appUserId: "app-1", allowedUsers: ["alice@example.com"], pipeline: "default", pollInterval: "60s", maxJobsPerHour: 10, credentialEnv: ["LINEAR_CLIENT_ID", "LINEAR_CLIENT_SECRET"], renews: true, docs: "https://example.com/linear.md#set-it-up" }
          : { enabled: false, credentialEnv: ["LINEAR_CLIENT_ID", "LINEAR_CLIENT_SECRET"], renews: true, docs: "https://example.com/linear.md#set-it-up" });
        case "TokenService/ListTokens": return connectReply({ tokens });
        case "TokenService/CreateToken": {
          const { name, role, scope } = connectRequest(url, options);
          created.push(scope ? { name, role, scope } : { name, role });
          if (tokens.some(token => token.name === name && !token.revokedAt)) return connectFailure("already_exists", "an active token with this name exists");
          const secret = `mch_abcd${"0".repeat(60)}`;
          const entry = { name, role, ...(scope ? { scope } : {}), prefix: secret.slice(0, 8), createdAt: now };
          tokens = [...tokens, entry];
          return connectReply({ secret, token: entry, tokens });
        }
        case "TokenService/RegenerateToken": {
          const { name } = connectRequest(url, options);
          regenerated.push(name);
          const existing = tokens.find(token => token.name === name && !token.revokedAt);
          if (!existing) return connectFailure("not_found", `no active token is named ${name}`);
          const secret = `mch_ef99${"1".repeat(60)}`;
          const entry = { name, role: existing.role, ...(existing.scope ? { scope: existing.scope } : {}), prefix: secret.slice(0, 8), createdAt: now, ...(existing.current ? { current: true } : {}) };
          tokens = [...tokens.map(token => token === existing ? { ...token, revokedAt: now, current: false } : token), entry];
          return connectReply({ secret, token: entry, tokens });
        }
        case "TokenService/RevokeToken": {
          const { name } = connectRequest(url, options);
          revoked.push(name);
          tokens = tokens.map(token => token.name === name && !token.revokedAt ? { ...token, revokedAt: now } : token);
          if (name === "alice") session.signedIn = false;
          return connectReply({ tokens });
        }
        default:
      }
      if (isPipelinesCall(url, "ListPipelines")) return connectReply({
        defaultPipeline: "default",
        pipelines: [
          {
            name: "default",
            description: "Implement and open a pull request.",
            timeout: "3600s",
            steps: [
              { name: "checkout", run: "checkout.sh", scripts: [{ path: "scripts/checkout.sh", content: "#!/bin/sh\ngit clone repo\n" }], timeout: "300s" },
              { name: "implement", run: "jidoka agent implement", agents: [{ name: "implement", harness: "claude", model: "opus" }] },
              { name: "review", run: "review.sh", scripts: [{ path: "scripts/review.sh", content: "#!/bin/sh\njidoka agent review\n" }], agents: [{ name: "review", harness: "claude", model: "sonnet" }] },
            ],
          },
          {
            name: "neon",
            description: "Default pipeline on Antigravity.",
            extends: "default",
            harness: "agy",
            model: "gemini-4-neon-high",
            timeout: "3600s",
            steps: [
              { name: "checkout", run: "checkout.sh", scripts: [{ path: "scripts/checkout.sh", content: "#!/bin/sh\ngit clone repo\n" }], timeout: "300s" },
              { name: "implement", run: "jidoka agent implement", agents: [{ name: "implement", harness: "agy", model: "gemini-4-neon-high" }] },
              { name: "review", run: "review.sh", scripts: [{ path: "scripts/review.sh", content: "#!/bin/sh\njidoka agent review\n" }], agents: [{ name: "review", harness: "claude", model: "opus" }] },
            ],
          },
        ],
        factoryUpdates: factoryUpdates.map(file => ({ path: file.path, status: fileStatuses[file.status] })),
      });
      if (isAgentsCall(url, "ListAgents")) return connectReply({
        agents: [
          {
            name: "implement",
            harness: "claude",
            model: "opus",
            prompt: "Implement the requested change with tests.",
            uses: [
              { pipeline: "default", step: "implement", harness: "claude", model: "opus" },
              { pipeline: "neon", step: "implement", harness: "agy", model: "gemini-4-neon-high" },
            ],
          },
          {
            name: "review",
            harness: "claude",
            model: "sonnet",
            prompt: "Review the diff carefully.",
            uses: [
              { pipeline: "default", step: "review", harness: "claude", model: "sonnet" },
              { pipeline: "neon", step: "review", harness: "claude", model: "opus" },
            ],
          },
          {
            name: "implement-legacy",
            harness: "codex",
            model: "gpt-5",
            prompt: "Implement the requested change with tests.",
            uses: [{ pipeline: "legacy", step: "implement", harness: "codex", model: "gpt-5" }],
          },
          {
            name: "spec-writer",
            harness: "agy",
            prompt: "Write a detailed specification.",
            uses: [{ pipeline: "spec", step: "write", harness: "agy" }],
          },
          {
            name: "unused-codex",
            harness: "codex",
            prompt: "Legacy unused instructions.",
          },
        ],
      });
      return connectFailure("not_found", `no route ${url}`);
    },
  });

  const marked = () => document.querySelector('[data-settings-nav] a[aria-current="page"]')?.textContent;

  // A new install opens on the overview until every required step is done.
  await eventually(() => assert.equal(window.location.hash, "#/settings/overview"));
  window.dispatchEvent(new window.HashChangeEvent("hashchange"));
  await eventually(() => assert.equal(heading(), "Overview"));
  assert.equal(marked(), "Overview");
  assert.equal(document.querySelector("[data-settings-nav] [data-settings-attention]").getAttribute("aria-label"), "Setup needs attention", "the overview topic says setup waits, with an icon and words");
  assert.equal(document.querySelector('nav[aria-label="Primary"] a[aria-current="page"]').textContent, "Settings");
  assert.deepEqual([...document.querySelectorAll("[data-settings-nav] a")].map(link => link.getAttribute("href")), ["#/settings/overview", "#/settings/projects", "#/settings/github", "#/settings/linear", "#/settings/tokens", "#/settings/team", "#/settings/pipelines", "#/settings/account"]);
  await eventually(() => assert.match(document.querySelector("[data-settings-sub]").textContent, /1 of 3 required steps/));
  assert.ok(document.querySelector('[aria-label="Settings need attention"]'));
  assert.ok(document.querySelector('a[aria-label="Open Projects settings"][href="#/settings/projects"]'));
  assert.ok(document.querySelector('a[aria-label="Open Runners"][href="#/runners"]'), "the runner check links to the runners page");

  // A runner started elsewhere shows up when the window comes back into focus.
  runner = true;
  await act(async () => window.dispatchEvent(new window.Event("focus")));
  await eventually(() => assert.match(document.querySelector("[data-settings-sub]").textContent, /2 of 3 required steps/));
  assert.match(document.querySelector("[data-setup-checks]").textContent, /Fix Projects/);

  // The old setup page redirects to the overview.
  await go("#/jobs");
  await eventually(() => assert.equal(heading(), "Jobs"));
  await go("#/setup");
  await eventually(() => assert.equal(window.location.hash, "#/settings/overview"));
  await eventually(() => assert.equal(heading(), "Overview"));

  // Projects: add and remove.
  await go("#/settings/projects");
  await eventually(() => assert.equal(heading(), "Projects"));
  assert.equal(marked(), "Projects");
  await eventually(() => assert.ok(document.querySelector("#project-repo")));
  await type("#project-repo", "not a repo");
  assert.equal(document.querySelector("form[data-project-add] button").disabled, true);
  await type("#project-repo", "owner/missing");
  await act(async () => document.querySelector("form[data-project-add] button").click());
  await eventually(() => assert.match(document.querySelector('[role="alert"]').textContent, /not installed on owner\/missing/));
  await type("#project-repo", "https://github.com/owner/web");
  await act(async () => document.querySelector("form[data-project-add] button").click());
  await eventually(() => assert.match(document.querySelector("[data-project]")?.textContent || "", /owner\/webAdded by alice/));
  assert.deepEqual(added, ["owner/missing", "owner/web"]);
  assert.equal(document.querySelector('[aria-label="Settings need attention"]'), null);
  await act(async () => document.querySelector('[aria-label="Remove owner/web"]').click());
  await confirmIn("Remove owner/web?", "Remove repository");
  await eventually(() => assert.match(document.querySelector('[data-slot="empty-state"]').textContent, /No projects yet/));

  // GitHub: on the tokens, the app, auto-merge, and each misconfigured branch
  // saying what is wrong with a link to the guide that fixes it.
  await go("#/settings/github");
  await eventually(() => assert.equal(heading(), "GitHub"));
  assert.equal(marked(), "GitHub");
  const connection = () => document.querySelector("[data-github-connection]")?.textContent || "";
  await eventually(() => assert.match(connection(), /jidokaagent\[bot\]/));
  assert.match(document.querySelector("[data-settings-sub]").textContent, /1 repository needs a look/);
  assert.match(connection(), /Auto-merge.*On/);
  assert.equal(document.querySelector("[data-github-connection] [data-slot=status-badge]").dataset.andon, "done", "on is a StatusBadge in the done colours");
  const install = [...document.querySelectorAll("header a")].find(link => /Install the GitHub App/.test(link.textContent));
  assert.equal(install.getAttribute("href"), "https://github.com/apps/jidokaagent/installations/new");
  assert.deepEqual([...document.querySelectorAll("[data-branch]")].map(row => row.querySelector("[data-slot=status-badge]")).map(badge => [badge.textContent, badge.dataset.andon]), [["Protected", "done"], ["Not protected", "attention"]]);
  const problems = [...document.querySelectorAll('[data-branch="owner/api"] [data-slot=problem]')];
  assert.deepEqual(problems.map(problem => problem.querySelector("a").textContent.replace(" (opens in a new tab)", "")), ["Protect the branch", "Use a login with write access"]);
  assert.match(problems[0].querySelector("a").getAttribute("href"), /docs\.github\.com.*branch-protection-rule/);
  assert.match(problems[1].querySelector("a").getAttribute("href"), /credentials\.md#github-token-scopes/);
  assert.equal(document.querySelector('[data-branch="owner/web"] [data-slot=problem]'), null, "a protected branch says nothing is wrong");

  // Linear: off, and how to turn it on.
  await go("#/settings/linear");
  await eventually(() => assert.equal(heading(), "Linear"));
  assert.equal(marked(), "Linear");
  await eventually(() => assert.match(document.querySelector("[data-linear-howto]")?.textContent || "", /LINEAR_CLIENT_ID and LINEAR_CLIENT_SECRET/));
  assert.equal(document.querySelector("header [data-slot=status-badge]").textContent, "Off");
  assert.equal(document.querySelector("header [data-slot=status-badge]").dataset.andon, "cancelled", "off is the grey of something stopped on purpose");
  const guide = document.querySelector("[data-linear-howto] a");
  assert.equal(guide.getAttribute("href"), "https://example.com/linear.md#set-it-up");
  assert.match(guide.textContent, /setup guide/);

  // Linear on, with no projects or teams mapped, says so, and links the guide that maps them.
  linear = true;
  await go("#/settings/github");
  await eventually(() => assert.equal(heading(), "GitHub"));
  await go("#/settings/linear");
  await eventually(() => assert.match(document.querySelector("[data-linear-intake]")?.textContent || "", /app-1/));
  assert.equal(document.querySelector("[data-linear-mapping]"), null);
  const unmapped = document.querySelector("[data-slot=empty-state]");
  assert.match(unmapped.textContent, /No projects or teams are mapped/);
  assert.match(unmapped.querySelector("a").getAttribute("href"), /linear\.md#which-repository-a-job-runs-in/);

  await go("#/settings/presets");
  await eventually(() => assert.equal(window.location.hash, "#/settings/pipelines"));
  await eventually(() => assert.equal(heading(), "Pipelines and agents"));
  assert.equal(marked(), "Pipelines and agents");
  await eventually(() => assert.equal(document.querySelectorAll("[data-pipeline-card]").length, 2));
  assert.equal(document.querySelector("[data-factory-warning]"), null, "no factory warning when up to date");

  // Outdated factory files warn on Settings overview and on Pipelines and agents.
  factoryUpdates = [
    { path: "agents/publish.md", status: "edited" },
    { path: "scripts/publish.sh", status: "outdated" },
    { path: "scripts/revise.sh", status: "missing" },
  ];
  await go("#/settings/overview");
  await eventually(() => assert.equal(heading(), "Overview"));
  await eventually(() => assert.match(document.querySelector("[data-setup-checks]")?.textContent || "", /Out of dateFactory/));
  assert.match(document.querySelector("[data-setup-checks]").textContent, /jidoka factory upgrade/);
  assert.ok(document.querySelector('a[aria-label="Open Pipelines and agents"][href="#/settings/pipelines"]'));
  assert.ok(document.querySelector('[aria-label="Factory files are out of date"]'));
  await go("#/settings/pipelines");
  await eventually(() => assert.equal(heading(), "Pipelines and agents"));
  await eventually(() => assert.ok(document.querySelector("[data-factory-warning]")));
  const warningText = document.querySelector("[data-factory-warning]").textContent;
  assert.match(warningText, /3 factory files are out of date/);
  assert.match(warningText, /jidoka factory upgrade/);
  assert.match(warningText, /jidoka reload/);
  assert.doesNotMatch(warningText, /restart the control plane/);
  assert.match(document.querySelector("[data-settings-page] > p").textContent, /jidoka reload/);
  assert.doesNotMatch(document.querySelector("[data-settings-page] > p").textContent, /restart the control plane/);
  assert.match(warningText, /agents\/publish\.md \(edited locally\)/);
  assert.match(warningText, /scripts\/publish\.sh/);
  assert.match(warningText, /scripts\/revise\.sh \(missing\)/);
  factoryUpdates = [];

  // Tokens: active tokens are a table, revoked ones fold away, prefixes and "No prefix" show on rows, and tokens can be created, regenerated and revoked.
  const activeRows = () => [...document.querySelectorAll('table[aria-label="Tokens"] tbody tr[data-token]')];
  const confirmButton = (group, name) => [...document.querySelectorAll(`[aria-label="${group}"] button`)].find(button => button.textContent === name);
  const revokedFold = () => [...document.querySelectorAll("details")].find(details => details.querySelector("summary").textContent.includes("Revoked tokens"));
  await go("#/settings/tokens");
  await eventually(() => assert.equal(heading(), "Tokens"));
  assert.equal(marked(), "Tokens");
  await eventually(() => assert.equal(activeRows().length, 2));
  assert.equal(revokedFold().open, false, "revoked tokens are folded away by default");
  assert.match(document.querySelector("[data-settings-sub]").textContent, /2 active tokens, 1 revoked/);
  assert.match(activeRows()[0].textContent, /alice.*You.*Person.*mch_1a2b…/);
  assert.match(activeRows()[1].textContent, /vm-runner.*Runner.*No prefix/);

  // Opening the fold shows revoked tokens without actions; closing it folds them away again.
  assert.match(revokedFold().querySelector("summary").textContent, /Revoked tokens1 token/);
  await act(async () => revokedFold().querySelector("summary").click());
  assert.equal(revokedFold().open, true);
  assert.equal(document.querySelectorAll('table[aria-label="Revoked tokens"] tr[data-revoked]').length, 1);
  assert.match(document.querySelector('table[aria-label="Revoked tokens"] tr[data-revoked]').textContent, /old.*Person and runner/);
  assert.equal(document.querySelector('[aria-label="Revoke old"]'), null, "a revoked token cannot be revoked again");
  await act(async () => revokedFold().querySelector("summary").click());
  assert.equal(revokedFold().open, false);

  // Creating a new token offers Person, two bots and Runner, shows the full value once in a read-only field with a CopyButton, and adds its row with a prefix.
  const newToken = () => [...document.querySelectorAll("button")].find(button => button.textContent === "New token");
  await act(async () => newToken().click());
  assert.equal(newToken(), undefined, "New token hides while its form is open");
  assert.equal(document.activeElement, document.querySelector("#token-name"), "the form takes the focus");
  assert.deepEqual(
    [...document.querySelectorAll("#token-role option")].map(option => option.textContent),
    ["Person (full access)", "Bot that runs jobs (MCP and API)", "Bot that reads (MCP and API)", "Runner"],
  );
  await type("#token-name", "a/b");
  assert.match(document.querySelector("#token-name-note").textContent, /cannot contain \//);
  assert.equal(document.querySelector("#token-name").getAttribute("aria-invalid"), "true");
  assert.equal(document.querySelector("[data-token-form] button[type=submit]").disabled, true);
  await type("#token-name", "mac-mini");
  await act(async () => {
    const select = document.querySelector("#token-role");
    select.value = "runner";
    select.dispatchEvent(new window.Event("change", { bubbles: true }));
  });
  assert.match(document.querySelector("#token-role-note").textContent, /Polls for runs/);
  await act(async () => document.querySelector("[data-token-form] button[type=submit]").click());
  await eventually(() => assert.ok(document.querySelector('[aria-label="New token value"]')));
  assert.deepEqual(created, [{ name: "mac-mini", role: "TOKEN_ROLE_RUNNER" }]);
  assert.equal(document.querySelector("[data-token-form]"), null, "the form closes once the token is made");
  const reveal = document.querySelector('[aria-label="New token value"]');
  assert.match(reveal.textContent, /Copy the token for mac-mini now/);
  assert.match(reveal.textContent, /won’t be shown again/);
  assert.equal(reveal.querySelector('[data-slot="banner"]').dataset.andon, "attention", "the secret leads on the attention tint");
  const secretField = reveal.querySelector('input[aria-label="Token for mac-mini"]');
  assert.equal(secretField.value, `mch_abcd${"0".repeat(60)}`);
  assert.equal(secretField.readOnly, true);
  assert.equal(document.activeElement, secretField, "the secret takes the focus");
  await act(async () => reveal.querySelector('button[aria-label="Copy token"]').click());
  assert.equal(copied.text, `mch_abcd${"0".repeat(60)}`);
  await eventually(() => assert.match(reveal.querySelector('[data-slot="copy-status"]').textContent, /Copied/));
  assert.equal(activeRows().length, 3);
  assert.match(activeRows()[2].textContent, /mac-mini.*Runner.*mch_abcd…/);
  await act(async () => secretField.dispatchEvent(new window.KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
  assert.ok(document.querySelector('[aria-label="New token value"]'), "Escape does not throw the secret away");
  const done = () => [...document.querySelectorAll('[aria-label="New token value"] button')].find(button => button.textContent === "Done");
  await act(async () => done().click());
  assert.equal(document.querySelector('[aria-label="New token value"]'), null);
  assert.equal(document.activeElement, newToken(), "putting the secret away gives the focus to New token");

  // Cancel, or Escape in the form, closes it and gives the focus back to New token.
  await act(async () => newToken().click());
  await act(async () => document.querySelector("#token-name").dispatchEvent(new window.KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
  assert.equal(document.querySelector("[data-token-form]"), null);
  assert.equal(document.activeElement, newToken());

  // Creating scoped bot tokens sends the operator role with the run or read scope and shows scope badges on each row.
  await act(async () => newToken().click());
  await type("#token-name", "grokbot");
  await act(async () => {
    const select = document.querySelector("#token-role");
    select.value = "operator:run";
    select.dispatchEvent(new window.Event("change", { bubbles: true }));
  });
  await act(async () => document.querySelector("[data-token-form] button[type=submit]").click());
  await eventually(() => assert.equal(activeRows().length, 4));
  assert.deepEqual(created[1], { name: "grokbot", role: "TOKEN_ROLE_OPERATOR", scope: "TOKEN_SCOPE_RUN" });
  assert.match(activeRows()[3].textContent, /grokbot.*Bot.*Runs jobs.*mch_abcd…/);
  await act(async () => done().click());

  await act(async () => newToken().click());
  await type("#token-name", "watcher");
  await act(async () => {
    const select = document.querySelector("#token-role");
    select.value = "operator:read";
    select.dispatchEvent(new window.Event("change", { bubbles: true }));
  });
  await act(async () => document.querySelector("[data-token-form] button[type=submit]").click());
  await eventually(() => assert.equal(activeRows().length, 5));
  assert.deepEqual(created[2], { name: "watcher", role: "TOKEN_ROLE_OPERATOR", scope: "TOKEN_SCOPE_READ" });
  assert.match(activeRows()[4].textContent, /watcher.*Bot.*Read only.*mch_abcd…/);
  await act(async () => done().click());

  // A failed create says why in an ErrorBanner and keeps the form open with what was typed.
  await act(async () => newToken().click());
  await type("#token-name", "alice");
  await act(async () => document.querySelector("[data-token-form] button[type=submit]").click());
  await eventually(() => assert.match(document.querySelector('[data-slot="error-banner"]')?.textContent || "", /An active token with this name exists\./));
  assert.equal(document.querySelector("#token-name").value, "alice");
  await act(async () => [...document.querySelectorAll("[data-token-form] button")].find(button => button.textContent === "Cancel").click());
  assert.equal(document.querySelector('[data-slot="error-banner"]'), null, "cancelling the form takes its error with it");

  // Regenerating asks first in a row under the token, says what stops working, reveals the new token once, and updates its prefix.
  await act(async () => document.querySelector('[aria-label="Regenerate vm-runner"]').click());
  assert.deepEqual(regenerated, [], "regenerating asks first");
  const regenerateQuestion = document.querySelector('[aria-label="Regenerate vm-runner?"]');
  assert.ok(regenerateQuestion.closest("tr[data-confirm-row]"), "the question sits in its own row");
  assert.match(regenerateQuestion.textContent, /runner stops until it has the new one/);
  assert.equal(document.activeElement.textContent, "Keep", "the question takes the focus to Keep");
  assert.equal(document.querySelector('[aria-label="Revoke alice"]').disabled, true, "other rows wait while a question is open");
  await act(async () => confirmButton("Regenerate vm-runner?", "Regenerate token").click());
  await eventually(() => assert.equal(document.querySelector('[aria-label="New token value"] input')?.value, `mch_ef99${"1".repeat(60)}`));
  assert.match(document.querySelector('[aria-label="New token value"]').textContent, /Copy the new token for vm-runner now/);
  assert.deepEqual(regenerated, ["vm-runner"]);
  assert.equal(document.querySelector('[aria-label="Regenerate vm-runner?"]'), null);
  const vmRow = activeRows().find(row => row.textContent.includes("vm-runner"));
  assert.match(vmRow.textContent, /mch_ef99…/);
  assert.doesNotMatch(vmRow.textContent, /No prefix/);
  assert.match(revokedFold().querySelector("summary").textContent, /2 tokens/);

  // Navigating away and back never shows the plaintext token again.
  await go("#/settings/github");
  await eventually(() => assert.equal(heading(), "GitHub"));
  await go("#/settings/tokens");
  await eventually(() => assert.equal(heading(), "Tokens"));
  await eventually(() => assert.equal(activeRows().length, 5));
  assert.equal(document.querySelector('[aria-label="New token value"]'), null);

  // Revoking asks first and says what stops; Keep puts the focus back on Revoke.
  const revokeRunner = () => document.querySelector('[aria-label="Revoke vm-runner"]');
  await act(async () => revokeRunner().click());
  assert.deepEqual(revoked, [], "revoking asks first");
  assert.match(document.querySelector('[aria-label="Revoke vm-runner?"]').textContent, /Its runner stops taking jobs, and the token can’t be brought back/);
  await act(async () => confirmButton("Revoke vm-runner?", "Keep").click());
  assert.equal(document.querySelector('[aria-label="Revoke vm-runner?"]'), null);
  assert.equal(document.activeElement, revokeRunner());
  await act(async () => revokeRunner().click());
  await act(async () => confirmButton("Revoke vm-runner?", "Revoke token").click());
  await eventually(() => assert.equal(activeRows().length, 4));
  assert.match(revokedFold().querySelector("summary").textContent, /3 tokens/);
  assert.deepEqual(revoked, ["vm-runner"]);

  // Revoking your own token warns that it signs you out, then does.
  await act(async () => document.querySelector('[aria-label="Revoke alice"]').click());
  assert.match(document.querySelector('[aria-label="Revoke alice?"]').textContent, /This signs you out/);
  await act(async () => confirmButton("Revoke alice?", "Revoke token").click());
  await eventually(() => assert.ok(document.querySelector("#token"), "signed out"));
});

test("Settings: cold loads show layout-matched skeletons, cached tab switches render immediately while revalidating, errors show cleanly, and sign-out clears the cache", { timeout: 30000 }, async context => {
  const session = { signedIn: true };
  let githubHandle = "jidoka-bot";
  let setupVersion = 1;
  const allHeld = ["SetupService/GetSetup", "SetupService/GetGitHubSettings", "SetupService/GetLinearSettings", "TokenService/ListTokens", "PipelineService/ListPipelines", "AgentService/ListAgents"];
  let holdRoutes = new Set(allHeld);
  const failRoutes = new Map();
  const pending = new Map();

  const makeSetup = () => ({
    setup: {
      ready: true,
      checks: [check("GitHub", true), check("Runner", true), check("Projects", true)],
      projects: [{ repository: `owner/web-v${setupVersion}`, source: "PROJECT_SOURCE_APP", addedBy: "alice" }],
      installUrl: "https://github.com/apps/jidokaagent/installations/new",
    },
  });
  const makeGitHub = () => ({
    handle: githubHandle,
    app: { id: "42", name: "jidokaagent[bot]", installUrl: "https://github.com/apps/jidokaagent/installations/new" },
    repositories: [{ repository: "owner/web", defaultBranch: "main", protected: true, admin: false, warnings: [] }],
  });
  const makeLinear = () => ({
    enabled: false,
    credentialEnv: ["LINEAR_CLIENT_ID", "LINEAR_CLIENT_SECRET"],
    renews: true,
    docs: "https://example.com/linear.md",
  });
  const makeTokens = () => ({
    tokens: [{ name: "alice", role: "TOKEN_ROLE_OPERATOR", prefix: "mch_1a2b", createdAt: "2026-11-01T12:00:00Z", current: true }],
  });
  const makePipelines = () => ({
    defaultPipeline: "default",
    pipelines: [{ name: "default", description: "Default pipeline.", steps: [{ name: "checkout", run: "checkout.sh" }] }],
  });
  const makeAgents = () => ({
    agents: [{ name: "implement", harness: "claude", model: "opus", prompt: "Implement.", uses: [{ pipeline: "default", step: "checkout", harness: "claude", model: "opus" }] }],
  });

  const respond = route => {
    if (failRoutes.has(route)) return connectFailure("internal", failRoutes.get(route));
    switch (route) {
      case "SetupService/GetSetup": return connectReply(makeSetup());
      case "SetupService/GetGitHubSettings": return connectReply(makeGitHub());
      case "SetupService/GetLinearSettings": return connectReply(makeLinear());
      case "TokenService/ListTokens": return connectReply(makeTokens());
      case "PipelineService/ListPipelines": return connectReply(makePipelines());
      case "AgentService/ListAgents": return connectReply(makeAgents());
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
        return new Promise(resolve => {
          if (!pending.has(route)) pending.set(route, []);
          pending.get(route).push(() => resolve(respond(route)));
        });
      }
      return respond(route);
    },
  });

  const release = async route => {
    await eventually(() => assert.ok((pending.get(route) || []).length > 0, `expected pending request for ${route}`));
    const resolvers = pending.get(route).splice(0);
    await act(async () => { for (const resolve of resolvers) resolve(); });
  };

  // Cold load on Overview: shows layout-matched skeleton with subtitle skeleton and role="status", no bare page-note.
  await eventually(() => assert.equal(heading(), "Overview"));
  assert.ok(document.querySelector('[data-settings-sub] [data-slot="skeleton"]'), "subtitle geometry reserved while loading");
  assert.equal(document.querySelector("[data-settings-skeleton]")?.getAttribute("role"), "status");
  assert.match(document.querySelector("[data-settings-skeleton]").textContent, /Checking setup/);
  assert.equal(document.querySelectorAll("[data-settings-skeleton] [data-skeleton-row]").length, 4);
  assert.equal(document.querySelector("[data-settings-refresh]"), null, "no refresh indicator during cold load");

  // Cold load on Projects (while setup is still held): shows layout-matched projects skeleton.
  await go("#/settings/projects");
  await eventually(() => assert.equal(heading(), "Projects"));
  assert.ok(document.querySelector('[data-settings-sub] [data-slot="skeleton"]'));
  assert.match(document.querySelector("[data-settings-skeleton]").textContent, /Loading projects/);
  assert.equal(document.querySelectorAll("[data-settings-skeleton] [data-skeleton-row]").length, 2);

  // Cold load on GitHub, Linear, Tokens, Presets: each shows layout-matched skeletons and header action placeholders.
  await go("#/settings/github");
  await eventually(() => assert.equal(heading(), "GitHub"));
  assert.ok(document.querySelector('[data-settings-sub] [data-slot="skeleton"]'));
  assert.equal(document.querySelector("[data-settings-skeleton]")?.getAttribute("role"), "status");
  assert.match(document.querySelector("[data-settings-skeleton]").textContent, /Asking GitHub/);
  assert.equal(document.querySelectorAll("[data-settings-skeleton] [data-skeleton-row]").length, 5, "three facts and two branches");

  await go("#/settings/linear");
  await eventually(() => assert.equal(heading(), "Linear"));
  assert.ok(document.querySelector('[data-settings-sub] [data-slot="skeleton"]'));
  assert.match(document.querySelector("[data-settings-skeleton]").textContent, /Loading Linear/);
  assert.equal(document.querySelectorAll("[data-settings-skeleton] [data-skeleton-row]").length, 7, "six facts and one mapping");

  await go("#/settings/tokens");
  await eventually(() => assert.equal(heading(), "Tokens"));
  assert.ok(document.querySelector('[data-settings-sub] [data-slot="skeleton"]'));
  assert.equal([...document.querySelectorAll("button")].find(button => button.textContent === "New token"), undefined, "New token waits for the list");
  assert.equal(document.querySelector("[data-settings-skeleton]")?.getAttribute("role"), "status");
  assert.match(document.querySelector("[data-settings-skeleton]").textContent, /Loading tokens/);
  assert.equal(document.querySelectorAll("[data-settings-skeleton] [data-skeleton-row]").length, 3, "three rows of the tokens table");

  await go("#/settings/pipelines");
  await eventually(() => assert.equal(heading(), "Pipelines and agents"));
  assert.ok(document.querySelector("[data-settings-sub] [data-slot=skeleton]"), "the subtitle holds its line while it loads");
  assert.match(document.querySelector("[data-settings-skeleton]").textContent, /Loading pipelines/);
  assert.equal(document.querySelectorAll("[data-settings-skeleton] [data-skeleton-node]").length, 6, "two pipelines of three steps");
  assert.equal(document.querySelectorAll("[data-settings-skeleton] [data-skeleton-row]").length, 3, "and three agent rows");

  // Cold error state replaces the skeleton with role="alert" without leaving a loading status behind.
  failRoutes.set("SetupService/GetGitHubSettings", "github rate limit exceeded");
  holdRoutes.delete("SetupService/GetGitHubSettings");
  await go("#/settings/github");
  await eventually(() => assert.match(document.querySelector('[role="alert"]')?.textContent || "", /Github rate limit exceeded\./));
  assert.equal(document.querySelector("[data-settings-skeleton]"), null);
  assert.ok(document.querySelector("[data-settings-sub]"), "header keeps subtitle row height on error");
  failRoutes.delete("SetupService/GetGitHubSettings");

  // Populate caches for all tabs by releasing requests cleanly.
  holdRoutes = new Set();
  for (const resolvers of pending.values()) {
    await act(async () => { for (const resolve of resolvers.splice(0)) resolve(); });
  }
  await go("#/settings/overview");
  await eventually(() => assert.match(document.querySelector("[data-settings-sub]")?.textContent || "", /^Jidoka is ready to take jobs$/));
  await go("#/settings/github");
  await eventually(() => assert.match(document.querySelector("[data-github-connection]")?.textContent || "", /jidoka-bot/));
  assert.match(document.querySelector("[data-github-connection]").textContent, /Auto-merge.*Observe mode/);
  await go("#/settings/linear");
  await eventually(() => assert.match(document.querySelector("[data-linear-howto]")?.textContent || "", /LINEAR_CLIENT_ID/));
  await go("#/settings/tokens");
  await eventually(() => assert.equal(document.querySelectorAll('table[aria-label="Tokens"] tr[data-token]').length, 1));
  await go("#/settings/pipelines");
  await eventually(() => assert.equal(document.querySelectorAll("[data-pipeline-card]").length, 1));

  // Now hold requests again and switch between cached tabs: cached data renders immediately with no skeleton flash.
  holdRoutes = new Set(allHeld);
  setupVersion = 2;
  await go("#/settings/projects");
  assert.equal(heading(), "Projects");
  assert.equal(document.querySelector("[data-settings-skeleton]"), null, "Projects renders from setup prop immediately");
  assert.match(document.querySelector("[data-project]")?.textContent || "", /owner\/web-v1/);
  assert.equal(document.querySelector('[aria-label="Remove owner/web-v1"]').disabled, false, "background refresh does not disable actions");
  assert.ok(document.querySelector('[data-settings-refresh][aria-label="Refreshing Projects"]'), "shows subtle refresh indicator");
  await release("SetupService/GetSetup");
  await eventually(() => assert.match(document.querySelector("[data-project]")?.textContent || "", /owner\/web-v2/));
  await eventually(() => assert.equal(document.querySelector("[data-settings-refresh]"), null));

  githubHandle = "jidoka-bot-v2";
  await go("#/settings/github");
  assert.equal(heading(), "GitHub");
  assert.equal(document.querySelector("[data-settings-skeleton]"), null, "GitHub renders cached data immediately");
  assert.match(document.querySelector("[data-github-connection]").textContent, /jidoka-bot/);
  assert.ok(document.querySelector('[data-settings-refresh][aria-label="Refreshing GitHub"]'));
  await release("SetupService/GetGitHubSettings");
  await eventually(() => assert.match(document.querySelector("[data-github-connection]").textContent, /jidoka-bot-v2/));
  await eventually(() => assert.equal(document.querySelector("[data-settings-refresh]"), null));

  // Background revalidation error on a cached tab shows an alert while keeping cached content visible.
  failRoutes.set("SetupService/GetLinearSettings", "linear api unavailable");
  await go("#/settings/linear");
  assert.equal(document.querySelector("[data-settings-skeleton]"), null);
  assert.match(document.querySelector("[data-linear-howto]").textContent, /LINEAR_CLIENT_ID/);
  await release("SetupService/GetLinearSettings");
  await eventually(() => assert.match(document.querySelector('[role="alert"]')?.textContent || "", /Linear api unavailable\./));
  assert.match(document.querySelector("[data-linear-howto]").textContent, /LINEAR_CLIENT_ID/, "cached Linear view stays visible on refresh failure");
  failRoutes.delete("SetupService/GetLinearSettings");

  // Tokens and Presets also render immediately from SWR cache while background refresh is pending.
  await go("#/settings/tokens");
  assert.equal(document.querySelector("[data-settings-skeleton]"), null);
  assert.equal(document.querySelectorAll('table[aria-label="Tokens"] tr[data-token]').length, 1);
  assert.ok(document.querySelector('[data-settings-refresh][aria-label="Refreshing Tokens"]'));
  await release("TokenService/ListTokens");
  await eventually(() => assert.equal(document.querySelector("[data-settings-refresh]"), null));

  await go("#/settings/pipelines");
  assert.equal(document.querySelector("[data-settings-skeleton]"), null);
  assert.equal(document.querySelectorAll("[data-pipeline-card]").length, 1);
  assert.ok(document.querySelector('[data-settings-refresh][aria-label="Refreshing Pipelines and agents"]'));
  await release("PipelineService/ListPipelines");
  await release("AgentService/ListAgents");
  await eventually(() => assert.equal(document.querySelector("[data-settings-refresh]"), null));

  // Signing out clears both the SWR resource cache and setup state so the next session cold-loads with skeletons.
  await act(async () => document.querySelector('button[aria-label="Sign out"]').click());
  await eventually(() => assert.ok(document.querySelector("#token")));
  await type("#token", "good");
  await act(async () => document.querySelector("form button").click());
  await eventually(() => assert.equal(heading(), "Pipelines and agents"));
  assert.ok(document.querySelector("[data-settings-skeleton]"), "Pipelines cache was cleared on sign-out");
  assert.equal(document.querySelector("[data-pipeline-card]"), null);

  await go("#/settings/overview");
  await eventually(() => assert.equal(heading(), "Overview"));
  assert.ok(document.querySelector("[data-settings-skeleton]"), "setup state was cleared on sign-out");
});

test("Settings: mutations on cached Projects and Tokens tabs are not overwritten by stale in-flight background GETs", { timeout: 30000 }, async context => {
  const session = { signedIn: true };
  const now = new Date().toISOString();
  let projects = [{ repository: "owner/web", source: "PROJECT_SOURCE_APP", addedBy: "alice" }];
  let tokens = [{ name: "alice", role: "TOKEN_ROLE_OPERATOR", prefix: "mch_1a2b", createdAt: "2026-11-01T12:00:00Z", current: true }];
  let holdRoutes = new Set();
  const pending = new Map();

  const makeSetup = () => ({
    setup: {
      ready: projects.length > 0,
      checks: [check("GitHub", true), check("Runner", true), check("Projects", projects.length > 0)],
      projects: projects.map(project => ({ ...project })),
      installUrl: "https://github.com/apps/jidokaagent/installations/new",
    },
  });
  // holdOrReply snapshots the pre-mutation response when a read starts, and
  // holds it back while its route is held.
  const holdOrReply = (route, snapshot) => {
    if (!holdRoutes.has(route)) return connectReply(snapshot);
    return new Promise(resolve => {
      if (!pending.has(route)) pending.set(route, []);
      pending.get(route).push(() => resolve(connectReply(snapshot)));
    });
  };

  await mountApp(context, {
    url: "http://localhost/#/settings/tokens",
    fetchImpl: async (url, options = {}) => {
      const answered = shell(url, session);
      if (answered) return answered;
      switch (procedureOf(url)) {
        case "SetupService/GetGitHubSettings": return connectReply({ handle: "jidoka-bot", app: { id: "42", name: "jidokaagent[bot]" }, repositories: [] });
        case "SetupService/GetSetup": return holdOrReply("SetupService/GetSetup", makeSetup());
        case "SetupService/AddProject": {
          const { repository } = connectRequest(url, options);
          projects = [...projects, { repository, source: "PROJECT_SOURCE_APP", addedBy: "alice" }];
          return connectReply(makeSetup());
        }
        case "SetupService/RemoveProject": {
          const { repository } = connectRequest(url, options);
          projects = projects.filter(project => project.repository !== repository);
          return connectReply(makeSetup());
        }
        case "TokenService/ListTokens": return holdOrReply("TokenService/ListTokens", { tokens: tokens.map(token => ({ ...token })) });
        case "TokenService/CreateToken": {
          const { name, role } = connectRequest(url, options);
          const secret = `mch_abcd${"0".repeat(60)}`;
          const entry = { name, role, prefix: secret.slice(0, 8), createdAt: now };
          tokens = [...tokens, entry];
          return connectReply({ secret, token: entry, tokens: tokens.map(token => ({ ...token })) });
        }
        default: return connectFailure("not_found", `no route ${url}`);
      }
    },
  });

  const releaseAll = async route => {
    await eventually(() => assert.ok((pending.get(route) || []).length > 0, `expected pending request for ${route}`));
    const resolvers = pending.get(route).splice(0);
    await act(async () => { for (const resolve of resolvers) resolve(); });
  };

  // Warm the Tokens cache and App's setup state.
  await eventually(() => assert.equal(heading(), "Tokens"));
  await eventually(() => assert.equal(document.querySelectorAll('table[aria-label="Tokens"] tr[data-token]').length, 1));
  await go("#/settings/github");
  await eventually(() => assert.equal(heading(), "GitHub"));

  // Tokens: return to cached tab with mount-time GET held, create a token before the GET resolves.
  holdRoutes = new Set(["TokenService/ListTokens", "SetupService/GetSetup"]);
  await go("#/settings/tokens");
  assert.equal(heading(), "Tokens");
  assert.equal(document.querySelectorAll('table[aria-label="Tokens"] tr[data-token]').length, 1);
  await eventually(() => assert.equal((pending.get("TokenService/ListTokens") || []).length, 1));

  await act(async () => [...document.querySelectorAll("button")].find(button => button.textContent.includes("New token")).click());
  await type("#token-name", "mac-mini");
  await act(async () => document.querySelector('[data-token-form] button[type="submit"]').click());
  await eventually(() => assert.equal(document.querySelectorAll('table[aria-label="Tokens"] tr[data-token]').length, 2));
  assert.match(document.querySelector('[aria-label="Tokens"]').textContent, /mac-mini/);

  // Resolving the stale pre-mutation GET must not clobber component state or resourceCache.
  await releaseAll("TokenService/ListTokens");
  await act(async () => new Promise(resolve => setTimeout(resolve, 40)));
  assert.equal(document.querySelectorAll('table[aria-label="Tokens"] tr[data-token]').length, 2);
  assert.match(document.querySelector('[aria-label="Tokens"]').textContent, /mac-mini/);

  await go("#/settings/github");
  await eventually(() => assert.equal(heading(), "GitHub"));
  await go("#/settings/tokens");
  assert.equal(heading(), "Tokens");
  assert.equal(document.querySelectorAll('table[aria-label="Tokens"] tr[data-token]').length, 2, "resourceCache kept the created token");
  assert.match(document.querySelector('[aria-label="Tokens"]').textContent, /mac-mini/);
  await releaseAll("TokenService/ListTokens");

  // Projects: mount with cached setup while mount-time GET is held, add a project before the GET resolves.
  await go("#/settings/projects");
  assert.equal(heading(), "Projects");
  assert.equal(document.querySelectorAll("[data-project]").length, 1);
  await eventually(() => assert.equal((pending.get("SetupService/GetSetup") || []).length, 1));

  await type("#project-repo", "owner/api");
  await act(async () => document.querySelector("form[data-project-add] button").click());
  await eventually(() => assert.equal(document.querySelectorAll("[data-project]").length, 2));
  assert.match(document.querySelector("section[aria-label='Projects']").textContent, /owner\/api/);

  // Resolving the stale mount-time GET must not clobber local or App setup state.
  await releaseAll("SetupService/GetSetup");
  await act(async () => new Promise(resolve => setTimeout(resolve, 40)));
  assert.equal(document.querySelectorAll("[data-project]").length, 2);
  assert.match(document.querySelector("section[aria-label='Projects']").textContent, /owner\/api/);

  // Switching away and back proves App's setup state also retained the mutation.
  await go("#/settings/github");
  await eventually(() => assert.equal(heading(), "GitHub"));
  await go("#/settings/projects");
  assert.equal(heading(), "Projects");
  assert.equal(document.querySelectorAll("[data-project]").length, 2, "App setup state kept the added project");
  assert.match(document.querySelector("section[aria-label='Projects']").textContent, /owner\/api/);
  await releaseAll("SetupService/GetSetup");

  // Projects: trigger a focus refresh() GET, remove a project before it resolves, then resolve the stale refresh().
  await act(async () => window.dispatchEvent(new window.Event("focus")));
  await eventually(() => assert.equal((pending.get("SetupService/GetSetup") || []).length, 1));

  await act(async () => document.querySelector('[aria-label="Remove owner/api"]').click());
  await confirmIn("Remove owner/api?", "Remove repository");
  await eventually(() => assert.equal(document.querySelectorAll("[data-project]").length, 1));
  assert.doesNotMatch(document.querySelector("section[aria-label='Projects']").textContent, /owner\/api/);

  await releaseAll("SetupService/GetSetup");
  await act(async () => new Promise(resolve => setTimeout(resolve, 40)));
  assert.equal(document.querySelectorAll("[data-project]").length, 1, "stale focus refresh did not re-add removed project");
  assert.doesNotMatch(document.querySelector("section[aria-label='Projects']").textContent, /owner\/api/);

  // A subsequent focus refresh started after the mutation still applies newer server state.
  holdRoutes = new Set();
  projects = [...projects, { repository: "owner/mobile", source: "PROJECT_SOURCE_APP", addedBy: "alice" }];
  await act(async () => window.dispatchEvent(new window.Event("focus")));
  await eventually(() => assert.match(document.querySelector("section[aria-label='Projects']").textContent, /owner\/mobile/));
});

test("Settings surfaces linear.projects, github_issues and reload copy", { timeout: 30000 }, async context => {
  const session = { signedIn: true };
  let linearMode = "projects_only";
  let githubIssuesEnabled = true;

  await mountApp(context, {
    url: "http://localhost/#/settings/overview",
    fetchImpl: async url => {
      const answered = shell(url, session);
      if (answered) return answered;
      switch (procedureOf(url)) {
        case "SetupService/ListRepositories": return connectReply({ repositories: ["owner/app"] });
        case "SetupService/GetSetup": return connectReply({
          setup: {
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
            projects: [{ repository: "owner/app", source: "PROJECT_SOURCE_CONFIG" }],
          },
        });
        case "SetupService/GetGitHubSettings": return connectReply({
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
                pollInterval: "60s",
                maxJobsPerHour: 10,
                docs: "https://example.com/github-issues.md#set-it-up",
              }
            : { enabled: false, docs: "https://example.com/github-issues.md#set-it-up" },
          repositories: [{ repository: "owner/app", defaultBranch: "main", protected: true, admin: false, warnings: [] }],
        });
        case "SetupService/GetLinearSettings": return connectReply({
          enabled: true,
          appUserId: "app-1",
          allowedUsers: ["alice-id"],
          pipeline: "default",
          projects: [{ project: "Jidoka", repository: "owner/app" }],
          teams: linearMode === "projects_only" ? [] : [{ team: "ENG", repository: "owner/eng" }],
          pollInterval: "60s",
          maxJobsPerHour: 20,
          credentialEnv: ["LINEAR_CLIENT_ID", "LINEAR_CLIENT_SECRET"],
          renews: true,
          docs: "https://example.com/linear.md#set-it-up",
        });
        default:
      }
      if (isPipelinesCall(url, "ListPipelines")) return connectReply({
        defaultPipeline: "release",
        pipelines: [
          {
            name: "release",
            description: "Build, pause for approval, and trigger deploy.",
            runsOn: ["macos", "release"],
            timeout: "3600s",
            inputs: [
              { name: "channel", description: "Target channel", defaultValue: "stable" },
              { name: "notes", defaultValue: "" },
              { name: "version", description: "Release tag to build" },
            ],
            onMerge: [{ pipeline: "notify", inputs: { env: "prod", channel: "releases" } }],
            steps: [
              { name: "build", run: "build.sh" },
              { name: "approve-prod", gate: { message: "Promote to production?", timeout: "86400s", details: "smoke.md" } },
              { name: "deploy-staging", trigger: { pipeline: "deploy", inputs: { region: "us-east", env: "staging" } } },
            ],
          },
        ],
      });
      if (isAgentsCall(url, "ListAgents")) return connectReply({ agents: [] });
      return connectFailure("not_found", `no route ${url}`);
    },
  });

  // Overview shows the optional GitHub Issues check linking to GitHub settings.
  await eventually(() => assert.equal(heading(), "Overview"));
  await eventually(() => assert.match(document.querySelector("[data-setup-checks]")?.textContent || "", /GitHub Issues.*Open issues labeled "jidoka" in 2 watched repositories/));
  assert.ok(document.querySelectorAll('a[aria-label="Open GitHub settings"][href="#/settings/github"]').length >= 2);

  // Settings → GitHub shows github_issues configuration when enabled and setup instructions when disabled.
  await go("#/settings/github");
  await eventually(() => assert.equal(heading(), "GitHub"));
  await eventually(() => assert.ok(document.querySelector('[aria-labelledby="github-issues-title"]')));
  const issuesSection = () => document.querySelector('[aria-labelledby="github-issues-title"]').textContent;
  assert.match(issuesSection(), /GitHub Issues.*On/);
  assert.match(issuesSection(), /Trigger label.*jidoka/);
  assert.match(issuesSection(), /In-progress label.*in-progress/);
  assert.match(issuesSection(), /Watched repositories.*owner\/app.*owner\/docs/);
  assert.match(issuesSection(), /Allowed users.*alice.*bob/);
  assert.match(issuesSection(), /Pipeline.*default/);
  assert.match(issuesSection(), /Poll interval.*Every 1m/);
  assert.match(issuesSection(), /Limit.*10 jobs an hour/);

  githubIssuesEnabled = false;
  await go("#/settings/overview");
  await eventually(() => assert.match(document.querySelector("[data-setup-checks]")?.textContent || "", /Not set upGitHub Issues.*Off\. This is optional\./));
  await go("#/settings/github");
  await eventually(() => assert.match(issuesSection(), /GitHub Issues.*Off/));
  assert.match(issuesSection(), /github_issues.*allowed_users.*jidoka reload/);

  // Settings → Linear shows linear.projects without a misleading "No teams are mapped" message.
  await go("#/settings/linear");
  await eventually(() => assert.equal(heading(), "Linear"));
  await eventually(() => assert.ok(document.querySelector('[aria-labelledby="linear-projects-title"]')));
  assert.match(document.querySelector('[aria-labelledby="linear-projects-title"]').textContent, /Jidoka.*owner\/app/);
  assert.equal(document.querySelector('[aria-labelledby="teams-title"]'), null, "project-only config hides empty teams section");
  assert.doesNotMatch(document.querySelector('[data-settings-page="linear"]').textContent, /No teams are mapped/);

  // When both projects and teams are mapped, both sections render with precedence copy.
  linearMode = "both";
  await go("#/settings/github");
  await eventually(() => assert.equal(heading(), "GitHub"));
  await go("#/settings/linear");
  await eventually(() => assert.ok(document.querySelector('[aria-labelledby="teams-title"]')));
  assert.match(document.querySelector('[aria-labelledby="linear-projects-title"]').textContent, /take precedence over team mappings/);
  assert.match(document.querySelector('[aria-labelledby="linear-projects-title"]').textContent, /Jidoka.*owner\/app/);
  assert.match(document.querySelector('[aria-labelledby="teams-title"]').textContent, /ENG.*owner\/eng/);
});

async function type(selector, value) {
  const element = document.querySelector(selector);
  const setter = Object.getOwnPropertyDescriptor(Object.getPrototypeOf(element), "value").set;
  await act(async () => {
    setter.call(element, value);
    element.dispatchEvent(new window.Event("input", { bubbles: true }));
  });
}

// confirmIn presses a button inside the confirm-in-place group named label.
async function confirmIn(label, button) {
  await eventually(() => assert.ok(document.querySelector(`[role="group"][aria-label="${label}"]`), `expected to be asked "${label}"`));
  await act(async () => [...document.querySelector(`[role="group"][aria-label="${label}"]`).querySelectorAll("button")].find(found => found.textContent === button).click());
}

async function eventually(check, attempts = 60) {
  for (let i = 0; i < attempts; i++) {
    try { check(); return; } catch (error) { if (i === attempts - 1) throw error; }
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }
}
