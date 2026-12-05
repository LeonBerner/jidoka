import assert from "node:assert/strict";
import test from "node:test";
import { act } from "react";
import { JSDOM } from "jsdom";
import { createServer } from "vite";

const check = (name, ok, required = true) => ({ name, ok, required, detail: `${name} detail`, fix: ok ? "" : `Fix ${name}` });

test("Settings: a new install opens on the overview, each page has a route, and projects and tokens change", { timeout: 30000 }, async context => {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/", pretendToBeVisual: true });
  const previous = new Map();
  for (const name of ["window", "document", "navigator", "localStorage", "Event", "MouseEvent", "HTMLElement", "getComputedStyle", "requestAnimationFrame", "cancelAnimationFrame", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }
  let projects = [];
  let runner = false;
  let linear = false;
  let signedIn = true;
  let factoryUpdates = [];
  const added = [];
  const created = [];
  const regenerated = [];
  const revoked = [];
  let copiedText = "";
  Object.defineProperty(dom.window.navigator, "clipboard", {
    configurable: true,
    value: { writeText: async value => { copiedText = value; } },
  });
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
    install_url: "https://github.com/apps/jidokaagent/installations/new",
    ...(factoryUpdates.length ? { factory_updates: factoryUpdates } : {}),
  });
  const now = new Date().toISOString();
  let tokens = [
    { name: "alice", role: "operator", prefix: "mch_1a2b", created_at: "2026-11-01T12:00:00Z", last_used_at: now, current: true },
    { name: "vm-runner", role: "runner", created_at: "2026-11-02T12:00:00Z" },
    { name: "old", role: "all", created_at: "2026-10-01T12:00:00Z", revoked_at: "2026-10-05T12:00:00Z" },
  ];
  const reply = (status, body) => ({ ok: status < 400, status, json: async () => body });
  globalThis.fetch = async (url, options = {}) => {
    if (url === "/api/v1/auth/status") return reply(200, { authenticated: signedIn, methods: [], token_signin_enabled: true });
    if (!signedIn) return reply(401, { error: "a token is required" });
    if (url === "/api/v1/me") return reply(200, { auth_method: "token", role: "admin", version: "v1.0.0", token_name: "alice" });
    if (url === "/api/v1/repositories") return reply(200, { repositories: [], name: "alice" });
    if (url === "/api/v1/setup") return reply(200, setup());
    if (url === "/api/v1/projects" && options.method === "POST") {
      const { repo } = JSON.parse(options.body);
      added.push(repo);
      if (repo === "owner/missing") return reply(400, { error: "the GitHub App is not installed on owner/missing" });
      projects = [{ repo, source: "app", added_by: "alice" }];
      return reply(200, setup());
    }
    if (url === "/api/v1/projects/owner/web" && options.method === "DELETE") { projects = []; return reply(200, setup()); }
    if (url === "/api/v1/settings/github") return reply(200, {
      handle: "jidoka-bot", auto_merge: true, app: { id: 42, name: "jidokaagent[bot]", install_url: "https://github.com/apps/jidokaagent/installations/new" },
      repositories: [
        { repo: "owner/web", default_branch: "main", protected: true, admin: false, warnings: [] },
        { repo: "owner/api", default_branch: "trunk", protected: false, admin: true, warnings: ["trunk has no branch protection, and auto-merge is on.", "The login is an admin here."] },
      ],
    });
    if (url === "/api/v1/settings/linear") return reply(200, linear
      ? { enabled: true, app_user_id: "app-1", allowed_users: ["alice@example.com"], preset: "default", teams: [], poll_seconds: 60, max_jobs_per_hour: 10, credential_env: ["LINEAR_CLIENT_ID", "LINEAR_CLIENT_SECRET"], renews: true, docs: "https://example.com/linear.md#set-it-up" }
      : { enabled: false, allowed_users: [], teams: [], credential_env: ["LINEAR_CLIENT_ID", "LINEAR_CLIENT_SECRET"], renews: true, docs: "https://example.com/linear.md#set-it-up" });
    if (url === "/api/v1/tokens" && (!options.method || options.method === "GET")) return reply(200, { tokens });
    if (url === "/api/v1/tokens" && options.method === "POST") {
      const { name, role, scope } = JSON.parse(options.body);
      created.push(scope ? { name, role, scope } : { name, role });
      if (tokens.some(token => token.name === name && !token.revoked_at)) return reply(409, { error: "an active token with this name exists" });
      const secret = `mch_abcd${"0".repeat(60)}`;
      const prefix = secret.slice(0, 8);
      const entry = { name, role, ...(scope ? { scope } : {}), prefix, created_at: now };
      tokens = [...tokens, entry];
      return reply(201, { token: secret, name, role, ...(scope ? { scope } : {}), prefix, tokens });
    }
    if (url.startsWith("/api/v1/tokens/") && url.endsWith("/regenerate") && options.method === "POST") {
      const name = decodeURIComponent(url.slice("/api/v1/tokens/".length, -"/regenerate".length));
      regenerated.push(name);
      const existing = tokens.find(token => token.name === name && !token.revoked_at);
      if (!existing) return reply(404, { error: `no active token is named ${name}` });
      const secret = `mch_ef99${"1".repeat(60)}`;
      const prefix = secret.slice(0, 8);
      tokens = [
        ...tokens.map(token => token === existing ? { ...token, revoked_at: now, current: false } : token),
        { name, role: existing.role, ...(existing.scope ? { scope: existing.scope } : {}), prefix, created_at: now, current: existing.current },
      ];
      return reply(200, { token: secret, name, role: existing.role, ...(existing.scope ? { scope: existing.scope } : {}), prefix, tokens });
    }
    if (url.startsWith("/api/v1/tokens/") && options.method === "DELETE") {
      const name = decodeURIComponent(url.slice("/api/v1/tokens/".length));
      revoked.push(name);
      if (name === "alice") { signedIn = false; return { ok: true, status: 204, json: async () => null }; }
      tokens = tokens.map(token => token.name === name && !token.revoked_at ? { ...token, revoked_at: now } : token);
      return reply(200, { tokens });
    }
    if (url === "/api/v1/pipelines") return reply(200, {
      default: "default",
      pipelines: [
        {
          name: "default",
          description: "Implement and open a pull request.",
          timeout_millis: 3600000,
          steps: [
            { name: "checkout", run: "checkout.sh", scripts: [{ path: "scripts/checkout.sh", content: "#!/bin/sh\ngit clone repo\n" }], timeout_millis: 300000, agents: [] },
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
          timeout_millis: 3600000,
          steps: [
            { name: "checkout", run: "checkout.sh", scripts: [{ path: "scripts/checkout.sh", content: "#!/bin/sh\ngit clone repo\n" }], timeout_millis: 300000, agents: [] },
            { name: "implement", run: "jidoka agent implement", agents: [{ name: "implement", harness: "agy", model: "gemini-4-neon-high" }] },
            { name: "review", run: "review.sh", scripts: [{ path: "scripts/review.sh", content: "#!/bin/sh\njidoka agent review\n" }], agents: [{ name: "review", harness: "claude", model: "opus" }] },
          ],
        },
      ],
      ...(factoryUpdates.length ? { updates: factoryUpdates } : {}),
    });
    if (url === "/api/v1/agents") return reply(200, {
      agents: [
        {
          name: "implement",
          harness: "claude",
          model: "opus",
          prompt: "Implement the requested change with tests.",
          presets: ["default", "neon"],
          uses: [
            { preset: "default", step: "implement", harness: "claude", model: "opus" },
            { preset: "neon", step: "implement", harness: "agy", model: "gemini-4-neon-high" },
          ],
        },
        {
          name: "review",
          harness: "claude",
          model: "sonnet",
          prompt: "Review the diff carefully.",
          presets: ["default", "neon"],
          uses: [
            { preset: "default", step: "review", harness: "claude", model: "sonnet" },
            { preset: "neon", step: "review", harness: "claude", model: "opus" },
          ],
        },
        {
          name: "implement-legacy",
          harness: "codex",
          model: "gpt-5",
          prompt: "Implement the requested change with tests.",
          presets: ["legacy"],
          uses: [
            { preset: "legacy", step: "implement", harness: "codex", model: "gpt-5" },
          ],
        },
        {
          name: "spec-writer",
          harness: "agy",
          prompt: "Write a detailed specification.",
          presets: ["spec"],
          uses: [
            { preset: "spec", step: "write", harness: "agy" },
          ],
        },
        {
          name: "unused-codex",
          harness: "codex",
          prompt: "Legacy unused instructions.",
          presets: [],
          uses: [],
        },
      ],
    });
    if (url === "/api/v1/tickets") return reply(200, { tickets: [] });
    if (url === "/api/v1/runners") return reply(200, { runners: [], queue: { waiting: 0 } });
    return reply(404, { error: `no route ${url}` });
  };
  const server = await createServer({ server: { middlewareMode: true, hmr: false }, appType: "custom" });
  let root;
  context.after(async () => {
    globalThis.IS_REACT_ACT_ENVIRONMENT = true;
    await act(async () => root?.unmount());
    await server.close();
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else delete globalThis[name];
    }
  });
  globalThis.IS_REACT_ACT_ENVIRONMENT = false;
  root = (await server.ssrLoadModule("/src/main.jsx")).appRoot;
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;

  const heading = () => document.querySelector("h1")?.textContent;
  const marked = () => document.querySelector('[data-settings-nav] a[aria-current="page"]')?.textContent;
  const go = async hash => act(async () => {
    window.location.hash = hash;
    window.dispatchEvent(new window.HashChangeEvent("hashchange"));
  });

  // A new install opens on the overview until every required step is done.
  await eventually(() => assert.equal(window.location.hash, "#/settings/overview"));
  window.dispatchEvent(new window.HashChangeEvent("hashchange"));
  await eventually(() => assert.equal(heading(), "Overview"));
  assert.equal(marked(), "Overview");
  assert.ok(document.querySelector('main[data-tokens] [data-settings-page="overview"][data-tokens]'), "the overview draws on the tokens");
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
  assert.ok(document.querySelector('[data-tokens][data-settings-page="github"]'), "GitHub is drawn on the tokens");
  assert.equal(document.querySelector(".settings-body"), null, "and leaves the legacy region");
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
  assert.ok(document.querySelector('[data-tokens][data-settings-page="linear"]'), "Linear is drawn on the tokens");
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

  // Pipelines and agents: #/settings/presets redirects cleanly to #/settings/pipelines; horizontal pipelines, extends/override badges, click-to-inspect scripts & prompts, grouped agents, and read-only.
  await go("#/settings/presets");
  await eventually(() => assert.equal(window.location.hash, "#/settings/pipelines"));
  await eventually(() => assert.equal(heading(), "Pipelines and agents"));
  assert.equal(marked(), "Pipelines and agents");
  await eventually(() => assert.deepEqual([...document.querySelectorAll('[aria-label="Steps of default"] .step-name')].map(name => name.textContent), ["checkout", "implement", "review"]));
  assert.match(document.querySelector(".page-sub").textContent, /2 pipelines and 5 agents\./);
  assert.match(document.querySelector(".page-note").textContent, /factory\/pipelines\//);
  assert.equal(document.querySelectorAll(".preset-pipeline").length, 2, "each pipeline renders a horizontal pipeline");
  const neonCard = [...document.querySelectorAll(".preset-card")].find(card => card.textContent.includes("neon"));
  assert.match(neonCard.textContent, /extends default/);
  assert.match(neonCard.textContent, /Antigravity.*gemini-4-neon-high/);
  assert.match(neonCard.querySelector('[aria-label="Steps of neon"]').textContent, /Shell.*checkout\.sh/);
  assert.match(neonCard.querySelector('[aria-label="Steps of neon"]').textContent, /Agent.*overridden/);

  // Clicking a shell step opens its command and script; clicking again closes it.
  await act(async () => neonCard.querySelector('button[aria-label*="checkout"]').click());
  assert.match(neonCard.querySelector(".step-inspector").textContent, /factory\/scripts\/checkout\.sh/);
  assert.match(neonCard.querySelector(".step-inspector").textContent, /git clone repo/);
  await act(async () => neonCard.querySelector('button[aria-label="Close step details"]').click());
  assert.equal(neonCard.querySelector(".step-inspector"), null);

  // Clicking an overridden script+agent step shows script, effective model, override indicator, front matter, and prompt.
  await act(async () => neonCard.querySelector('button[aria-label*="review"]').click());
  const reviewInspector = neonCard.querySelector(".step-inspector").textContent;
  assert.match(reviewInspector, /factory\/scripts\/review\.sh/);
  assert.match(reviewInspector, /factory\/agents\/review\.md/);
  assert.match(reviewInspector, /Overridden/);
  assert.match(reviewInspector, /harness: claude/);
  assert.match(reviewInspector, /Review the diff carefully\./);

  // Agents list groups reusable roles, collapses duplicate prompts into one row, and collapses preset-specific & unused agents behind toggles.
  const reusableRows = [...document.querySelectorAll('[aria-label="Reusable agents"] .agent-row')];
  assert.equal(reusableRows.length, 2);
  assert.match(reusableRows[0].textContent, /implement.*2 variants · same prompt.*default, legacy, neon/);
  await act(async () => reusableRows[0].querySelector("button.agent-row-toggle").click());
  const groupedInspector = reusableRows[0].querySelector(".agent-inspector").textContent;
  assert.match(groupedInspector, /Variants sharing this prompt/);
  assert.match(groupedInspector, /factory\/agents\/implement\.md/);
  assert.match(groupedInspector, /factory\/agents\/implement-legacy\.md/);
  assert.match(groupedInspector, /neon.*implement.*gemini-4-neon-high.*Overridden/);
  assert.match(groupedInspector, /Implement the requested change with tests\./);

  // Expanding a single reusable agent shows its front matter, uses with override status, and prompt.
  await act(async () => reusableRows[1].querySelector("button.agent-row-toggle").click());
  const singleInspector = reusableRows[1].querySelector(".agent-inspector").textContent;
  assert.match(singleInspector, /factory\/agents\/review\.md/);
  assert.match(singleInspector, /harness: claude/);
  assert.match(singleInspector, /model: sonnet/);
  assert.match(singleInspector, /neon.*review.*opus.*Overridden/);
  assert.match(singleInspector, /Review the diff carefully\./);

  // Pipeline-specific agents are collapsed behind a toggle when reusable roles exist.
  assert.equal(document.querySelector('[aria-label="Agents only in spec"]'), null);
  const pipelineSpecificToggle = [...document.querySelectorAll("button")].find(button => /Show pipeline-specific \(1\)/.test(button.textContent));
  assert.ok(pipelineSpecificToggle);
  await act(async () => pipelineSpecificToggle.click());
  assert.match(document.querySelector('[aria-label="Agents only in spec"]').textContent, /spec-writer.*Antigravity default.*spec/);

  assert.equal(document.querySelector('[aria-label="Unused agents"]'), null, "unused agents are collapsed by default");
  const unusedToggle = [...document.querySelectorAll("button")].find(button => /Show unused \(1\)/.test(button.textContent));
  assert.ok(unusedToggle);
  await act(async () => unusedToggle.click());
  assert.match(document.querySelector('[aria-label="Unused agents"]').textContent, /unused-codex.*Codex default.*No pipeline/);
  assert.equal(document.querySelector(".settings-body form, .settings-body input, .settings-body textarea"), null, "nothing here edits the factory");
  assert.equal(document.querySelector(".factory-warning"), null, "no factory warning when up to date");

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
  await eventually(() => assert.ok(document.querySelector(".factory-warning")));
  const warningText = document.querySelector(".factory-warning").textContent;
  assert.match(warningText, /3 factory files are out of date/);
  assert.match(warningText, /jidoka factory upgrade/);
  assert.match(warningText, /jidoka reload/);
  assert.doesNotMatch(warningText, /restart the control plane/);
  assert.match(document.querySelector(".page-note").textContent, /jidoka reload/);
  assert.doesNotMatch(document.querySelector(".page-note").textContent, /restart the control plane/);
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
  assert.ok(document.querySelector('[data-tokens][data-settings-page="tokens"]'), "Tokens is drawn on the design tokens");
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
  assert.deepEqual(created, [{ name: "mac-mini", role: "runner" }]);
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
  assert.equal(copiedText, `mch_abcd${"0".repeat(60)}`);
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

  // Creating scoped bot tokens sends role=operator with scope=run/read and shows scope badges on each row.
  await act(async () => newToken().click());
  await type("#token-name", "grokbot");
  await act(async () => {
    const select = document.querySelector("#token-role");
    select.value = "operator:run";
    select.dispatchEvent(new window.Event("change", { bubbles: true }));
  });
  await act(async () => document.querySelector("[data-token-form] button[type=submit]").click());
  await eventually(() => assert.equal(activeRows().length, 4));
  assert.deepEqual(created[1], { name: "grokbot", role: "operator", scope: "run" });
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
  assert.deepEqual(created[2], { name: "watcher", role: "operator", scope: "read" });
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
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/settings/overview", pretendToBeVisual: true });
  const previous = new Map();
  for (const name of ["window", "document", "navigator", "localStorage", "Event", "MouseEvent", "HTMLElement", "getComputedStyle", "requestAnimationFrame", "cancelAnimationFrame", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }

  let signedIn = true;
  let githubHandle = "jidoka-bot";
  let setupVersion = 1;
  let holdRoutes = new Set(["/api/v1/setup", "/api/v1/settings/github", "/api/v1/settings/linear", "/api/v1/tokens", "/api/v1/pipelines", "/api/v1/agents"]);
  let failRoutes = new Map();
  const pending = new Map();
  const reply = (status, body) => ({ ok: status < 400, status, json: async () => body });

  const makeSetup = () => ({
    ready: true,
    checks: [
      check("GitHub", true),
      check("Runner", true),
      check("Projects", true),
    ],
    projects: [{ repo: `owner/web-v${setupVersion}`, source: "app", added_by: "alice" }],
    install_url: "https://github.com/apps/jidokaagent/installations/new",
  });
  const makeGitHub = () => ({
    handle: githubHandle,
    auto_merge: false,
    app: { id: 42, name: "jidokaagent[bot]", install_url: "https://github.com/apps/jidokaagent/installations/new" },
    repositories: [{ repo: "owner/web", default_branch: "main", protected: true, admin: false, warnings: [] }],
  });
  const makeLinear = () => ({
    enabled: false,
    allowed_users: [],
    teams: [],
    credential_env: ["LINEAR_CLIENT_ID", "LINEAR_CLIENT_SECRET"],
    renews: true,
    docs: "https://example.com/linear.md",
  });
  const makeTokens = () => ({
    tokens: [{ name: "alice", role: "operator", prefix: "mch_1a2b", created_at: "2026-11-01T12:00:00Z", current: true }],
  });
  const makePipelines = () => ({
    default: "default",
    pipelines: [{ name: "default", description: "Default pipeline.", steps: [{ name: "checkout", run: "checkout.sh", agents: [] }] }],
  });
  const makeAgents = () => ({
    agents: [{ name: "implement", harness: "claude", model: "opus", prompt: "Implement.", pipelines: ["default"], uses: [] }],
  });

  const respond = url => {
    if (failRoutes.has(url)) return reply(500, { error: failRoutes.get(url) });
    if (url === "/api/v1/setup") return reply(200, makeSetup());
    if (url === "/api/v1/settings/github") return reply(200, makeGitHub());
    if (url === "/api/v1/settings/linear") return reply(200, makeLinear());
    if (url === "/api/v1/tokens") return reply(200, makeTokens());
    if (url === "/api/v1/pipelines") return reply(200, makePipelines());
    if (url === "/api/v1/agents") return reply(200, makeAgents());
    return reply(404, { error: `no route ${url}` });
  };

  globalThis.fetch = async (url, options = {}) => {
    if (url === "/api/v1/auth/status") {
      return reply(200, { authenticated: signedIn, methods: [], token_signin_enabled: true });
    }
    if (url === "/api/v1/session" && options.method === "POST") {
      signedIn = true;
      return reply(200, { name: "alice" });
    }
    if (url === "/api/v1/session" && options.method === "DELETE") {
      signedIn = false;
      return { ok: true, status: 204, json: async () => null };
    }
    if (!signedIn) return reply(401, { error: "a token is required" });
    if (url === "/api/v1/me") return reply(200, { auth_method: "token", role: "admin", version: "v1.0.0", token_name: "alice" });
    if (url === "/api/v1/repositories") return reply(200, { repositories: [], name: "alice" });
    if (url === "/api/v1/runners") return reply(200, { runners: [], queue: { waiting: 0 } });
    if (holdRoutes.has(url)) {
      return new Promise(resolve => {
        if (!pending.has(url)) pending.set(url, []);
        pending.get(url).push(() => resolve(respond(url)));
      });
    }
    return respond(url);
  };

  const release = async url => {
    await eventually(() => assert.ok((pending.get(url) || []).length > 0, `expected pending request for ${url}`));
    const resolvers = pending.get(url).splice(0);
    await act(async () => { for (const done of resolvers) done(); });
  };

  const server = await createServer({ server: { middlewareMode: true, hmr: false }, appType: "custom" });
  let root;
  context.after(async () => {
    globalThis.IS_REACT_ACT_ENVIRONMENT = true;
    await act(async () => root?.unmount());
    await server.close();
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else delete globalThis[name];
    }
  });
  globalThis.IS_REACT_ACT_ENVIRONMENT = false;
  root = (await server.ssrLoadModule("/src/main.jsx")).appRoot;
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;

  const heading = () => document.querySelector("h1")?.textContent;
  const go = async hash => act(async () => {
    window.location.hash = hash;
    window.dispatchEvent(new window.HashChangeEvent("hashchange"));
  });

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
  assert.ok(document.querySelector(".settings-head .page-sub .skeleton-sub"));
  assert.match(document.querySelector(".settings-skeleton").textContent, /Loading pipelines/);
  assert.equal(document.querySelectorAll(".settings-skeleton .preset-card").length, 2);

  // Cold error state replaces the skeleton with role="alert" without leaving a loading status behind.
  failRoutes.set("/api/v1/settings/github", "github rate limit exceeded");
  holdRoutes.delete("/api/v1/settings/github");
  await go("#/settings/github");
  await eventually(() => assert.match(document.querySelector('[role="alert"]')?.textContent || "", /Github rate limit exceeded\./));
  assert.equal(document.querySelector("[data-settings-skeleton]"), null);
  assert.ok(document.querySelector("[data-settings-sub]"), "header keeps subtitle row height on error");
  failRoutes.delete("/api/v1/settings/github");

  // Populate caches for all tabs by releasing requests cleanly.
  holdRoutes = new Set();
  for (const resolvers of pending.values()) {
    await act(async () => { for (const done of resolvers.splice(0)) done(); });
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
  await eventually(() => assert.equal(document.querySelectorAll(".preset-card").length, 1));

  // Now hold requests again and switch between cached tabs: cached data renders immediately with no skeleton flash.
  holdRoutes = new Set(["/api/v1/setup", "/api/v1/settings/github", "/api/v1/settings/linear", "/api/v1/tokens", "/api/v1/pipelines", "/api/v1/agents"]);
  setupVersion = 2;
  await go("#/settings/projects");
  assert.equal(heading(), "Projects");
  assert.equal(document.querySelector("[data-settings-skeleton]"), null, "Projects renders from setup prop immediately");
  assert.match(document.querySelector("[data-project]")?.textContent || "", /owner\/web-v1/);
  assert.equal(document.querySelector('[aria-label="Remove owner/web-v1"]').disabled, false, "background refresh does not disable actions");
  assert.ok(document.querySelector('[data-settings-refresh][aria-label="Refreshing Projects"]'), "shows subtle refresh indicator");
  await release("/api/v1/setup");
  await eventually(() => assert.match(document.querySelector("[data-project]")?.textContent || "", /owner\/web-v2/));
  await eventually(() => assert.equal(document.querySelector("[data-settings-refresh]"), null));

  githubHandle = "jidoka-bot-v2";
  await go("#/settings/github");
  assert.equal(heading(), "GitHub");
  assert.equal(document.querySelector("[data-settings-skeleton]"), null, "GitHub renders cached data immediately");
  assert.match(document.querySelector("[data-github-connection]").textContent, /jidoka-bot/);
  assert.ok(document.querySelector('[data-settings-refresh][aria-label="Refreshing GitHub"]'));
  await release("/api/v1/settings/github");
  await eventually(() => assert.match(document.querySelector("[data-github-connection]").textContent, /jidoka-bot-v2/));
  await eventually(() => assert.equal(document.querySelector("[data-settings-refresh]"), null));

  // Background revalidation error on a cached tab shows an alert while keeping cached content visible.
  failRoutes.set("/api/v1/settings/linear", "linear api unavailable");
  await go("#/settings/linear");
  assert.equal(document.querySelector("[data-settings-skeleton]"), null);
  assert.match(document.querySelector("[data-linear-howto]").textContent, /LINEAR_CLIENT_ID/);
  await release("/api/v1/settings/linear");
  await eventually(() => assert.match(document.querySelector('[role="alert"]')?.textContent || "", /Linear api unavailable\./));
  assert.match(document.querySelector("[data-linear-howto]").textContent, /LINEAR_CLIENT_ID/, "cached Linear view stays visible on refresh failure");
  failRoutes.delete("/api/v1/settings/linear");

  // Tokens and Presets also render immediately from SWR cache while background refresh is pending.
  await go("#/settings/tokens");
  assert.equal(document.querySelector("[data-settings-skeleton]"), null);
  assert.equal(document.querySelectorAll('table[aria-label="Tokens"] tr[data-token]').length, 1);
  assert.ok(document.querySelector('[data-settings-refresh][aria-label="Refreshing Tokens"]'));
  await release("/api/v1/tokens");
  await eventually(() => assert.equal(document.querySelector("[data-settings-refresh]"), null));

  await go("#/settings/pipelines");
  assert.equal(document.querySelector(".settings-skeleton"), null);
  assert.equal(document.querySelectorAll(".preset-card").length, 1);
  assert.ok(document.querySelector('.settings-refresh[aria-label="Refreshing Pipelines and agents"]'));
  await release("/api/v1/pipelines");
  await release("/api/v1/agents");
  await eventually(() => assert.equal(document.querySelector(".settings-refresh"), null));

  // Signing out clears both the SWR resource cache and setup state so the next session cold-loads with skeletons.
  await act(async () => document.querySelector('button[aria-label="Sign out"]').click());
  await eventually(() => assert.ok(document.querySelector("#token")));
  await type("#token", "good");
  await act(async () => document.querySelector("form button").click());
  await eventually(() => assert.equal(heading(), "Pipelines and agents"));
  assert.ok(document.querySelector(".settings-skeleton"), "Pipelines cache was cleared on sign-out");
  assert.equal(document.querySelector(".preset-card:not(.settings-skeleton .preset-card)"), null);

  await go("#/settings/overview");
  await eventually(() => assert.equal(heading(), "Overview"));
  assert.ok(document.querySelector("[data-settings-skeleton]"), "setup state was cleared on sign-out");
});

test("Settings: mutations on cached Projects and Tokens tabs are not overwritten by stale in-flight background GETs", { timeout: 30000 }, async context => {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/settings/tokens", pretendToBeVisual: true });
  const previous = new Map();
  for (const name of ["window", "document", "navigator", "localStorage", "Event", "MouseEvent", "HTMLElement", "getComputedStyle", "requestAnimationFrame", "cancelAnimationFrame", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }

  const now = new Date().toISOString();
  let projects = [{ repo: "owner/web", source: "app", added_by: "alice" }];
  let tokens = [
    { name: "alice", role: "operator", prefix: "mch_1a2b", created_at: "2026-11-01T12:00:00Z", current: true },
  ];
  let holdRoutes = new Set();
  const pending = new Map();
  const reply = (status, body) => ({ ok: status < 400, status, json: async () => body });

  const makeSetup = () => ({
    ready: projects.length > 0,
    checks: [
      check("GitHub", true),
      check("Runner", true),
      check("Projects", projects.length > 0),
    ],
    projects: projects.map(project => ({ ...project })),
    install_url: "https://github.com/apps/jidokaagent/installations/new",
  });

  globalThis.fetch = async (url, options = {}) => {
    const method = options.method || "GET";
    if (url === "/api/v1/auth/status") return reply(200, { authenticated: true, methods: [], token_signin_enabled: true });
    if (url === "/api/v1/me") return reply(200, { auth_method: "token", role: "admin", version: "v1.0.0", token_name: "alice" });
    if (url === "/api/v1/repositories") return reply(200, { repositories: [], name: "alice" });
    if (url === "/api/v1/runners") return reply(200, { runners: [], queue: { waiting: 0 } });
    if (url === "/api/v1/settings/github") return reply(200, {
      handle: "jidoka-bot",
      auto_merge: false,
      app: { id: 42, name: "jidokaagent[bot]" },
      repositories: [],
    });
    if (url === "/api/v1/setup" && method === "GET") {
      // Snapshot the pre-mutation response when the request starts.
      const snapshot = makeSetup();
      if (holdRoutes.has(url)) {
        return new Promise(resolve => {
          if (!pending.has(url)) pending.set(url, []);
          pending.get(url).push(() => resolve(reply(200, snapshot)));
        });
      }
      return reply(200, snapshot);
    }
    if (url === "/api/v1/projects" && method === "POST") {
      const { repo } = JSON.parse(options.body);
      projects = [...projects, { repo, source: "app", added_by: "alice" }];
      return reply(200, makeSetup());
    }
    if (url.startsWith("/api/v1/projects/") && method === "DELETE") {
      const repo = url.slice("/api/v1/projects/".length).split("/").map(decodeURIComponent).join("/");
      projects = projects.filter(project => project.repo !== repo);
      return reply(200, makeSetup());
    }
    if (url === "/api/v1/tokens" && method === "GET") {
      // Snapshot the pre-mutation token list when the request starts.
      const snapshot = { tokens: tokens.map(token => ({ ...token })) };
      if (holdRoutes.has(url)) {
        return new Promise(resolve => {
          if (!pending.has(url)) pending.set(url, []);
          pending.get(url).push(() => resolve(reply(200, snapshot)));
        });
      }
      return reply(200, snapshot);
    }
    if (url === "/api/v1/tokens" && method === "POST") {
      const { name, role } = JSON.parse(options.body);
      const secret = `mch_abcd${"0".repeat(60)}`;
      const prefix = secret.slice(0, 8);
      tokens = [...tokens, { name, role, prefix, created_at: now }];
      return reply(201, { token: secret, name, role, prefix, tokens: tokens.map(token => ({ ...token })) });
    }
    return reply(404, { error: `no route ${url}` });
  };

  const releaseAll = async url => {
    await eventually(() => assert.ok((pending.get(url) || []).length > 0, `expected pending request for ${url}`));
    const resolvers = pending.get(url).splice(0);
    await act(async () => { for (const done of resolvers) done(); });
  };

  const server = await createServer({ server: { middlewareMode: true, hmr: false }, appType: "custom" });
  let root;
  context.after(async () => {
    globalThis.IS_REACT_ACT_ENVIRONMENT = true;
    await act(async () => root?.unmount());
    await server.close();
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else delete globalThis[name];
    }
  });
  globalThis.IS_REACT_ACT_ENVIRONMENT = false;
  root = (await server.ssrLoadModule("/src/main.jsx")).appRoot;
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;

  const heading = () => document.querySelector("h1")?.textContent;
  const go = async hash => act(async () => {
    window.location.hash = hash;
    window.dispatchEvent(new window.HashChangeEvent("hashchange"));
  });

  // Warm the Tokens cache and App's setup state.
  await eventually(() => assert.equal(heading(), "Tokens"));
  await eventually(() => assert.equal(document.querySelectorAll('table[aria-label="Tokens"] tr[data-token]').length, 1));
  await go("#/settings/github");
  await eventually(() => assert.equal(heading(), "GitHub"));

  // Tokens: return to cached tab with mount-time GET held, create a token before the GET resolves.
  holdRoutes = new Set(["/api/v1/tokens", "/api/v1/setup"]);
  await go("#/settings/tokens");
  assert.equal(heading(), "Tokens");
  assert.equal(document.querySelectorAll('table[aria-label="Tokens"] tr[data-token]').length, 1);
  await eventually(() => assert.equal((pending.get("/api/v1/tokens") || []).length, 1));

  await act(async () => [...document.querySelectorAll("button")].find(button => button.textContent.includes("New token")).click());
  await type("#token-name", "mac-mini");
  await act(async () => document.querySelector('[data-token-form] button[type="submit"]').click());
  await eventually(() => assert.equal(document.querySelectorAll('table[aria-label="Tokens"] tr[data-token]').length, 2));
  assert.match(document.querySelector('[aria-label="Tokens"]').textContent, /mac-mini/);

  // Resolving the stale pre-mutation GET must not clobber component state or resourceCache.
  await releaseAll("/api/v1/tokens");
  await act(async () => new Promise(resolve => setTimeout(resolve, 40)));
  assert.equal(document.querySelectorAll('table[aria-label="Tokens"] tr[data-token]').length, 2);
  assert.match(document.querySelector('[aria-label="Tokens"]').textContent, /mac-mini/);

  await go("#/settings/github");
  await eventually(() => assert.equal(heading(), "GitHub"));
  await go("#/settings/tokens");
  assert.equal(heading(), "Tokens");
  assert.equal(document.querySelectorAll('table[aria-label="Tokens"] tr[data-token]').length, 2, "resourceCache kept the created token");
  assert.match(document.querySelector('[aria-label="Tokens"]').textContent, /mac-mini/);
  await releaseAll("/api/v1/tokens");

  // Projects: mount with cached setup while mount-time GET is held, add a project before the GET resolves.
  await go("#/settings/projects");
  assert.equal(heading(), "Projects");
  assert.equal(document.querySelectorAll("[data-project]").length, 1);
  await eventually(() => assert.equal((pending.get("/api/v1/setup") || []).length, 1));

  await type("#project-repo", "owner/api");
  await act(async () => document.querySelector("form[data-project-add] button").click());
  await eventually(() => assert.equal(document.querySelectorAll("[data-project]").length, 2));
  assert.match(document.querySelector("section[aria-label='Projects']").textContent, /owner\/api/);

  // Resolving the stale mount-time GET must not clobber local or App setup state.
  await releaseAll("/api/v1/setup");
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
  await releaseAll("/api/v1/setup");

  // Projects: trigger a focus refresh() GET, remove a project before it resolves, then resolve the stale refresh().
  await act(async () => window.dispatchEvent(new window.Event("focus")));
  await eventually(() => assert.equal((pending.get("/api/v1/setup") || []).length, 1));

  await act(async () => document.querySelector('[aria-label="Remove owner/api"]').click());
  await confirmIn("Remove owner/api?", "Remove repository");
  await eventually(() => assert.equal(document.querySelectorAll("[data-project]").length, 1));
  assert.doesNotMatch(document.querySelector("section[aria-label='Projects']").textContent, /owner\/api/);

  await releaseAll("/api/v1/setup");
  await act(async () => new Promise(resolve => setTimeout(resolve, 40)));
  assert.equal(document.querySelectorAll("[data-project]").length, 1, "stale focus refresh did not re-add removed project");
  assert.doesNotMatch(document.querySelector("section[aria-label='Projects']").textContent, /owner\/api/);

  // A subsequent focus refresh started after the mutation still applies newer server state.
  holdRoutes = new Set();
  projects = [...projects, { repo: "owner/mobile", source: "app", added_by: "alice" }];
  await act(async () => window.dispatchEvent(new window.Event("focus")));
  await eventually(() => assert.match(document.querySelector("section[aria-label='Projects']").textContent, /owner\/mobile/));
});

test("Settings surfaces gate/trigger presets, inputs/on_merge/runs_on, linear.projects, github_issues, and reload copy", { timeout: 30000 }, async context => {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/settings/overview", pretendToBeVisual: true });
  const previous = new Map();
  for (const name of ["window", "document", "navigator", "localStorage", "Event", "MouseEvent", "HTMLElement", "getComputedStyle", "requestAnimationFrame", "cancelAnimationFrame", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }

  let linearMode = "projects_only";
  let githubIssuesEnabled = true;
  const reply = (status, body) => ({ ok: status < 400, status, json: async () => body });

  globalThis.fetch = async url => {
    if (url === "/api/v1/auth/status") return reply(200, { authenticated: true, methods: [], token_signin_enabled: true });
    if (url === "/api/v1/me") return reply(200, { auth_method: "token", role: "admin", version: "v1.0.0", token_name: "alice" });
    if (url === "/api/v1/repositories") return reply(200, { repositories: ["owner/app"], name: "alice" });
    if (url === "/api/v1/runners") return reply(200, { runners: [], queue: { waiting: 0 } });
    if (url === "/api/v1/setup") return reply(200, {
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
      projects: [{ repo: "owner/app", source: "config" }],
    });
    if (url === "/api/v1/settings/github") return reply(200, {
      handle: "jidoka-bot",
      auto_merge: true,
      github_issues: githubIssuesEnabled
        ? {
            enabled: true,
            label: "jidoka",
            in_progress_label: "in-progress",
            allowed_users: ["alice", "bob"],
            repositories: ["owner/app", "owner/docs"],
            preset: "default",
            poll_seconds: 60,
            max_jobs_per_hour: 10,
            docs: "https://example.com/github-issues.md#set-it-up",
          }
        : {
            enabled: false,
            allowed_users: [],
            repositories: [],
            docs: "https://example.com/github-issues.md#set-it-up",
          },
      repositories: [{ repo: "owner/app", default_branch: "main", protected: true, admin: false, warnings: [] }],
    });
    if (url === "/api/v1/settings/linear") {
      if (linearMode === "projects_only") {
        return reply(200, {
          enabled: true,
          app_user_id: "app-1",
          allowed_users: ["alice-id"],
          preset: "default",
          projects: [{ project: "Jidoka", repo: "owner/app" }],
          teams: [],
          poll_seconds: 60,
          max_jobs_per_hour: 20,
          credential_env: ["LINEAR_CLIENT_ID", "LINEAR_CLIENT_SECRET"],
          renews: true,
          docs: "https://example.com/linear.md#set-it-up",
        });
      }
      return reply(200, {
        enabled: true,
        app_user_id: "app-1",
        allowed_users: ["alice-id"],
        preset: "default",
        projects: [{ project: "Jidoka", repo: "owner/app" }],
        teams: [{ team: "ENG", repo: "owner/eng" }],
        poll_seconds: 60,
        max_jobs_per_hour: 20,
        credential_env: ["LINEAR_CLIENT_ID", "LINEAR_CLIENT_SECRET"],
        renews: true,
        docs: "https://example.com/linear.md#set-it-up",
      });
    }
    if (url === "/api/v1/pipelines") return reply(200, {
      default: "release",
      presets: [
        {
          name: "release",
          description: "Build, pause for approval, and trigger deploy.",
          runs_on: ["macos", "release"],
          timeout_millis: 3600000,
          inputs: {
            version: { description: "Release tag to build" },
            channel: { description: "Target channel", default: "stable" },
            notes: { default: "" },
          },
          on_merge: [
            { pipeline: "notify", vars: { env: "prod", channel: "releases" } },
          ],
          steps: [
            { name: "build", run: "build.sh", agents: [] },
            { name: "approve-prod", gate: { message: "Promote to production?", timeout_millis: 86400000, details: "smoke.md" }, agents: [] },
            { name: "deploy-staging", trigger: { pipeline: "deploy", vars: { region: "us-east", env: "staging" } }, agents: [] },
          ],
        },
      ],
    });
    if (url === "/api/v1/agents") return reply(200, { agents: [] });
    return reply(404, { error: `no route ${url}` });
  };

  const server = await createServer({ server: { middlewareMode: true, hmr: false }, appType: "custom" });
  let root;
  context.after(async () => {
    globalThis.IS_REACT_ACT_ENVIRONMENT = true;
    await act(async () => root?.unmount());
    await server.close();
    dom.window.close();
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else delete globalThis[name];
    }
  });
  globalThis.IS_REACT_ACT_ENVIRONMENT = false;
  root = (await server.ssrLoadModule("/src/main.jsx")).appRoot;
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;

  const heading = () => document.querySelector("h1")?.textContent;
  const go = async hash => act(async () => {
    window.location.hash = hash;
    window.dispatchEvent(new window.HashChangeEvent("hashchange"));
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

  // Settings → Pipelines and agents displays gate, trigger, inputs, on_merge, runs_on, and reload copy.
  await go("#/settings/pipelines");
  await eventually(() => assert.equal(heading(), "Pipelines and agents"));
  await eventually(() => assert.ok(document.querySelector(".preset-card")));
  const card = document.querySelector(".preset-card");

  // Header shows runs_on runner labels.
  assert.match(card.querySelector(".preset-runs-on").textContent, /Runs on.*macos.*release/);

  // Metadata displays inputs (required, default, optional) and on_merge (pipeline + sorted vars).
  const metaText = card.querySelector(".preset-meta").textContent;
  assert.match(metaText, /Inputs/);
  assert.match(metaText, /version.*Required.*Release tag to build/);
  assert.match(metaText, /channel.*default stable.*Target channel/);
  assert.match(metaText, /notes.*optional/);
  assert.match(metaText, /On merge.*notify.*channel=releases.*env=prod/);

  // Pipeline nodes classify gate and trigger accurately (never as Shell).
  const gateNode = card.querySelector('li[data-kind="gate"]');
  assert.ok(gateNode, "gate step has data-kind=gate");
  assert.match(gateNode.textContent, /approve-prod.*Gate · 24h.*Promote to production\?/);
  assert.doesNotMatch(gateNode.textContent, /Shell/);

  const triggerNode = card.querySelector('li[data-kind="trigger"]');
  assert.ok(triggerNode, "trigger step has data-kind=trigger");
  assert.match(triggerNode.textContent, /deploy-staging.*Trigger.*→ deploy/);
  assert.doesNotMatch(triggerNode.textContent, /Shell/);

  // Clicking the gate step opens StepInspector with message, timeout, and details file.
  await act(async () => gateNode.querySelector("button").click());
  const gateInspector = card.querySelector(".step-inspector").textContent;
  assert.match(gateInspector, /approve-prod.*Gate.*Timeout 24h/);
  assert.match(gateInspector, /Gate message.*Promote to production\?/);
  assert.match(gateInspector, /Details file.*smoke\.md/);
  assert.doesNotMatch(gateInspector, /No command or script details available/);

  // Clicking the trigger step opens StepInspector with target pipeline and sorted variables.
  await act(async () => triggerNode.querySelector("button").click());
  const triggerInspector = card.querySelector(".step-inspector").textContent;
  assert.match(triggerInspector, /deploy-staging.*Trigger/);
  assert.match(triggerInspector, /Target pipeline.*deploy/);
  assert.match(triggerInspector, /Variables.*env.*staging.*region.*us-east/);
  assert.doesNotMatch(triggerInspector, /No command or script details available/);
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
