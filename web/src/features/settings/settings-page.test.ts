import { expect, onTestFinished, test } from "vitest";
import { act } from "react";
import * as c from "@/testing/fixtures";
import { connectFailure, mockApi, type Handler } from "@/testing/api";
import { active, buttonNamed, click, deferred, eventually, found, navigate, openApp, press, query, queryAll, setValue, render } from "@/testing/dom";
import type { DescMessage, DescMethodUnary, MessageInitShape } from "@bufbuild/protobuf";

const { AgentService, IdentityService, JobService, PipelineService, RunnerService, SetupService, TokenService } = c;

const fileStatuses = { edited: c.FactoryFileStatus.EDITED, outdated: c.FactoryFileStatus.OUTDATED, missing: c.FactoryFileStatus.MISSING };
type FactoryFile = { path: string; status: keyof typeof fileStatuses };
const updatesOf = (files: FactoryFile[]) => files.map(file => ({ path: file.path, status: fileStatuses[file.status] }));

type Session = { signedIn: boolean };
type Token = c.Friendly<typeof c.TokenSchema>;

const check = (name: string, ok: boolean, required = true) => ({ name, ok, required, detail: `${name} detail`, fix: ok ? "" : `Fix ${name}` });

function appApi(session: Session) {
  const api = mockApi();
  const answer = api.on;
  answer(IdentityService.method.getAuthStatus, () => c.authStatus({ authenticated: session.signedIn }));
  answer(IdentityService.method.signIn, () => { session.signedIn = true; return { tokenName: "alice" }; });
  answer(IdentityService.method.signOut, () => { session.signedIn = false; return {}; });
  api.on = (method, handler) => answer(method, (request, call) => session.signedIn ? handler(request, call) : connectFailure("unauthenticated", "a token is required"));
  return api
    .on(IdentityService.method.getMe, () => c.me())
    .on(SetupService.method.listRepositories, () => c.listRepositories())
    .on(RunnerService.method.listRunners, () => ({ queue: c.runQueue({ waiting: 0 }) }))
    .on(JobService.method.listJobs, () => c.listJobs({ doneTotal: 0 }));
}

function hold(closed = false) {
  const waiting: ReturnType<typeof deferred<void>>[] = [];
  const letThrough = () => act(async () => { for (const call of waiting.splice(0)) call.resolve(); });
  return {
    close() { closed = true; },
    pass() { closed = false; },
    async open() { closed = false; await letThrough(); },
    async wait() {
      if (!closed) return;
      const call = deferred<void>();
      waiting.push(call);
      await call.promise;
    },
    get waiting() { return waiting.length; },
    async release() {
      await eventually(() => expect(waiting.length > 0, "expected a call waiting").toBeTruthy());
      await letThrough();
    },
  };
}

function clipboard() {
  const copied = { text: "" };
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText: async (value: string) => { copied.text = value; } } });
  onTestFinished(() => { Reflect.deleteProperty(navigator, "clipboard"); });
  return copied;
}

const heading = () => query("h1").textContent;
const returnToWindow = () => act(async () => window.dispatchEvent(new Event("focus")));
const settle = () => act(() => new Promise(resolve => setTimeout(resolve, 40)));

async function confirmIn(label: string, button: string) {
  const group = `[role="group"][aria-label="${label}"]`;
  await eventually(() => expect(document.querySelector(group), `expected to be asked "${label}"`).toBeTruthy());
  await click(buttonNamed(button, query(group)));
}

test("Settings: a new install opens on Home with its setup problems, Settings has five pages, and projects and tokens change", async () => {
  const session: Session = { signedIn: true };
  let projects: c.Friendly<typeof c.ProjectSchema>[] = [];
  let runner = false;
  let linear = false;
  let factoryUpdates: FactoryFile[] = [];
  const copied = clipboard();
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
  const tokenList = () => tokens.map(token => c.apiToken(token));
  const api = appApi(session)
    .on(SetupService.method.getSetup, () => ({ setup: setup() }))
    .on(SetupService.method.addProject, ({ repository }) => {
      if (repository === "owner/missing") return connectFailure("invalid_argument", "the GitHub App is not installed on owner/missing");
      projects = [{ repository, source: c.ProjectSource.APP, addedBy: "alice" }];
      return { setup: setup() };
    })
    .on(SetupService.method.removeProject, () => {
      projects = [];
      return { setup: setup() };
    })
    .on(SetupService.method.getGitHubSettings, () => c.githubSettings({
      handle: "jidoka-bot", app: { id: 42n, name: "jidokaagent[bot]", installUrl: "https://github.com/apps/jidokaagent/installations/new" },
      repositories: [
        { repository: "owner/web", defaultBranch: "main", protected: true, admin: false, warnings: [] },
        { repository: "owner/api", defaultBranch: "trunk", protected: false, admin: true, warnings: ["trunk has no branch protection, and auto-merge is on.", "The login is an admin here."] },
      ],
    }))
    .on(SetupService.method.getLinearSettings, () => c.linearSettings(linear
      ? { enabled: true, appUserId: "app-1", allowedUsers: ["alice@example.com"], pipeline: "default", pollInterval: 60000, maxJobsPerHour: 10, credentialEnv: ["LINEAR_CLIENT_ID", "LINEAR_CLIENT_SECRET"], renews: true, docs: "https://example.com/linear.md#set-it-up" }
      : { enabled: false, credentialEnv: ["LINEAR_CLIENT_ID", "LINEAR_CLIENT_SECRET"], renews: true, docs: "https://example.com/linear.md#set-it-up" }))
    .on(TokenService.method.listTokens, () => ({ tokens: tokenList() }))
    .on(TokenService.method.createToken, ({ name, role, scope }) => {
      if (tokens.some(token => token.name === name && !token.revokedAt)) return connectFailure("already_exists", "an active token with this name exists");
      const secret = `mch_abcd${"0".repeat(60)}`;
      const entry: Token = { name, role, ...(scope ? { scope } : {}), prefix: secret.slice(0, 8), createdAt: now };
      tokens = [...tokens, entry];
      return { secret, token: c.apiToken(entry), tokens: tokenList() };
    })
    .on(TokenService.method.regenerateToken, ({ name }) => {
      const existing = tokens.find(token => token.name === name && !token.revokedAt);
      if (!existing) return connectFailure("not_found", `no active token is named ${name}`);
      const secret = `mch_ef99${"1".repeat(60)}`;
      const entry: Token = { name, role: existing.role, ...(existing.scope ? { scope: existing.scope } : {}), prefix: secret.slice(0, 8), createdAt: now, ...(existing.current ? { current: true } : {}) };
      tokens = [...tokens.map(token => token === existing ? { ...token, revokedAt: now, current: false } : token), entry];
      return { secret, token: c.apiToken(entry), tokens: tokenList() };
    })
    .on(TokenService.method.revokeToken, ({ name }) => {
      tokens = tokens.map(token => token.name === name && !token.revokedAt ? { ...token, revokedAt: now } : token);
      if (name === "alice") session.signedIn = false;
      return { tokens: tokenList() };
    });
  await openApp("#/");

  const marked = () => document.querySelector('[data-settings-nav] a[aria-current="page"]')?.textContent;

  await eventually(() => expect(queryAll("[data-inbox-setup]").map(row => row.dataset.inboxSetup)).toStrictEqual(["Runner", "Projects"]));
  expect(window.location.hash).toBe("#/");
  expect(query('[data-inbox-setup="Runner"] a[href="#/runners"]').textContent).toBe("Open Runners");
  expect(query('[data-inbox-setup="Projects"] a[href="#/settings/projects"]').textContent).toBe("Open Projects settings");

  runner = true;
  await returnToWindow();
  await eventually(() => expect(queryAll("[data-inbox-setup]").map(row => row.dataset.inboxSetup)).toStrictEqual(["Projects"]));

  await navigate("#/settings");
  await eventually(() => expect(heading()).toBe("Projects"));
  expect(window.location.hash).toBe("#/settings/projects");
  expect(query('nav[aria-label="Primary"] a[aria-current="page"]').textContent).toBe("Settings");
  expect(queryAll("[data-settings-nav] a").map(link => [link.textContent, link.getAttribute("href")])).toStrictEqual([
    ["Projects", "#/settings/projects"],
    ["Integrations", "#/settings/integrations"],
    ["Team", "#/settings/team"],
    ["Tokens", "#/settings/tokens"],
    ["My account", "#/settings/account"],
  ]);

  await navigate("#/settings/projects");
  await eventually(() => expect(heading()).toBe("Projects"));
  expect(marked()).toBe("Projects");
  await eventually(() => expect(document.querySelector("#project-repo")).toBeTruthy());
  await setValue(query<HTMLInputElement>("#project-repo"), "not a repo");
  expect(query<HTMLButtonElement>("form[data-project-add] button").disabled).toBe(true);
  await setValue(query<HTMLInputElement>("#project-repo"), "owner/missing");
  await click(query("form[data-project-add] button"));
  await eventually(() => expect(query('[role="alert"]').textContent).toMatch(/not installed on owner\/missing/));
  await setValue(query<HTMLInputElement>("#project-repo"), "https://github.com/owner/web");
  await click(query("form[data-project-add] button"));
  await eventually(() => expect(query("[data-project]").textContent).toMatch(/owner\/webAdded by alice/));
  expect(api.calls(SetupService.method.addProject).map(call => call.request.repository)).toStrictEqual(["owner/missing", "owner/web"]);
  await click(query('[aria-label="Remove owner/web"]'));
  await confirmIn("Remove owner/web?", "Remove repository");
  await eventually(() => expect(query('[data-slot="empty-state"]').textContent).toMatch(/No projects yet/));

  await navigate("#/settings/integrations");
  await eventually(() => expect(heading()).toBe("Integrations"));
  expect(marked()).toBe("Integrations");
  const cards = () => queryAll("[data-integration]").map(card => [card.dataset.integration, query("[data-slot=status-badge], [data-slot=badge]", card).textContent, query("a", card).textContent?.replace(/ \(opens in a new tab\)/, "")]);
  await eventually(() => expect(cards()).toStrictEqual([
    ["GitHub", "Connected", "Manage GitHub"],
    ["Forgejo", "Not set up", "Turn on Forgejo"],
    ["Linear", "Not set up", "Turn on Linear"],
    ["MCP", "Not set up", "Turn on MCP"],
    ["OpenTelemetry", "Not set up", "Turn on OpenTelemetry"],
  ]));
  expect(query("[data-settings-sub]").textContent).toBe("1 of 5 connected");
  expect(query('[data-integration="MCP"] a').getAttribute("href"), "a bot connects with a token of its own").toBe("#/settings/tokens");
  expect(query('[data-integration="Forgejo"] a').getAttribute("href"), "config.yaml sets a Forgejo, so its guide opens").toMatch(/\/forgejo\/#set-it-up$/);
  expect(query('[data-integration="Forgejo"] a').getAttribute("target")).toBe("_blank");

  await click(query('[data-integration="GitHub"] a'));
  await eventually(() => expect(heading()).toBe("GitHub"));
  expect(window.location.hash).toBe("#/settings/integrations/github");
  expect(marked(), "a page under Integrations keeps it current").toBe("Integrations");
  const connection = () => query("[data-github-connection]").textContent;
  await eventually(() => expect(connection()).toMatch(/jidokaagent\[bot\]/));
  expect(query("[data-settings-sub]").textContent).toMatch(/1 repository needs a look/);
  const install = found(queryAll("header a").find(link => /Install the GitHub App/.test(link.textContent ?? "")), "a link to install the GitHub App");
  expect(install.getAttribute("href")).toBe("https://github.com/apps/jidokaagent/installations/new");
  expect(queryAll("[data-branch]").map(row => query("[data-slot=status-badge]", row)).map(badge => [badge.textContent, badge.dataset.andon])).toStrictEqual([["Protected", "done"], ["Not protected", "attention"]]);
  const problems = queryAll('[data-branch="owner/api"] [data-slot=problem]');
  expect(problems.map(problem => (query("a", problem).textContent ?? "").replace(" (opens in a new tab)", ""))).toStrictEqual(["Protect the branch", "Use a login with write access"]);
  expect(query("a", problems[0]).getAttribute("href")).toMatch(/docs\.github\.com.*branch-protection-rule/);
  expect(query("a", problems[1]).getAttribute("href")).toMatch(/\/credentials\/reference\/#github-token-scopes/);
  expect(document.querySelector('[data-branch="owner/web"] [data-slot=problem]'), "a protected branch says nothing is wrong").toBe(null);

  await navigate("#/settings/integrations/linear");
  await eventually(() => expect(heading()).toBe("Linear"));
  expect(marked()).toBe("Integrations");
  await eventually(() => expect(query("[data-linear-howto]").textContent).toMatch(/LINEAR_CLIENT_ID and LINEAR_CLIENT_SECRET/));
  expect(query("header [data-slot=status-badge]").textContent).toBe("Off");
  expect(query("header [data-slot=status-badge]").dataset.andon, "off is the grey of something stopped on purpose").toBe("cancelled");
  const guide = query("[data-linear-howto] a");
  expect(guide.getAttribute("href")).toBe("https://example.com/linear.md#set-it-up");
  expect(guide.textContent).toMatch(/setup guide/);

  linear = true;
  await navigate("#/settings/integrations/github");
  await eventually(() => expect(heading()).toBe("GitHub"));
  await navigate("#/settings/integrations/linear");
  await eventually(() => expect(query("[data-linear-intake]").textContent).toMatch(/app-1/));
  expect(document.querySelector("[data-linear-mapping]")).toBe(null);
  const unmapped = query("[data-slot=empty-state]");
  expect(unmapped.textContent).toMatch(/No projects or teams are mapped/);
  expect(query("a", unmapped).getAttribute("href")).toMatch(/\/linear\/reference\/#which-repository-a-job-runs-in/);

  factoryUpdates = [
    { path: "agents/publish.md", status: "edited" },
    { path: "scripts/publish.sh", status: "outdated" },
    { path: "scripts/revise.sh", status: "missing" },
  ];
  await navigate("#/home");
  await returnToWindow();
  await eventually(() => expect(query('[data-inbox-setup="Factory"]').textContent).toMatch(/Needs a look.*jidoka factory upgrade/));
  expect(query('[data-inbox-setup="Factory"] a[href="#/pipelines"]').textContent).toBe("Open Pipelines");
  factoryUpdates = [];

  const activeRows = () => queryAll('table[aria-label="Tokens"] tbody tr[data-token]');
  const revokedFold = () => found(queryAll<HTMLDetailsElement>("details").find(details => query("summary", details).textContent?.includes("Revoked tokens")), "the fold of revoked tokens");
  await navigate("#/settings/tokens");
  await eventually(() => expect(heading()).toBe("Tokens"));
  expect(marked()).toBe("Tokens");
  await eventually(() => expect(activeRows().length).toBe(2));
  expect(revokedFold().open, "revoked tokens are folded away by default").toBe(false);
  expect(query("[data-settings-sub]").textContent).toMatch(/2 active tokens, 1 revoked/);
  expect(activeRows()[0].textContent).toMatch(/alice.*You.*Person.*mch_1a2b…/);
  expect(activeRows()[1].textContent).toMatch(/vm-runner.*Runner.*No prefix/);

  expect(query("summary", revokedFold()).textContent).toMatch(/Revoked tokens1 token/);
  await click(query("summary", revokedFold()));
  expect(revokedFold().open).toBe(true);
  expect(queryAll('table[aria-label="Revoked tokens"] tr[data-revoked]').length).toBe(1);
  expect(query('table[aria-label="Revoked tokens"] tr[data-revoked]').textContent).toMatch(/old.*Person and runner/);
  expect(document.querySelector('[aria-label="Revoke old"]'), "a revoked token cannot be revoked again").toBe(null);
  await click(query("summary", revokedFold()));
  expect(revokedFold().open).toBe(false);

  const newToken = () => queryAll("button").find(button => button.textContent === "New token");
  const pressNewToken = () => click(found(newToken(), "a New token button"));
  await pressNewToken();
  expect(newToken(), "New token hides while its form is open").toBe(undefined);
  expect(active(), "the form takes the focus").toBe(query("#token-name"));
  expect(queryAll("#token-role option").map(option => option.textContent)).toStrictEqual(["Person (full access)", "Bot that runs jobs (MCP and API)", "Bot that reads (MCP and API)", "Runner"]);
  await setValue(query<HTMLInputElement>("#token-name"), "a/b");
  expect(query("#token-name-note").textContent).toMatch(/cannot contain \//);
  expect(query("#token-name").getAttribute("aria-invalid")).toBe("true");
  expect(query<HTMLButtonElement>("[data-token-form] button[type=submit]").disabled).toBe(true);
  await setValue(query<HTMLInputElement>("#token-name"), "mac-mini");
  await setValue(query<HTMLSelectElement>("#token-role"), "runner");
  expect(query("#token-role-note").textContent).toMatch(/Polls for runs/);
  await click(query("[data-token-form] button[type=submit]"));
  await eventually(() => expect(document.querySelector('[aria-label="New token value"]')).toBeTruthy());
  const created = () => api.calls(TokenService.method.createToken).map(call => call.wire);
  expect(created()).toStrictEqual([{ name: "mac-mini", role: "TOKEN_ROLE_RUNNER" }]);
  expect(document.querySelector("[data-token-form]"), "the form closes once the token is made").toBe(null);
  const reveal = query('[aria-label="New token value"]');
  expect(reveal.textContent).toMatch(/Copy the token for mac-mini now/);
  expect(reveal.textContent).toMatch(/won’t be shown again/);
  expect(query('[data-slot="banner"]', reveal).dataset.andon, "the secret leads on the attention tint").toBe("attention");
  const secretField = query<HTMLInputElement>('input[aria-label="Token for mac-mini"]', reveal);
  expect(secretField.value).toBe(`mch_abcd${"0".repeat(60)}`);
  expect(secretField.readOnly).toBe(true);
  expect(active(), "the secret takes the focus").toBe(secretField);
  await click(query('button[aria-label="Copy token"]', reveal));
  expect(copied.text).toBe(`mch_abcd${"0".repeat(60)}`);
  await eventually(() => expect(query('[data-slot="copy-status"]', reveal).textContent).toMatch(/Copied/));
  expect(activeRows().length).toBe(3);
  expect(activeRows()[2].textContent).toMatch(/mac-mini.*Runner.*mch_abcd…/);
  await press(secretField, "Escape");
  expect(document.querySelector('[aria-label="New token value"]'), "Escape does not throw the secret away").toBeTruthy();
  const done = () => buttonNamed("Done", query('[aria-label="New token value"]'));
  await click(done());
  expect(document.querySelector('[aria-label="New token value"]')).toBe(null);
  expect(active(), "putting the secret away gives the focus to New token").toBe(newToken());

  await pressNewToken();
  await press(query("#token-name"), "Escape");
  expect(document.querySelector("[data-token-form]")).toBe(null);
  expect(active()).toBe(newToken());

  await pressNewToken();
  await setValue(query<HTMLInputElement>("#token-name"), "grokbot");
  await setValue(query<HTMLSelectElement>("#token-role"), "operator:run");
  await click(query("[data-token-form] button[type=submit]"));
  await eventually(() => expect(activeRows().length).toBe(4));
  expect(created()[1]).toStrictEqual({ name: "grokbot", role: "TOKEN_ROLE_OPERATOR", scope: "TOKEN_SCOPE_RUN" });
  expect(activeRows()[3].textContent).toMatch(/grokbot.*Bot.*Runs jobs.*mch_abcd…/);
  await click(done());

  await pressNewToken();
  await setValue(query<HTMLInputElement>("#token-name"), "watcher");
  await setValue(query<HTMLSelectElement>("#token-role"), "operator:read");
  await click(query("[data-token-form] button[type=submit]"));
  await eventually(() => expect(activeRows().length).toBe(5));
  expect(created()[2]).toStrictEqual({ name: "watcher", role: "TOKEN_ROLE_OPERATOR", scope: "TOKEN_SCOPE_READ" });
  expect(activeRows()[4].textContent).toMatch(/watcher.*Bot.*Read only.*mch_abcd…/);
  await click(done());

  await pressNewToken();
  await setValue(query<HTMLInputElement>("#token-name"), "alice");
  await click(query("[data-token-form] button[type=submit]"));
  await eventually(() => expect(query('[data-slot="error-banner"]').textContent).toMatch(/An active token with this name exists\./));
  expect(query<HTMLInputElement>("#token-name").value).toBe("alice");
  await click(buttonNamed("Cancel", query("[data-token-form]")));
  expect(document.querySelector('[data-slot="error-banner"]'), "cancelling the form takes its error with it").toBe(null);

  const regenerated = () => api.calls(TokenService.method.regenerateToken).map(call => call.request.name);
  await click(query('[aria-label="Regenerate vm-runner"]'));
  expect(regenerated(), "regenerating asks first").toStrictEqual([]);
  const regenerateQuestion = query('[aria-label="Regenerate vm-runner?"]');
  expect(regenerateQuestion.closest("tr[data-confirm-row]"), "the question sits in its own row").toBeTruthy();
  expect(regenerateQuestion.textContent).toMatch(/runner stops until it has the new one/);
  expect(active().textContent, "the question takes the focus to Keep").toBe("Keep");
  expect(query<HTMLButtonElement>('[aria-label="Revoke alice"]').disabled, "other rows wait while a question is open").toBe(true);
  await click(buttonNamed("Regenerate token", regenerateQuestion));
  await eventually(() => expect(query<HTMLInputElement>('[aria-label="New token value"] input').value).toBe(`mch_ef99${"1".repeat(60)}`));
  expect(query('[aria-label="New token value"]').textContent).toMatch(/Copy the new token for vm-runner now/);
  expect(regenerated()).toStrictEqual(["vm-runner"]);
  expect(document.querySelector('[aria-label="Regenerate vm-runner?"]')).toBe(null);
  const vmRow = found(activeRows().find(row => row.textContent?.includes("vm-runner")), "the vm-runner row");
  expect(vmRow.textContent).toMatch(/mch_ef99…/);
  expect(vmRow.textContent).not.toMatch(/No prefix/);
  expect(query("summary", revokedFold()).textContent).toMatch(/2 tokens/);

  await navigate("#/settings/integrations/github");
  await eventually(() => expect(heading()).toBe("GitHub"));
  await navigate("#/settings/tokens");
  await eventually(() => expect(heading()).toBe("Tokens"));
  await eventually(() => expect(activeRows().length).toBe(5));
  expect(document.querySelector('[aria-label="New token value"]')).toBe(null);

  const revoked = () => api.calls(TokenService.method.revokeToken).map(call => call.request.name);
  const revokeRunner = () => query('[aria-label="Revoke vm-runner"]');
  await click(revokeRunner());
  expect(revoked(), "revoking asks first").toStrictEqual([]);
  expect(query('[aria-label="Revoke vm-runner?"]').textContent).toMatch(/Its runner stops taking jobs, and the token can’t be brought back/);
  await click(buttonNamed("Keep", query('[aria-label="Revoke vm-runner?"]')));
  expect(document.querySelector('[aria-label="Revoke vm-runner?"]')).toBe(null);
  expect(active()).toBe(revokeRunner());
  await click(revokeRunner());
  await click(buttonNamed("Revoke token", query('[aria-label="Revoke vm-runner?"]')));
  await eventually(() => expect(activeRows().length).toBe(4));
  expect(query("summary", revokedFold()).textContent).toMatch(/3 tokens/);
  expect(revoked()).toStrictEqual(["vm-runner"]);

  await click(query('[aria-label="Revoke alice"]'));
  expect(query('[aria-label="Revoke alice?"]').textContent).toMatch(/This signs you out/);
  await click(buttonNamed("Revoke token", query('[aria-label="Revoke alice?"]')));
  await eventually(() => expect(document.querySelector("#token"), "signed out").toBeTruthy());
});

test("Settings: cold loads show layout-matched skeletons, cached tab switches render immediately while revalidating, errors show cleanly, and sign-out clears the cache", async () => {
  const session: Session = { signedIn: true };
  let githubHandle = "jidoka-bot";
  let setupVersion = 1;
  let githubFailure = "";
  let linearFailure = "";
  const holds = { setup: hold(true), github: hold(true), linear: hold(true), tokens: hold(true) };

  appApi(session)
    .on(SetupService.method.getSetup, async () => {
      await holds.setup.wait();
      return c.getSetup({
        ready: true,
        checks: [check("GitHub", true), check("Runner", true), check("Projects", true)],
        projects: [{ repository: `owner/web-v${setupVersion}`, source: c.ProjectSource.APP, addedBy: "alice" }],
        installUrl: "https://github.com/apps/jidokaagent/installations/new",
      });
    })
    .on(SetupService.method.getGitHubSettings, async () => {
      await holds.github.wait();
      if (githubFailure) return connectFailure("internal", githubFailure);
      return c.githubSettings({
        handle: githubHandle,
        app: { id: 42n, name: "jidokaagent[bot]", installUrl: "https://github.com/apps/jidokaagent/installations/new" },
        repositories: [{ repository: "owner/web", defaultBranch: "main", protected: true, admin: false, warnings: [] }],
      });
    })
    .on(SetupService.method.getLinearSettings, async () => {
      await holds.linear.wait();
      if (linearFailure) return connectFailure("internal", linearFailure);
      return c.linearSettings({
        enabled: false,
        credentialEnv: ["LINEAR_CLIENT_ID", "LINEAR_CLIENT_SECRET"],
        renews: true,
        docs: "https://example.com/linear.md",
      });
    })
    .on(TokenService.method.listTokens, async () => {
      await holds.tokens.wait();
      return { tokens: [c.apiToken({ name: "alice", role: c.TokenRole.OPERATOR, prefix: "mch_1a2b", createdAt: "2026-11-01T12:00:00Z", current: true })] };
    });
  await openApp("#/settings/integrations");

  await eventually(() => expect(heading()).toBe("Integrations"));
  expect(document.querySelector('[data-settings-sub] [data-slot="skeleton"]'), "subtitle geometry reserved while loading").toBeTruthy();
  expect(query("[data-settings-skeleton]").getAttribute("role")).toBe("status");
  expect(query("[data-settings-skeleton]").textContent).toMatch(/Loading integrations/);
  expect(queryAll("[data-settings-skeleton] [data-skeleton-card]").length).toBe(5);
  expect(document.querySelector("[data-settings-refresh]"), "no refresh indicator during cold load").toBe(null);

  await navigate("#/settings/projects");
  await eventually(() => expect(heading()).toBe("Projects"));
  expect(document.querySelector('[data-settings-sub] [data-slot="skeleton"]')).toBeTruthy();
  expect(query("[data-settings-skeleton]").textContent).toMatch(/Loading projects/);
  expect(queryAll("[data-settings-skeleton] [data-skeleton-row]").length).toBe(2);

  await navigate("#/settings/integrations/github");
  await eventually(() => expect(heading()).toBe("GitHub"));
  expect(document.querySelector('[data-settings-sub] [data-slot="skeleton"]')).toBeTruthy();
  expect(query("[data-settings-skeleton]").getAttribute("role")).toBe("status");
  expect(query("[data-settings-skeleton]").textContent).toMatch(/Asking GitHub/);
  expect(queryAll("[data-settings-skeleton] [data-skeleton-row]").length, "three facts and two branches").toBe(5);

  await navigate("#/settings/integrations/linear");
  await eventually(() => expect(heading()).toBe("Linear"));
  expect(document.querySelector('[data-settings-sub] [data-slot="skeleton"]')).toBeTruthy();
  expect(query("[data-settings-skeleton]").textContent).toMatch(/Loading Linear/);
  expect(queryAll("[data-settings-skeleton] [data-skeleton-row]").length, "six facts and one mapping").toBe(7);

  await navigate("#/settings/tokens");
  await eventually(() => expect(heading()).toBe("Tokens"));
  expect(document.querySelector('[data-settings-sub] [data-slot="skeleton"]')).toBeTruthy();
  expect(queryAll("button").find(button => button.textContent === "New token"), "New token waits for the list").toBe(undefined);
  expect(query("[data-settings-skeleton]").getAttribute("role")).toBe("status");
  expect(query("[data-settings-skeleton]").textContent).toMatch(/Loading tokens/);
  expect(queryAll("[data-settings-skeleton] [data-skeleton-row]").length, "three rows of the tokens table").toBe(3);

  githubFailure = "github rate limit exceeded";
  holds.github.pass();
  await navigate("#/settings/integrations/github");
  await eventually(() => expect(query('[role="alert"]').textContent).toMatch(/Github rate limit exceeded\./));
  expect(document.querySelector("[data-settings-skeleton]")).toBe(null);
  expect(document.querySelector("[data-settings-sub]"), "header keeps subtitle row height on error").toBeTruthy();
  githubFailure = "";

  for (const route of Object.values(holds)) await route.open();
  await navigate("#/settings/integrations");
  await eventually(() => expect(query("[data-settings-sub]").textContent).toBe("1 of 5 connected"));
  await navigate("#/settings/integrations/github");
  await eventually(() => expect(query("[data-github-connection]").textContent).toMatch(/jidoka-bot/));
  await navigate("#/settings/integrations/linear");
  await eventually(() => expect(query("[data-linear-howto]").textContent).toMatch(/LINEAR_CLIENT_ID/));
  await navigate("#/settings/tokens");
  await eventually(() => expect(queryAll('table[aria-label="Tokens"] tr[data-token]').length).toBe(1));

  for (const route of Object.values(holds)) route.close();
  setupVersion = 2;
  await navigate("#/settings/projects");
  expect(heading()).toBe("Projects");
  expect(document.querySelector("[data-settings-skeleton]"), "Projects renders from setup prop immediately").toBe(null);
  expect(query("[data-project]").textContent).toMatch(/owner\/web-v1/);
  expect(query<HTMLButtonElement>('[aria-label="Remove owner/web-v1"]').disabled, "background refresh does not disable actions").toBe(false);
  expect(document.querySelector('[data-settings-refresh][aria-label="Refreshing Projects"]'), "shows subtle refresh indicator").toBeTruthy();
  await holds.setup.release();
  await eventually(() => expect(query("[data-project]").textContent).toMatch(/owner\/web-v2/));
  await eventually(() => expect(document.querySelector("[data-settings-refresh]")).toBe(null));

  githubHandle = "jidoka-bot-v2";
  await navigate("#/settings/integrations/github");
  expect(heading()).toBe("GitHub");
  expect(document.querySelector("[data-settings-skeleton]"), "GitHub renders cached data immediately").toBe(null);
  expect(query("[data-github-connection]").textContent).toMatch(/jidoka-bot/);
  expect(document.querySelector('[data-settings-refresh][aria-label="Refreshing GitHub"]')).toBeTruthy();
  await holds.github.release();
  await eventually(() => expect(query("[data-github-connection]").textContent).toMatch(/jidoka-bot-v2/));
  await eventually(() => expect(document.querySelector("[data-settings-refresh]")).toBe(null));

  linearFailure = "linear api unavailable";
  await navigate("#/settings/integrations/linear");
  expect(document.querySelector("[data-settings-skeleton]")).toBe(null);
  expect(query("[data-linear-howto]").textContent).toMatch(/LINEAR_CLIENT_ID/);
  await holds.linear.release();
  await eventually(() => expect(query('[role="alert"]').textContent).toMatch(/Linear api unavailable\./));
  expect(query("[data-linear-howto]").textContent, "cached Linear view stays visible on refresh failure").toMatch(/LINEAR_CLIENT_ID/);
  linearFailure = "";

  await navigate("#/settings/tokens");
  expect(document.querySelector("[data-settings-skeleton]")).toBe(null);
  expect(queryAll('table[aria-label="Tokens"] tr[data-token]').length).toBe(1);
  expect(document.querySelector('[data-settings-refresh][aria-label="Refreshing Tokens"]')).toBeTruthy();
  await holds.tokens.release();
  await eventually(() => expect(document.querySelector("[data-settings-refresh]")).toBe(null));

  await click(query('button[aria-label="Sign out"]'));
  await eventually(() => expect(document.querySelector("#token")).toBeTruthy());
  await setValue(query<HTMLInputElement>("#token"), "good");
  await click(query("form button"));
  await eventually(() => expect(heading()).toBe("Tokens"));
  expect(document.querySelector("[data-settings-skeleton]"), "Tokens cache was cleared on sign-out").toBeTruthy();
  expect(document.querySelector("tr[data-token]")).toBe(null);

  await navigate("#/settings/integrations");
  await eventually(() => expect(heading()).toBe("Integrations"));
  expect(document.querySelector("[data-settings-skeleton]"), "setup state was cleared on sign-out").toBeTruthy();
});

test("Settings: mutations on cached Projects and Tokens tabs are not overwritten by stale in-flight background GETs", async () => {
  const session: Session = { signedIn: true };
  const now = new Date().toISOString();
  let projects: c.Friendly<typeof c.ProjectSchema>[] = [{ repository: "owner/web", source: c.ProjectSource.APP, addedBy: "alice" }];
  let tokens: Token[] = [{ name: "alice", role: c.TokenRole.OPERATOR, prefix: "mch_1a2b", createdAt: "2026-11-01T12:00:00Z", current: true }];
  const holds = { setup: hold(), tokens: hold() };

  const makeSetup = () => c.setupPage({
    ready: projects.length > 0,
    checks: [check("GitHub", true), check("Runner", true), check("Projects", projects.length > 0)],
    projects: projects.map(project => ({ ...project })),
    installUrl: "https://github.com/apps/jidokaagent/installations/new",
  });
  const tokenList = () => tokens.map(token => c.apiToken(token));

  appApi(session)
    .on(SetupService.method.getGitHubSettings, () => c.githubSettings({ handle: "jidoka-bot", app: { id: 42n, name: "jidokaagent[bot]" }, repositories: [] }))
    // Reads answer as the server was when they started, no matter how long they wait.
    .on(SetupService.method.getSetup, async () => {
      const snapshot = { setup: makeSetup() };
      await holds.setup.wait();
      return snapshot;
    })
    .on(SetupService.method.addProject, ({ repository }) => {
      projects = [...projects, { repository, source: c.ProjectSource.APP, addedBy: "alice" }];
      return { setup: makeSetup() };
    })
    .on(SetupService.method.removeProject, ({ repository }) => {
      projects = projects.filter(project => project.repository !== repository);
      return { setup: makeSetup() };
    })
    .on(TokenService.method.listTokens, async () => {
      const snapshot = { tokens: tokenList() };
      await holds.tokens.wait();
      return snapshot;
    })
    .on(TokenService.method.createToken, ({ name, role }) => {
      const secret = `mch_abcd${"0".repeat(60)}`;
      const entry: Token = { name, role, prefix: secret.slice(0, 8), createdAt: now };
      tokens = [...tokens, entry];
      return { secret, token: c.apiToken(entry), tokens: tokenList() };
    });
  await openApp("#/settings/tokens");

  await eventually(() => expect(heading()).toBe("Tokens"));
  await eventually(() => expect(queryAll('table[aria-label="Tokens"] tr[data-token]').length).toBe(1));
  await navigate("#/settings/integrations/github");
  await eventually(() => expect(heading()).toBe("GitHub"));

  holds.tokens.close();
  holds.setup.close();
  await navigate("#/settings/tokens");
  expect(heading()).toBe("Tokens");
  expect(queryAll('table[aria-label="Tokens"] tr[data-token]').length).toBe(1);
  await eventually(() => expect(holds.tokens.waiting).toBe(1));

  await click(buttonNamed("New token"));
  await setValue(query<HTMLInputElement>("#token-name"), "mac-mini");
  await click(query('[data-token-form] button[type="submit"]'));
  await eventually(() => expect(queryAll('table[aria-label="Tokens"] tr[data-token]').length).toBe(2));
  expect(query('[aria-label="Tokens"]').textContent).toMatch(/mac-mini/);
  await holds.tokens.release();
  await settle();
  expect(queryAll('table[aria-label="Tokens"] tr[data-token]').length).toBe(2);
  expect(query('[aria-label="Tokens"]').textContent).toMatch(/mac-mini/);

  await navigate("#/settings/integrations/github");
  await eventually(() => expect(heading()).toBe("GitHub"));
  await navigate("#/settings/tokens");
  expect(heading()).toBe("Tokens");
  expect(queryAll('table[aria-label="Tokens"] tr[data-token]').length, "the cache kept the created token").toBe(2);
  expect(query('[aria-label="Tokens"]').textContent).toMatch(/mac-mini/);
  await holds.tokens.release();

  await navigate("#/settings/projects");
  expect(heading()).toBe("Projects");
  expect(queryAll("[data-project]").length).toBe(1);
  await eventually(() => expect(holds.setup.waiting).toBe(1));

  await setValue(query<HTMLInputElement>("#project-repo"), "owner/api");
  await click(query("form[data-project-add] button"));
  await eventually(() => expect(queryAll("[data-project]").length).toBe(2));
  expect(query("section[aria-label='Projects']").textContent).toMatch(/owner\/api/);
  await holds.setup.release();
  await settle();
  expect(queryAll("[data-project]").length).toBe(2);
  expect(query("section[aria-label='Projects']").textContent).toMatch(/owner\/api/);

  await navigate("#/settings/integrations/github");
  await eventually(() => expect(heading()).toBe("GitHub"));
  await navigate("#/settings/projects");
  expect(heading()).toBe("Projects");
  expect(queryAll("[data-project]").length, "App setup state kept the added project").toBe(2);
  expect(query("section[aria-label='Projects']").textContent).toMatch(/owner\/api/);
  await holds.setup.release();

  await returnToWindow();
  await eventually(() => expect(holds.setup.waiting).toBe(1));

  await click(query('[aria-label="Remove owner/api"]'));
  await confirmIn("Remove owner/api?", "Remove repository");
  await eventually(() => expect(queryAll("[data-project]").length).toBe(1));
  expect(query("section[aria-label='Projects']").textContent).not.toMatch(/owner\/api/);

  await holds.setup.release();
  await settle();
  expect(queryAll("[data-project]").length, "stale focus refresh did not re-add removed project").toBe(1);
  expect(query("section[aria-label='Projects']").textContent).not.toMatch(/owner\/api/);

  holds.tokens.pass();
  holds.setup.pass();
  projects = [...projects, { repository: "owner/mobile", source: c.ProjectSource.APP, addedBy: "alice" }];
  await returnToWindow();
  await eventually(() => expect(query("section[aria-label='Projects']").textContent).toMatch(/owner\/mobile/));
});

test("Settings: Projects shows each project's cap, an admin sets and clears the cap of one added in the web app, and config.yaml's are changed there", async () => {
  const session: Session = { signedIn: true };
  const projects: c.Friendly<typeof c.ProjectSchema>[] = [
    { repository: "owner/api", source: c.ProjectSource.CONFIG, maxRunningJobs: 1 },
    { repository: "owner/docs", source: c.ProjectSource.CONFIG },
    { repository: "owner/web", source: c.ProjectSource.APP, addedBy: "alice" },
  ];
  const saving = hold();
  let refuse = true;
  const setup = () => c.setupPage({ ready: true, checks: [check("Projects", true)], projects: projects.map(project => ({ ...project })) });
  const api = appApi(session)
    .on(SetupService.method.getSetup, () => ({ setup: setup() }))
    .on(SetupService.method.updateProject, async ({ project }) => {
      await saving.wait();
      if (refuse) {
        refuse = false;
        return connectFailure("unavailable", "the database is not answering");
      }
      projects[2] = { ...projects[2], maxRunningJobs: project?.maxRunningJobs };
      return { setup: setup() };
    });
  await openApp("#/settings/projects");
  await eventually(() => expect(queryAll("[data-project]").length).toBe(3));
  const readsToOpen = api.calls(SetupService.method.getSetup).length;

  const capAndActions = (repository: string) => queryAll(`[data-project="${repository}"] td`).slice(2).map(cell => cell.textContent);
  const field = () => query<HTMLInputElement>('input[aria-label="Cap for owner/web"]');
  const save = () => query<HTMLButtonElement>('button[aria-label="Save cap for owner/web"]');
  expect(queryAll('table[aria-label="Projects"] th').map(head => head.textContent)).toStrictEqual(["Repository", "Source", "Caps", "Actions"]);
  expect(capAndActions("owner/api"), "config.yaml sets its cap, so there is nothing to type in").toStrictEqual(["1 job at onceNo daily budget", "Edit config.yaml to change or remove"]);
  expect(capAndActions("owner/docs")).toStrictEqual(["No capNo daily budget", "Edit config.yaml to change or remove"]);
  expect(field().value).toBe("");
  expect(field().placeholder).toBe("No cap");
  expect(save().disabled, "nothing to save yet").toBe(true);

  await setValue(field(), "0");
  expect(field().getAttribute("aria-invalid")).toBe("true");
  expect(save().disabled, "a cap starts at 1").toBe(true);

  saving.close();
  await setValue(field(), "2");
  await click(save());
  await eventually(() => expect(save().textContent).toBe("Saving"));
  expect(save().getAttribute("aria-busy")).toBe("true");
  expect(field().disabled).toBe(true);
  await saving.open();
  await eventually(() => expect(query('[role="alert"]').textContent).toMatch(/The database is not answering/));
  expect(field().value).toBe("2");

  await click(save());
  await eventually(() => expect(save().disabled, "the saved cap is what the field shows").toBe(true));
  expect(field().value).toBe("2");
  expect(save().textContent).toBe("Save cap");
  expect(document.querySelector('[role="alert"]')).toBe(null);

  await setValue(field(), "");
  await click(save());
  await eventually(() => expect(save().disabled).toBe(true));
  expect(field().value).toBe("");
  expect(api.calls(SetupService.method.updateProject).map(call => call.wire)).toStrictEqual([
    { project: { repository: "owner/web", maxRunningJobs: 2 }, updateMask: "maxRunningJobs" },
    { project: { repository: "owner/web", maxRunningJobs: 2 }, updateMask: "maxRunningJobs" },
    { project: { repository: "owner/web" }, updateMask: "maxRunningJobs" },
  ]);
  expect(api.calls(SetupService.method.getSetup).length, "each answer is the new setup, so the page does not ask again").toBe(readsToOpen);
});

test("Settings: Projects shows each project's daily budget, and an admin sets and clears the one of a project added in the web app", async () => {
  const session: Session = { signedIn: true };
  const projects: c.Friendly<typeof c.ProjectSchema>[] = [
    { repository: "owner/api", source: c.ProjectSource.CONFIG, dailyBudget: { tokens: 2_000_000n, usd: 50 } },
    { repository: "owner/web", source: c.ProjectSource.APP, addedBy: "alice" },
  ];
  const setup = () => c.setupPage({ ready: true, checks: [check("Projects", true)], projects: projects.map(project => ({ ...project })) });
  const api = appApi(session)
    .on(SetupService.method.getSetup, () => ({ setup: setup() }))
    .on(SetupService.method.updateProject, ({ project }) => {
      projects[1] = { ...projects[1], dailyBudget: project?.dailyBudget };
      return { setup: setup() };
    });
  await openApp("#/settings/projects");
  await eventually(() => expect(queryAll("[data-project]").length).toBe(2));

  expect(query('[data-project="owner/api"] [data-daily-budget-line]').textContent, "config.yaml sets it").toBe("2M tokens and $50.00 a day");
  const dollars = () => query<HTMLInputElement>('input[aria-label="Daily dollars for owner/web"]');
  const tokens = () => query<HTMLInputElement>('input[aria-label="Daily tokens for owner/web"]');
  const save = () => query<HTMLButtonElement>('button[aria-label="Save daily budget for owner/web"]');
  expect(save().disabled, "nothing to save yet").toBe(true);

  await setValue(dollars(), "-1");
  expect(dollars().getAttribute("aria-invalid")).toBe("true");
  expect(save().disabled, "a budget starts at 0").toBe(true);

  await setValue(dollars(), "20");
  await click(save());
  await eventually(() => expect(save().disabled, "the saved budget is what the fields show").toBe(true));
  expect(dollars().value).toBe("20");
  expect(tokens().value).toBe("");

  await setValue(dollars(), "");
  await click(save());
  await eventually(() => expect(save().disabled).toBe(true));
  expect(api.calls(SetupService.method.updateProject).map(call => call.wire)).toStrictEqual([
    { project: { repository: "owner/web", dailyBudget: { usd: 20 } }, updateMask: "dailyBudget" },
    { project: { repository: "owner/web" }, updateMask: "dailyBudget" },
  ]);
});

test("Settings: Projects shows each project's home repository, and an admin sets and clears the one of a project added in the web app", async () => {
  const session: Session = { signedIn: true };
  const projects: c.Friendly<typeof c.ProjectSchema>[] = [
    { repository: "owner/home", source: c.ProjectSource.CONFIG },
    { repository: "owner/api", source: c.ProjectSource.CONFIG, home: "owner/home" },
    { repository: "owner/docs", source: c.ProjectSource.CONFIG },
    { repository: "owner/web", source: c.ProjectSource.APP, addedBy: "alice" },
  ];
  let refuse = true;
  const setup = () => c.setupPage({ ready: true, checks: [check("Projects", true)], projects: projects.map(project => ({ ...project })) });
  const api = appApi(session)
    .on(SetupService.method.getSetup, () => ({ setup: setup() }))
    .on(SetupService.method.updateProject, ({ project }) => {
      if (refuse) {
        refuse = false;
        return connectFailure("invalid_argument", "the home repository of owner/web, owner/home, is not a project");
      }
      projects[3] = { ...projects[3], home: project?.home };
      return { setup: setup() };
    });
  await openApp("#/settings/projects");
  await eventually(() => expect(queryAll("[data-project]").length).toBe(4));

  const name = (repository: string) => query(`[data-project="${repository}"] td`).textContent;
  const field = () => query<HTMLSelectElement>('select[aria-label="Home repository for owner/web"]');
  const save = () => document.querySelector<HTMLButtonElement>('button[aria-label="Save home repository for owner/web"]');
  expect(name("owner/home")).toMatch(/Home repository of 1 project$/);
  expect(name("owner/api")).toMatch(/Home repository: owner\/home$/);
  expect(name("owner/docs")).not.toMatch(/Home repository/);
  expect([...field().options].map(option => option.value), "a project that has a home repository cannot be one").toStrictEqual(["", "owner/home", "owner/docs"]);
  expect(save(), "nothing to save yet").toBe(null);

  await setValue(field(), "owner/home");
  await click(save()!);
  await eventually(() => expect(query('[role="alert"]').textContent).toMatch(/is not a project/));
  expect(field().value, "a refused choice stays, to try again").toBe("owner/home");

  await click(save()!);
  await eventually(() => expect(name("owner/home")).toMatch(/Home repository of 2 projects$/));
  expect(save()).toBe(null);
  expect(field().value).toBe("owner/home");

  await setValue(field(), "");
  await click(save()!);
  await eventually(() => expect(name("owner/home")).toMatch(/Home repository of 1 project$/));
  expect(api.calls(SetupService.method.updateProject).map(call => call.wire)).toStrictEqual([
    { project: { repository: "owner/web", home: "owner/home" }, updateMask: "home" },
    { project: { repository: "owner/web", home: "owner/home" }, updateMask: "home" },
    { project: { repository: "owner/web" }, updateMask: "home" },
  ]);
});

test("Settings: Projects shows each project's auto-merge, and an admin turns it on and off for one added in the web app", async () => {
  const session: Session = { signedIn: true };
  const projects: c.Friendly<typeof c.ProjectSchema>[] = [
    { repository: "owner/api", source: c.ProjectSource.CONFIG, autoMerge: true },
    { repository: "owner/docs", source: c.ProjectSource.CONFIG },
    { repository: "owner/web", source: c.ProjectSource.APP, addedBy: "alice" },
  ];
  const saving = hold();
  let refuse = true;
  const setup = () => c.setupPage({ ready: true, checks: [check("Projects", true)], projects: projects.map(project => ({ ...project })) });
  const api = appApi(session)
    .on(SetupService.method.getSetup, () => ({ setup: setup() }))
    .on(SetupService.method.updateProject, async ({ project }) => {
      await saving.wait();
      if (refuse) {
        refuse = false;
        return connectFailure("unavailable", "the database is not answering");
      }
      projects[2] = { ...projects[2], autoMerge: project?.autoMerge };
      return { setup: setup() };
    })
    .on(c.InsightsService.method.getStats, ({ days }) => c.stats({ days, byRepository: [{ name: "owner/web", agreement: { agreed: 10, tooLoose: 1, tooStrict: 1 } }] }));
  await openApp("#/settings/projects");
  await eventually(() => expect(queryAll("[data-project]").length).toBe(3));

  const name = (repository: string) => query(`[data-project="${repository}"] td`).textContent;
  const toggle = () => query<HTMLInputElement>('input[role="switch"][aria-label="Auto-merge for owner/web"]');
  expect(queryAll('input[role="switch"]').length, "config.yaml's projects have nothing to switch").toBe(1);
  await eventually(() => expect(queryAll("[data-agreement]").length).toBe(3));
  expect(name("owner/api")).toMatch(/Auto-merge on\. Set in config\.yaml\.No verdicts answered in 30 days$/);
  expect(name("owner/docs")).toMatch(/Auto-merge off \(observe mode\)\. Set in config\.yaml\.No verdicts answered in 30 days$/);
  expect(query('[data-project="owner/web"] [data-agreement]').textContent).toBe("Agreement 83%, 10 of 12 verdicts, 1 too loose");
  expect(api.calls(c.InsightsService.method.getStats).map(call => call.request.days), "one read for every project").toStrictEqual([30]);
  expect(name("owner/web"), "a project starts in observe mode").toMatch(/Auto-merge off \(observe mode\)/);
  expect(toggle().checked).toBe(false);

  saving.close();
  await click(toggle());
  await eventually(() => expect(toggle().getAttribute("aria-busy")).toBe("true"));
  expect(toggle().disabled).toBe(true);
  expect(toggle().checked, "it is not on until it is saved").toBe(false);
  await saving.open();
  await eventually(() => expect(query('[role="alert"]').textContent).toMatch(/The database is not answering/));
  expect(toggle().checked).toBe(false);

  await click(toggle());
  await eventually(() => expect(toggle().checked).toBe(true));
  expect(name("owner/web")).toMatch(/Auto-merge on/);
  expect(document.querySelector('[role="alert"]')).toBe(null);

  await click(toggle());
  await eventually(() => expect(toggle().checked).toBe(false));
  expect(api.calls(SetupService.method.updateProject).map(call => call.wire)).toStrictEqual([
    { project: { repository: "owner/web", autoMerge: true }, updateMask: "autoMerge" },
    { project: { repository: "owner/web", autoMerge: true }, updateMask: "autoMerge" },
    { project: { repository: "owner/web" }, updateMask: "autoMerge" },
  ]);
});

test("Settings surfaces linear.projects, github_issues and reload copy", async () => {
  const session: Session = { signedIn: true };
  let linearMode = "projects_only";
  let githubIssuesEnabled = true;

  appApi(session)
    .on(SetupService.method.getSetup, () => c.getSetup({
      ready: true,
      checks: [
        check("GitHub", true),
        check("Runner", true),
        check("Projects", true),
        { name: "Linear", ok: true, required: false, detail: "On. Issues assigned to the Jidoka app start jobs." },
        githubIssuesEnabled
          ? { name: "GitHub Issues", ok: true, required: false, detail: 'On. Open issues labeled "jidoka" in 2 watched repositories start jobs.' }
          : { name: "GitHub Issues", ok: false, required: false, detail: "Off. This is optional.", fix: "Add a github_issues section to config.yaml to start jobs from labeled GitHub issues.", link: "https://example.com/github-issues.md#set-it-up" },
      ],
      projects: [{ repository: "owner/app", source: c.ProjectSource.CONFIG }],
    }))
    .on(SetupService.method.getGitHubSettings, () => c.githubSettings({
      handle: "jidoka-bot",
      issues: githubIssuesEnabled
        ? {
            enabled: true,
            label: "jidoka",
            inProgressLabel: "in-progress",
            allowedApps: ["41898282"],
            repositories: ["owner/app", "owner/docs"],
            pipeline: "default",
            pollInterval: 60000,
            maxJobsPerHour: 10,
            docs: "https://example.com/github-issues.md#set-it-up",
          }
        : { enabled: false, docs: "https://example.com/github-issues.md#set-it-up" },
      repositories: [{ repository: "owner/app", defaultBranch: "main", protected: true, admin: false, warnings: [] }],
    }))
    .on(SetupService.method.getLinearSettings, () => c.linearSettings({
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
    }))
    .on(PipelineService.method.listPipelines, () => c.listPipelines({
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
    }))
    .on(AgentService.method.listAgents, () => c.listAgents())
    .on(TokenService.method.listTokens, () => ({ tokens: [] }));
  await openApp("#/settings/integrations");

  await eventually(() => expect(query('[data-integration="Linear"]').dataset.state).toBe("connected"));
  expect(query('[data-integration="GitHub"]').dataset.state).toBe("connected");
  expect(query('[data-integration="Linear"] a').getAttribute("href")).toBe("#/settings/integrations/linear");

  await navigate("#/settings/integrations/github");
  await eventually(() => expect(heading()).toBe("GitHub"));
  await eventually(() => expect(document.querySelector('[aria-labelledby="github-issues-title"]')).toBeTruthy());
  const issuesSection = () => query('[aria-labelledby="github-issues-title"]').textContent;
  expect(issuesSection()).toMatch(/GitHub Issues.*On/);
  expect(issuesSection()).toMatch(/Trigger label.*jidoka/);
  expect(issuesSection()).toMatch(/In-progress label.*in-progress/);
  expect(issuesSection()).toMatch(/Watched repositories.*owner\/app.*owner\/docs/);
  expect(issuesSection()).toMatch(/Who may start jobs.*write access/);
  expect(issuesSection()).toMatch(/Allowed apps.*41898282/);
  expect(issuesSection()).toMatch(/Pipeline.*default/);
  expect(issuesSection()).toMatch(/Poll interval.*Every 1m/);
  expect(issuesSection()).toMatch(/Limit.*10 jobs an hour/);

  githubIssuesEnabled = false;
  await navigate("#/settings/integrations");
  await eventually(() => expect(heading()).toBe("Integrations"));
  await navigate("#/settings/integrations/github");
  await eventually(() => expect(issuesSection()).toMatch(/GitHub Issues.*Off/));
  expect(issuesSection()).toMatch(/github_issues.*jidoka reload/);

  await navigate("#/settings/integrations/linear");
  await eventually(() => expect(heading()).toBe("Linear"));
  await eventually(() => expect(document.querySelector('[aria-labelledby="linear-projects-title"]')).toBeTruthy());
  expect(query('[aria-labelledby="linear-projects-title"]').textContent).toMatch(/Jidoka.*owner\/app/);
  expect(document.querySelector('[aria-labelledby="teams-title"]'), "project-only config hides empty teams section").toBe(null);
  expect(query('[data-settings-page="integrations/linear"]').textContent).not.toMatch(/No teams are mapped/);

  linearMode = "both";
  await navigate("#/settings/integrations/github");
  await eventually(() => expect(heading()).toBe("GitHub"));
  await navigate("#/settings/integrations/linear");
  await eventually(() => expect(document.querySelector('[aria-labelledby="teams-title"]')).toBeTruthy());
  expect(query('[aria-labelledby="linear-projects-title"]').textContent).toMatch(/take precedence over team mappings/);
  expect(query('[aria-labelledby="linear-projects-title"]').textContent).toMatch(/Jidoka.*owner\/app/);
  expect(query('[aria-labelledby="teams-title"]').textContent).toMatch(/ENG.*owner\/eng/);
});

const { TeamService } = c;

test("Settings Account and Team show skeletons on cold load, preserve cached data across tab switches, and clear on sign-out", async () => {
  const pending = new Map<string, (() => void)[]>();
  let signedIn = true;
  let memberName = "Boss v1";
  let sessionAgent = "Chrome v1";

  const api = mockApi()
    .on(IdentityService.method.getAuthStatus, () => c.authStatus({ authenticated: signedIn }))
    .on(IdentityService.method.signIn, () => { signedIn = true; return { tokenName: "boss" }; })
    .on(IdentityService.method.signOut, () => { signedIn = false; return {}; });
  const whenSignedIn = <I extends DescMessage, O extends DescMessage>(method: DescMethodUnary<I, O>, handler: Handler<I, O>) =>
    api.on(method, (request, call) => (signedIn ? handler(request, call) : connectFailure("unauthenticated", "unauthorized")));
  const hold = <I extends DescMessage, O extends DescMessage>(method: DescMethodUnary<I, O>, answer: () => MessageInitShape<O>) =>
    whenSignedIn(method, () => new Promise<MessageInitShape<O>>(resolve => {
      pending.set(method.name, [...(pending.get(method.name) ?? []), () => resolve(answer())]);
    }));
  whenSignedIn(IdentityService.method.getMe, () => c.me({ user: { id: "usr_1", githubLogin: "boss", name: "Boss" } }));
  whenSignedIn(SetupService.method.getSetup, () => c.getSetup());
  whenSignedIn(RunnerService.method.listRunners, () => ({ runners: [], queue: { waiting: 0 } }));
  hold(IdentityService.method.listMySessions, () => ({ sessions: [c.browserSession({ id: "ses_1", userAgent: sessionAgent, ipAddress: "127.0.0.1", createdAt: "2026-11-26T12:00:00Z", lastSeenAt: "2026-11-26T12:00:00Z", current: true })] }));
  hold(TeamService.method.listMembers, () => ({ members: [c.teamMember({ id: "usr_1", role: c.UserRole.ADMIN, githubLogin: "boss", name: memberName, email: "boss@team.example", lastSeenAt: "2026-11-26T12:00:00Z" })] }));
  hold(TeamService.method.listInvites, () => ({ invites: [c.teamInvite({ id: "inv_1", role: c.UserRole.MEMBER, githubLogin: "newdev", expiresAt: "2026-12-03T00:00:00Z" })] }));

  const release = async (method: DescMethodUnary) => {
    await eventually(() => expect((pending.get(method.name) || []).length > 0, `expected pending request for ${method.name}`).toBeTruthy());
    const resolvers = (pending.get(method.name) ?? []).splice(0);
    await act(async () => { for (const done of resolvers) done(); });
  };

  await openApp("#/settings/account");

  await eventually(() => expect(document.querySelector("h1")?.textContent).toBe("My account"));
  expect(document.querySelector("[data-settings-sub]")).toBeTruthy();
  expect(document.querySelector("[data-settings-skeleton][role='status'][aria-busy='true']")).toBeTruthy();
  expect(document.querySelectorAll("[data-settings-skeleton] [data-skeleton-row]").length).toBe(2);
  expect(document.querySelector("p.page-note[role='status']")).toBe(null);
  expect(document.querySelector("[data-settings-refresh]")).toBe(null);

  await release(IdentityService.method.listMySessions);
  await eventually(() => expect(document.querySelector('table[aria-label="Sessions"]')?.textContent || "").toMatch(/Chrome v1/));
  expect(document.querySelector("[data-settings-skeleton]")).toBe(null);

  await navigate("#/settings/team");
  await eventually(() => expect(document.querySelector("h1")?.textContent).toBe("Team"));
  expect(document.querySelector("[data-settings-sub]")).toBeTruthy();
  const skeletons = queryAll("[data-settings-skeleton][role='status'][aria-busy='true']");
  expect(skeletons.map(skeleton => skeleton.querySelectorAll("[data-skeleton-row]").length), "members, then invites, in the shape of their tables").toStrictEqual([3, 2]);
  expect(document.querySelector("p.page-note[role='status']")).toBe(null);

  await release(TeamService.method.listMembers);
  await release(TeamService.method.listInvites);
  await eventually(() => expect(document.querySelector('tr[data-member="boss"]')?.textContent || "").toMatch(/Boss v1/));
  expect(document.querySelector('tr[data-invite="inv_1"]')).toBeTruthy();

  sessionAgent = "Chrome v2";
  await navigate("#/settings/account");
  expect(document.querySelector("h1")?.textContent).toBe("My account");
  expect(document.querySelector("[data-settings-skeleton]"), "Account renders cached sessions immediately").toBe(null);
  expect(document.querySelector('table[aria-label="Sessions"]')?.textContent || "").toMatch(/Chrome v1/);
  expect(document.querySelector('[data-settings-refresh][aria-label="Refreshing My account"]')).toBeTruthy();
  await release(IdentityService.method.listMySessions);
  await eventually(() => expect(document.querySelector('table[aria-label="Sessions"]')?.textContent || "").toMatch(/Chrome v2/));
  await eventually(() => expect(document.querySelector("[data-settings-refresh]")).toBe(null));

  memberName = "Boss v2";
  await navigate("#/settings/team");
  expect(document.querySelector("h1")?.textContent).toBe("Team");
  expect(document.querySelector("[data-settings-skeleton]"), "Team renders cached content immediately").toBe(null);
  expect(document.querySelector('tr[data-member="boss"]')?.textContent || "").toMatch(/Boss v1/);
  expect(document.querySelector('[data-settings-refresh][aria-label="Refreshing Team"]')).toBeTruthy();
  await release(TeamService.method.listMembers);
  await release(TeamService.method.listInvites);
  await eventually(() => expect(document.querySelector('tr[data-member="boss"]')?.textContent || "").toMatch(/Boss v2/));
  await eventually(() => expect(document.querySelector("[data-settings-refresh]")).toBe(null));

  await click(query('button[aria-label="Sign out"]'));
  await eventually(() => expect(document.querySelector("#token")).toBeTruthy());
  await setValue(query<HTMLInputElement>("#token"), "good");
  await click(query("form button"));
  await eventually(() => expect(document.querySelector("h1")?.textContent).toBe("Team"));
  expect(document.querySelectorAll("[data-settings-skeleton]").length, "Team cache cleared on sign-out").toBe(2);
});
