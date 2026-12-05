import assert from "node:assert/strict";
import test from "node:test";
import React, { act } from "react";
import { JSDOM } from "jsdom";
import { testVite } from "./test-vite.js";
import { connectFailure, connectReply, contract, isAutomationsCall, isIdentityCall, isInsightsCall, isJobsCall, isListRunners, isPipelinesCall, isSetupCall, isTeamCall, isTokensCall, runner } from "./test-fixtures.js";

const c = await contract();

function deferred() {
  let resolve;
  let reject;
  const promise = new Promise((res, rej) => { resolve = res; reject = rej; });
  return { promise, resolve, reject };
}

async function eventually(check, attempts = 60) {
  for (let i = 0; i < attempts; i++) {
    try { check(); return; } catch (error) { if (i === attempts - 1) throw error; }
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }
}

const reply = (status, body) => ({ ok: status < 400, status, json: async () => body });

async function setupDOM(context, { url = "http://localhost/#/", fetchImpl }) {
  const dom = new JSDOM('<div id="root"></div>', { url, pretendToBeVisual: true });
  const previous = new Map();
  for (const name of ["window", "document", "navigator", "localStorage", "Event", "CustomEvent", "MouseEvent", "HTMLElement", "MutationObserver", "getComputedStyle", "requestAnimationFrame", "cancelAnimationFrame", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }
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
  return {
    dom,
    server,
    async render(element) {
      globalThis.IS_REACT_ACT_ENVIRONMENT = true;
      const { createRoot } = await import("react-dom/client");
      root = createRoot(document.getElementById("root"));
      await act(async () => { root.render(element); });
      return root;
    },
    async mountApp() {
      globalThis.IS_REACT_ACT_ENVIRONMENT = false;
      root = (await server.ssrLoadModule("/src/main.tsx")).appRoot;
      globalThis.IS_REACT_ACT_ENVIRONMENT = true;
      return root;
    },
  };
}

function setValue(element, value) {
  const proto = Object.getPrototypeOf(element);
  const setter = Object.getOwnPropertyDescriptor(proto, "value").set;
  setter.call(element, value);
  element.dispatchEvent(new window.Event("input", { bubbles: true }));
}

test("NewJobPage disables all sibling inputs with spinner while starting, and retries failed page load", { timeout: 30000 }, async context => {
  let pipelineCalls = 0;
  const runDeferred = deferred();
  const env = await setupDOM(context, {
    url: "http://localhost/#/new",
    fetchImpl: async (url, options = {}) => {
      if (isPipelinesCall(url, "ListPipelines")) {
        pipelineCalls += 1;
        if (pipelineCalls === 1) return connectFailure("internal", "pipelines temporarily unavailable");
        return connectReply({ defaultPipeline: "ship", pipelines: [{ name: "ship", description: "Ship it", steps: [{ name: "code" }] }] });
      }
      if (isSetupCall(url, "ListRepositories")) return connectReply({ repositories: ["owner/repo"] });
      if (isListRunners(url)) return connectReply({ runners: [] });
      if (isJobsCall(url, "CreateJob") && options.method === "POST") return runDeferred.promise;
      return reply(404, { error: `unexpected ${url}` });
    },
  });

  const { NewJobPage } = await env.server.ssrLoadModule("/src/new-job/new-job-page.tsx");
  await env.render(React.createElement(NewJobPage, { onSignedOut: () => {} }));

  // Initial fetch failure renders an ErrorBanner with a Retry button.
  await eventually(() => {
    const banner = document.querySelector('[data-slot="error-banner"][role="alert"]');
    assert.ok(banner, "expected an error banner");
    assert.match(banner.textContent, /pipelines temporarily unavailable/);
    assert.ok(banner.querySelector("button"), "expected Retry button in error banner");
  });

  // Clicking Retry reloads options and displays the form.
  await act(async () => document.querySelector('[data-slot="error-banner"] button').click());
  await eventually(() => assert.ok(document.querySelector("#new-job-prompt")));
  assert.equal(document.querySelector('[data-slot="error-banner"]'), null);

  await act(async () => setValue(document.querySelector("#new-job-prompt"), "Fix the tests"));
  const submitBtn = document.querySelector('form[data-new-job] button[type="submit"]');
  await act(async () => { submitBtn.click(); });

  assert.equal(document.querySelector("#new-job-repo").disabled, true, "repo select disabled while starting");
  assert.equal(document.querySelector("#new-job-pipeline").disabled, true, "pipeline select disabled while starting");
  assert.equal(document.querySelector("#new-job-harness").disabled, true, "harness select disabled while starting");
  assert.equal(document.querySelector("#new-job-model").disabled, true, "model input disabled while starting");
  assert.equal(document.querySelector("#new-job-prompt").disabled, true, "prompt textarea disabled while starting");
  assert.equal(submitBtn.disabled, true);
  assert.match(submitBtn.textContent, /Starting/);
  assert.ok(submitBtn.querySelector(".lucide-loader-circle"), "expected the running LoaderCircle on submit button");

  // Rejecting submission re-enables controls and keeps the form usable.
  await act(async () => runDeferred.resolve(connectFailure("internal", "runner queue full")));
  await eventually(() => assert.equal(document.querySelector("#new-job-prompt").disabled, false));
  assert.equal(document.querySelector("#new-job-repo").disabled, false);
  assert.equal(document.querySelector("#new-job-pipeline").disabled, false);
  assert.match(document.querySelector('[role="alert"]')?.textContent || "", /runner queue full/);
});

test("ProjectsPage disables sibling inputs with spinners during add/remove and retries failed load", { timeout: 30000 }, async context => {
  let setupCalls = 0;
  const addDeferred = deferred();
  const removeDeferred = deferred();
  const answer = (schema, init) => c.reply(schema, c.create(schema, init));
  const setupOf = projects => c.setupPage({ ready: true, projects: projects.map(repository => ({ repository, source: c.ProjectSource.APP, addedBy: "alice" })) });
  const setupData = setupOf(["owner/app"]);
  const env = await setupDOM(context, {
    url: "http://localhost/#/settings/projects",
    fetchImpl: async url => {
      if (isSetupCall(url, "GetSetup")) {
        setupCalls += 1;
        if (setupCalls === 1) return connectFailure("internal", "setup unavailable");
        return answer(c.GetSetupResponseSchema, { setup: setupData });
      }
      if (isSetupCall(url, "AddProject")) return addDeferred.promise;
      if (isSetupCall(url, "RemoveProject")) return removeDeferred.promise;
      return connectFailure("not_found", `unexpected ${url}`);
    },
  });

  const { ProjectsPage } = await env.server.ssrLoadModule("/src/settings/projects.tsx");
  await env.render(React.createElement(ProjectsPage, { onSignedOut: () => {} }));

  // Failed cold load shows a retryable error banner.
  const banner = () => document.querySelector('[data-slot="error-banner"][role="alert"]');
  await eventually(() => {
    assert.ok(banner(), "expected an error banner on Projects load failure");
    assert.match(banner().textContent, /Setup unavailable\./);
  });
  await act(async () => banner().querySelector("button").click());
  await eventually(() => assert.ok(document.querySelector("#project-repo")));

  // Adding a project disables input + row buttons and shows spinner + Adding.
  await act(async () => setValue(document.querySelector("#project-repo"), "owner/new"));
  const addBtn = document.querySelector('form[data-project-add] button[type="submit"]');
  await act(async () => { addBtn.click(); });
  assert.equal(document.querySelector("#project-repo").disabled, true, "repo input disabled while adding");
  assert.equal(document.querySelector('[aria-label="Remove owner/app"]').disabled, true);
  assert.match(addBtn.textContent, /Adding/);
  assert.equal(addBtn.getAttribute("aria-busy"), "true");
  assert.ok(addBtn.querySelector("svg.lucide-loader-circle"), "expected spinner on Add button");

  await act(async () => addDeferred.resolve(answer(c.AddProjectResponseSchema, { setup: setupOf(["owner/app", "owner/new"]) })));
  await eventually(() => assert.equal(document.querySelector("#project-repo").disabled, false));
  assert.equal(document.querySelector("#project-repo").value, "", "the field empties once the repository is added");

  // Remove asks in place first; Escape backs out and gives focus back to Remove.
  await act(async () => document.querySelector('[aria-label="Remove owner/app"]').click());
  const confirm = () => document.querySelector('[role="group"][aria-label="Remove owner/app?"]');
  assert.ok(confirm(), "remove asks before it removes");
  assert.equal(document.activeElement.textContent, "Keep", "focus moves into the question");
  await act(async () => document.activeElement.dispatchEvent(new window.KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
  assert.equal(confirm(), null);
  assert.equal(document.activeElement, document.querySelector('[aria-label="Remove owner/app"]'), "focus returns to Remove");

  // Confirming disables input + sibling buttons and shows spinner + Removing on the active row.
  await act(async () => document.querySelector('[aria-label="Remove owner/app"]').click());
  const removeBtn = [...confirm().querySelectorAll("button")].find(button => button.textContent === "Remove repository");
  await act(async () => { removeBtn.click(); });
  assert.equal(document.querySelector("#project-repo").disabled, true, "repo input disabled while removing");
  assert.equal(document.querySelector('[aria-label="Remove owner/new"]').disabled, true);
  assert.match(removeBtn.textContent, /Removing/);
  assert.equal(removeBtn.getAttribute("aria-busy"), "true");
  assert.ok(removeBtn.querySelector("svg.lucide-loader-circle"), "expected spinner on the remove button");

  await act(async () => removeDeferred.resolve(answer(c.RemoveProjectResponseSchema, { setup: setupOf(["owner/new"]) })));
  await eventually(() => assert.equal(document.querySelector('[data-project="owner/app"]'), null));
});

test("RunnersPage keeps remove confirmation visible on error, shows spinner while removing, and retries page errors", { timeout: 30000 }, async context => {
  const deleteDeferred = deferred();
  let retried = 0;
  const env = await setupDOM(context, {
    url: "http://localhost/#/runners",
    fetchImpl: async (url, options = {}) => {
      if (url.startsWith("/api/jidoka.v1.RunnerService/RemoveRunner") && options.method === "POST") return deleteDeferred.promise;
      return reply(404, { error: `unexpected ${url}` });
    },
  });

  const { RunnersPage } = await env.server.ssrLoadModule("/src/runners/runners-page.tsx");
  await env.render(React.createElement(RunnersPage, {
    runners: [runner({ name: "old-box", kind: "local", lastContact: "2026-01-01T00:00:00Z" })],
    queue: { waiting: 0 },
    loaded: true,
    error: "runner poll failed",
    role: c.UserRole.ADMIN,
    onChange: async () => { retried += 1; },
    onSignedOut: () => {},
  }));

  // Page error renders in the error banner with a Retry button.
  const banner = document.querySelector('[data-page="runners"] [data-slot="error-banner"][role="alert"]');
  assert.ok(banner, "expected an error banner on RunnersPage");
  assert.match(banner.textContent, /runner poll failed/);
  await act(async () => banner.querySelector("button").click());
  assert.equal(retried, 1);

  // Confirming runner removal disables Keep & Remove and shows spinner + Removing.
  await act(async () => document.querySelector('[aria-label="Remove old-box"]').click());
  const confirmGroup = document.querySelector('[aria-label="Remove old-box?"]');
  const keepBtn = [...confirmGroup.querySelectorAll("button")].find(btn => btn.textContent === "Keep");
  const removeBtn = [...confirmGroup.querySelectorAll("button")].find(btn => btn.textContent === "Remove");
  await act(async () => { removeBtn.click(); });

  assert.equal(keepBtn.disabled, true);
  assert.equal(removeBtn.disabled, true);
  assert.match(removeBtn.textContent, /Removing/);
  assert.ok(removeBtn.querySelector("svg[class*=animate-spin-running]"), "expected spinner on Remove runner confirm button");

  // On failure, confirmation state stays visible alongside the error.
  await act(async () => deleteDeferred.resolve(connectFailure("failed_precondition", "runner has active lease")));
  await eventually(() => assert.equal(removeBtn.disabled, false));
  assert.ok(document.querySelector('[aria-label="Remove old-box?"]'), "confirm controls must stay visible after remove error");
  assert.match(document.querySelector('[data-runner-actions] [role="alert"]').textContent, /runner has active lease/);
});

test("TokensPage disables sibling inputs and shows spinners during create, regenerate, and revoke", { timeout: 30000 }, async context => {
  const createDeferred = deferred();
  const regenDeferred = deferred();
  const revokeDeferred = deferred();
  const answer = (schema, init) => c.reply(schema, c.create(schema, init));
  const baseToken = c.apiToken({ name: "bot", role: c.TokenRole.OPERATOR, prefix: "mch_abc", createdAt: "2026-11-20T00:00:00Z" });
  let tokens = [baseToken];
  const env = await setupDOM(context, {
    url: "http://localhost/#/settings/tokens",
    fetchImpl: async url => {
      if (isTokensCall(url, "ListTokens")) return answer(c.ListTokensResponseSchema, { tokens });
      if (isTokensCall(url, "CreateToken")) return createDeferred.promise;
      if (isTokensCall(url, "RegenerateToken")) return regenDeferred.promise;
      if (isTokensCall(url, "RevokeToken")) return revokeDeferred.promise;
      return connectFailure("not_found", `unexpected ${url}`);
    },
  });

  const { TokensPage } = await env.server.ssrLoadModule("/src/settings/tokens/tokens-page.tsx");
  const { clearSettingsCache } = await env.server.ssrLoadModule("/src/settings/use-resource.ts");
  clearSettingsCache();
  await env.render(React.createElement(TokensPage, { onSignedOut: () => {} }));
  await eventually(() => assert.equal(document.querySelectorAll("tr[data-token]").length, 1));

  // Create form disables #token-name, #token-role, Cancel and every row's actions, and shows Creating + spinner.
  await act(async () => [...document.querySelectorAll("button")].find(btn => btn.textContent.includes("New token")).click());
  await act(async () => setValue(document.querySelector("#token-name"), "ci-bot"));
  const createBtn = document.querySelector('[data-token-form] button[type="submit"]');
  await act(async () => { createBtn.click(); });
  assert.equal(document.querySelector("#token-name").disabled, true, "token name input disabled while creating");
  assert.equal(document.querySelector("#token-role").disabled, true, "token role select disabled while creating");
  assert.equal([...document.querySelectorAll("[data-token-form] button")].find(btn => btn.textContent === "Cancel").disabled, true);
  assert.equal(document.querySelector('[aria-label="Regenerate bot"]').disabled, true, "row actions wait while a token is made");
  assert.match(createBtn.textContent, /Creating/);
  assert.equal(createBtn.getAttribute("aria-busy"), "true");
  assert.ok(createBtn.querySelector(".lucide-loader-circle"), "expected spinner on Create token button");

  const nextToken = c.apiToken({ name: "ci-bot", role: c.TokenRole.OPERATOR, prefix: "mch_def", createdAt: "2026-11-28T00:00:00Z" });
  tokens = [baseToken, nextToken];
  await act(async () => createDeferred.resolve(answer(c.CreateTokenResponseSchema, { secret: "mch_def_secret", token: nextToken, tokens })));
  await eventually(() => assert.equal(document.querySelectorAll("tr[data-token]").length, 2));

  // Regenerate confirmation shows Regenerating + spinner and disables Cancel.
  await act(async () => document.querySelector('[aria-label="Regenerate bot"]').click());
  const regenGroup = document.querySelector('[aria-label="Regenerate bot?"]');
  const regenConfirmBtn = [...regenGroup.querySelectorAll("button")].find(btn => btn.textContent === "Regenerate token");
  const regenCancelBtn = [...regenGroup.querySelectorAll("button")].find(btn => btn.textContent === "Keep");
  await act(async () => { regenConfirmBtn.click(); });
  assert.equal(regenCancelBtn.disabled, true);
  assert.match(regenConfirmBtn.textContent, /Regenerating/);
  assert.ok(regenConfirmBtn.querySelector(".lucide-loader-circle"), "expected spinner on Regenerate confirm button");
  await act(async () => regenDeferred.resolve(answer(c.RegenerateTokenResponseSchema, { secret: "mch_abc2_secret", token: baseToken, tokens })));
  await eventually(() => assert.equal(document.querySelector('[aria-label="Regenerate bot?"]'), null));

  // Revoke confirmation shows Revoking + spinner and disables Keep.
  await act(async () => document.querySelector('[aria-label="Revoke bot"]').click());
  const revokeGroup = document.querySelector('[aria-label="Revoke bot?"]');
  const revokeConfirmBtn = [...revokeGroup.querySelectorAll("button")].find(btn => btn.textContent === "Revoke token");
  const revokeKeepBtn = [...revokeGroup.querySelectorAll("button")].find(btn => btn.textContent === "Keep");
  await act(async () => { revokeConfirmBtn.click(); });
  assert.equal(revokeKeepBtn.disabled, true);
  assert.match(revokeConfirmBtn.textContent, /Revoking/);
  assert.ok(revokeConfirmBtn.querySelector(".lucide-loader-circle"), "expected spinner on Revoke confirm button");
  tokens = [nextToken];
  await act(async () => revokeDeferred.resolve(answer(c.RevokeTokenResponseSchema, { tokens })));
  await eventually(() => assert.equal(document.querySelectorAll("tr[data-token]").length, 1));
});

test("TeamPage locks sibling controls while a change runs, scopes the spinner to it, and shows the one-time link with a clipboard fallback", { timeout: 30000 }, async context => {
  const createInviteDeferred = deferred();
  const disableMemberDeferred = deferred();
  const revokeInviteDeferred = deferred();
  const answer = (schema, init) => c.reply(schema, c.create(schema, init));
  const members = [
    c.teamMember({ id: "usr_1", role: c.UserRole.ADMIN, githubLogin: "boss", name: "Boss", email: "boss@team.example", lastSeenAt: "2026-11-26T12:00:00Z" }),
    c.teamMember({ id: "usr_2", role: c.UserRole.MEMBER, githubLogin: "dev", name: "Dev", email: "dev@team.example", lastSeenAt: "2026-11-26T11:00:00Z" }),
    c.teamMember({ id: "usr_3", role: c.UserRole.VIEWER, githubLogin: "ops", name: "Ops", email: "ops@team.example", lastSeenAt: "2026-11-26T10:00:00Z" }),
  ];
  let invites = [];
  let teamLoadCalls = 0;

  const env = await setupDOM(context, {
    url: "http://localhost/#/settings/team",
    fetchImpl: async url => {
      if (isTeamCall(url, "ListMembers")) {
        teamLoadCalls += 1;
        if (teamLoadCalls === 1) return connectFailure("internal", "team db offline");
        return answer(c.ListMembersResponseSchema, { members });
      }
      if (isTeamCall(url, "ListInvites")) return answer(c.ListInvitesResponseSchema, { invites });
      if (isTeamCall(url, "CreateInvite")) return createInviteDeferred.promise;
      if (isTeamCall(url, "UpdateMember")) return disableMemberDeferred.promise;
      if (isTeamCall(url, "RevokeInvite")) return revokeInviteDeferred.promise;
      return connectFailure("not_found", `unexpected ${url}`);
    },
  });

  // Remove navigator.clipboard to verify execCommand fallback.
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: undefined });
  let execCopied = 0;
  document.execCommand = command => {
    if (command === "copy") { execCopied += 1; return true; }
    return false;
  };

  const { TeamPage } = await env.server.ssrLoadModule("/src/settings/team/team-page.tsx");
  await env.render(React.createElement(TeamPage, { onSignedOut: () => {} }));

  // A failed load is an ErrorBanner with Retry.
  await eventually(() => {
    const banner = document.querySelector('[data-slot="error-banner"][role="alert"]');
    assert.ok(banner, "expected an error banner on Team load failure");
    assert.match(banner.textContent, /team db offline/);
  });
  await act(async () => document.querySelector('[data-slot="error-banner"] button').click());
  await eventually(() => assert.ok(document.querySelector('tr[data-member="dev"]')));
  assert.equal(document.querySelector('[data-slot="error-banner"]'), null);

  // Members are a Table, and every select is the Select primitive.
  assert.ok(document.querySelector('[data-slot="table"] table[aria-label="Members"]'));
  assert.equal(document.querySelectorAll('[data-slot="select"] select').length, 5, "invite selects and member role selects use <Select>");

  // Creating an invite locks the form and shows a spinner and Creating.
  await act(async () => setValue(document.querySelector("#invite-target-value"), "newdev"));
  const inviteBtn = document.querySelector('[data-invite-form] button[type="submit"]');
  await act(async () => { inviteBtn.click(); });
  assert.equal(document.querySelector("#invite-target-type").disabled, true);
  assert.equal(document.querySelector("#invite-target-value").disabled, true);
  assert.equal(document.querySelector("#invite-role").disabled, true);
  assert.match(inviteBtn.textContent, /Creating/);
  assert.equal(inviteBtn.getAttribute("aria-busy"), "true");

  const createdInvite = c.teamInvite({ id: "inv_1", role: c.UserRole.MEMBER, githubLogin: "newdev", expiresAt: "2026-12-03T00:00:00Z" });
  const secondInvite = c.teamInvite({ id: "inv_2", role: c.UserRole.VIEWER, email: "second@team.example", expiresAt: "2026-12-04T00:00:00Z" });
  invites = [createdInvite, secondInvite];
  await act(async () => createInviteDeferred.resolve(answer(c.CreateInviteResponseSchema, { invite: createdInvite, inviteUrl: "https://jidoka.example/#/invite#tok_1" })));
  await eventually(() => assert.ok(document.querySelector('tr[data-invite="inv_1"]')));
  assert.ok(document.querySelector('[data-slot="table"] table[aria-label="Pending invites"]'));
  assert.equal(document.querySelector("#invite-target-value").value, "", "the form clears once the invite is made");

  // The one-time link is in a read-only field, copied by the clipboard fallback.
  const link = document.querySelector("[data-invite-link]");
  assert.match(link.querySelector("h3").textContent, /Invite link for @newdev/);
  assert.equal(link.querySelector('input[aria-label="Invite link"]').value, "https://jidoka.example/#/invite#tok_1");
  assert.equal(link.querySelector('input[aria-label="Invite link"]').readOnly, true);
  await act(async () => link.querySelector('button[aria-label="Copy invite link"]').click());
  assert.equal(execCopied, 1, "clipboard fallback should use document.execCommand('copy')");
  assert.equal(link.querySelector('[data-slot="copy-status"]').textContent, "Copied");

  // When both the Clipboard API and execCommand fail, it says so instead of claiming Copied.
  document.execCommand = () => false;
  await eventually(() => assert.ok(link.querySelector('button[aria-label="Copy invite link"]')), 120);
  await act(async () => link.querySelector('button[aria-label="Copy invite link"]').click());
  assert.equal(link.querySelector('[data-slot="copy-status"]').textContent, "Couldn’t copy");

  // Disabling a member asks first, then locks every other control while only its own button spins.
  const devRow = document.querySelector('tr[data-member="dev"]');
  const opsRow = document.querySelector('tr[data-member="ops"]');
  const invRow = document.querySelector('tr[data-invite="inv_1"]');
  const invRow2 = document.querySelector('tr[data-invite="inv_2"]');
  await act(async () => devRow.querySelector('button[aria-label="Disable dev"]').click());
  const confirmRow = devRow.nextElementSibling;
  assert.ok(confirmRow.matches("[data-confirm-row]"));
  assert.match(confirmRow.textContent, /Dev can no longer sign in/);
  const disableBtn = [...confirmRow.querySelectorAll("button")].find(button => button.textContent === "Disable member");
  await act(async () => { disableBtn.click(); });
  assert.equal(devRow.querySelector("select").disabled, true);
  assert.match(disableBtn.textContent, /Disabling/);
  assert.equal(disableBtn.getAttribute("aria-busy"), "true");
  assert.equal(opsRow.querySelector("select").disabled, true, "sibling member role select disabled during row action");
  assert.equal(opsRow.querySelector("button").disabled, true, "sibling member action button disabled during row action");
  assert.equal(opsRow.querySelector("[aria-busy]"), null, "sibling member row must not show spinner");
  for (const btn of invRow.querySelectorAll("button")) assert.equal(btn.disabled, true, "invite row controls disabled during member row action");
  assert.equal(invRow.querySelector("[aria-busy]"), null, "invite row must not show spinner during member action");
  await act(async () => disableMemberDeferred.resolve(answer(c.UpdateMemberResponseSchema, { member: members[1] })));
  await eventually(() => assert.equal(devRow.querySelector("select").disabled, false));
  assert.equal(document.querySelector("[data-confirm-row]"), null, "the question closes once answered");
  assert.equal(opsRow.querySelector("select").disabled, false);
  assert.equal(opsRow.querySelector("button").disabled, false);

  // Revoking an invite asks first, then locks the rest while only its confirm button spins.
  await act(async () => invRow.querySelector('button[aria-label="Revoke the invite for @newdev"]').click());
  const revokeBtn = [...invRow.nextElementSibling.querySelectorAll("button")].find(button => button.textContent === "Revoke invite");
  await act(async () => { revokeBtn.click(); });
  assert.match(revokeBtn.textContent, /Revoking/);
  assert.equal(revokeBtn.getAttribute("aria-busy"), "true");
  for (const btn of invRow.querySelectorAll("button")) assert.equal(btn.disabled, true);
  for (const btn of invRow2.querySelectorAll("button")) assert.equal(btn.disabled, true, "sibling invite row controls disabled during invite revoke");
  assert.equal(invRow2.querySelector("[aria-busy]"), null, "sibling invite row must not show spinner");
  assert.equal(opsRow.querySelector("select").disabled, true, "member role select disabled during invite revoke");
  invites = [secondInvite];
  await act(async () => revokeInviteDeferred.resolve(answer(c.RevokeInviteResponseSchema, {})));
  await eventually(() => assert.equal(document.querySelector('tr[data-invite="inv_1"]'), null));
  assert.equal(opsRow.querySelector("select").disabled, false);
  for (const btn of document.querySelector('tr[data-invite="inv_2"]').querySelectorAll("button")) assert.equal(btn.disabled, false);
});

test("Sign Out button disables and shows spinner while signing out", { timeout: 30000 }, async context => {
  const signOutDeferred = deferred();
  const env = await setupDOM(context, {
    url: "http://localhost/#/runners",
    fetchImpl: async (url, options = {}) => {
      if (isIdentityCall(url, "GetAuthStatus")) return c.reply(c.GetAuthStatusResponseSchema, c.authStatus());
      if (isIdentityCall(url, "GetMe")) return c.reply(c.GetMeResponseSchema, c.me());
      if (isSetupCall(url, "GetSetup")) return c.reply(c.GetSetupResponseSchema, c.getSetup());
      if (isListRunners(url)) return connectReply({ runners: [], queue: { waiting: 0 } });
      if (isIdentityCall(url, "SignOut")) return signOutDeferred.promise;
      return reply(404, { error: `unexpected ${url}` });
    },
  });

  await env.mountApp();
  const signOutButton = () => [...document.querySelectorAll("button")].find(button => /^Sign(ing)? out$/.test(button.textContent));
  await eventually(() => assert.ok(signOutButton()));

  const signOutBtn = signOutButton();
  await act(async () => { signOutBtn.click(); });
  assert.equal(signOutBtn.disabled, true, "Sign out button disabled while request is in flight");
  assert.equal(signOutBtn.getAttribute("aria-busy"), "true");
  assert.match(signOutBtn.textContent, /Signing out/);
  assert.ok(signOutBtn.querySelector(".animate-spin-running, [class*=animate-spin-running]"), "expected spinner on Sign out button");
  const iconOnly = document.querySelector('button[aria-label="Signing out"]');
  assert.equal(iconOnly?.disabled, true, "the phone's icon button says it is signing out too");

  await act(async () => signOutDeferred.resolve(connectReply({})));
  await eventually(() => assert.ok(document.querySelector("[data-sign-in]")));
});

test("Page-level fetch errors render styled retryable error banners on Jobs, Dashboard, Automations, and Job pages", { timeout: 30000 }, async context => {
  let jobsCalls = 0;
  let statsCalls = 0;
  let autoCalls = 0;
  let jobCalls = 0;

  const env = await setupDOM(context, {
    url: "http://localhost/#/jobs",
    fetchImpl: async url => {
      if (isJobsCall(url, "ListJobs")) {
        jobsCalls += 1;
        if (jobsCalls === 1) return connectFailure("internal", "jobs fetch failed");
        return c.reply(c.ListJobsResponseSchema, c.listJobs({ doneTotal: 0 }));
      }
      if (isInsightsCall(url, "GetStats")) {
        statsCalls += 1;
        if (statsCalls === 1) return connectFailure("internal", "stats fetch failed");
        return c.reply(c.GetStatsResponseSchema, c.stats());
      }
      if (isAutomationsCall(url, "ListAutomations")) {
        autoCalls += 1;
        if (autoCalls === 1) return connectFailure("internal", "automations fetch failed");
        return connectReply({});
      }
      if (isJobsCall(url, "GetJob")) {
        jobCalls += 1;
        if (jobCalls === 1) return connectFailure("internal", "job fetch failed");
        return c.reply(c.GetJobResponseSchema, c.getJob({ job: c.job({ id: "t_42", title: "Demo", repository: "o/r", pipeline: "ship", state: c.JobState.DONE, createdBy: "alice", createdAt: "2026-11-28T00:00:00Z" }) }));
      }
      return reply(404, { error: `unexpected ${url}` });
    },
  });

  // JobsPage
  const { JobsPage } = await env.server.ssrLoadModule("/src/jobs/jobs-page.tsx");
  let root = await env.render(React.createElement(JobsPage, { runners: [], onSignedOut: () => {} }));
  await eventually(() => assert.match(document.querySelector('[data-page="jobs"] [data-slot="error-banner"][role="alert"]')?.textContent || "", /jobs fetch failed/));
  await act(async () => document.querySelector('[data-slot="error-banner"] button').click());
  await eventually(() => assert.equal(document.querySelector('[data-slot="error-banner"]'), null));
  await act(async () => root.unmount());

  // DashboardPage
  const { DashboardPage } = await env.server.ssrLoadModule("/src/dashboard/dashboard-page.tsx");
  root = await env.render(React.createElement(DashboardPage, { onSignedOut: () => {} }));
  await eventually(() => assert.match(document.querySelector('[data-slot=error-banner][role="alert"]')?.textContent || "", /stats fetch failed/));
  await act(async () => document.querySelector("[data-slot=error-banner] button").click());
  await eventually(() => assert.equal(document.querySelector("[data-slot=error-banner]"), null));
  await act(async () => root.unmount());

  // AutomationsPage
  const { AutomationsPage } = await env.server.ssrLoadModule("/src/automations/automations-page.tsx");
  root = await env.render(React.createElement(AutomationsPage, { runners: [], onSignedOut: () => {} }));
  await eventually(() => assert.match(document.querySelector('[data-page="automations"] [data-slot="error-banner"][role="alert"]')?.textContent || "", /automations fetch failed/));
  await act(async () => document.querySelector("[data-slot=\"error-banner\"] button").click());
  await eventually(() => assert.equal(document.querySelector("[data-slot=\"error-banner\"]"), null));
  await act(async () => root.unmount());

  // JobPage
  const { JobPage } = await env.server.ssrLoadModule("/src/job/page.tsx");
  root = await env.render(React.createElement(JobPage, { jobID: "t_42", onSignedOut: () => {} }));
  await eventually(() => assert.match(document.querySelector('[data-job-page] [data-slot="error-banner"][role="alert"]')?.textContent || "", /job fetch failed/));
  await act(async () => document.querySelector('[data-slot="error-banner"] button').click());
  await eventually(() => assert.equal(document.querySelector('[data-slot="error-banner"]'), null));
  await act(async () => root.unmount());

  // Settings (GitHubPage via useResource)
  let githubCalls = 0;
  const origFetch = globalThis.fetch;
  globalThis.fetch = async (url, options) => {
    if (isSetupCall(url, "GetGitHubSettings")) {
      githubCalls += 1;
      if (githubCalls === 1) return connectFailure("internal", "github unavailable");
      return c.reply(c.GetGitHubSettingsResponseSchema, c.githubSettings({ handle: "bot" }));
    }
    return origFetch(url, options);
  };
  const { GitHubPage } = await env.server.ssrLoadModule("/src/settings/github/github-page.tsx");
  const { clearSettingsCache } = await env.server.ssrLoadModule("/src/settings/use-resource.ts");
  clearSettingsCache();
  root = await env.render(React.createElement(GitHubPage, { onSignedOut: () => {} }));
  await eventually(() => assert.match(document.querySelector('[data-slot="error-banner"][role="alert"]')?.textContent || "", /Github unavailable\./));
  await act(async () => document.querySelector('[data-slot="error-banner"] button').click());
  await eventually(() => assert.equal(document.querySelector('[data-slot="error-banner"]'), null));
  assert.match(document.querySelector("[data-github-connection]").textContent, /bot/, "the retry loads the page");
});

test("AccountPage retries failed session loads and locks sibling sign-out buttons with spinner", { timeout: 30000 }, async context => {
  let sessionCalls = 0;
  const revokeDeferred = deferred();
  const sessions = [
    c.browserSession({ id: "ses_1", userAgent: "Chrome", ipAddress: "127.0.0.1", createdAt: "2026-11-26T12:00:00Z", lastSeenAt: "2026-11-26T12:00:00Z", current: true }),
    c.browserSession({ id: "ses_2", userAgent: "Safari", ipAddress: "10.0.0.2", createdAt: "2026-11-25T12:00:00Z", lastSeenAt: "2026-11-25T12:00:00Z" }),
  ];
  const env = await setupDOM(context, {
    url: "http://localhost/#/settings/account",
    fetchImpl: async url => {
      if (isIdentityCall(url, "ListMySessions")) {
        sessionCalls += 1;
        if (sessionCalls === 1) return connectFailure("internal", "sessions unavailable");
        return c.reply(c.ListMySessionsResponseSchema, c.create(c.ListMySessionsResponseSchema, { sessions }));
      }
      if (isIdentityCall(url, "RevokeMySession")) return revokeDeferred.promise;
      return connectFailure("not_found", `unexpected ${url}`);
    },
  });

  const { AccountPage } = await env.server.ssrLoadModule("/src/settings/account/account-page.tsx");
  await env.render(React.createElement(AccountPage, {
    me: c.create(c.GetMeResponseSchema, { role: c.UserRole.ADMIN, identity: { case: "user", value: { githubLogin: "boss", name: "Boss" } } }),
    onSignedOut: () => {},
  }));

  await eventually(() => assert.match(document.querySelector('[data-slot="error-banner"][role="alert"]')?.textContent || "", /sessions unavailable/));
  await act(async () => document.querySelector('[data-slot="error-banner"] button').click());
  await eventually(() => assert.equal(document.querySelectorAll("tr[data-session]").length, 2));

  const buttons = [...document.querySelectorAll("tr[data-session] button")];
  await act(async () => { buttons[1].click(); });
  assert.equal(buttons[0].disabled, true, "sibling sign-out button disabled while signing out");
  assert.equal(buttons[1].disabled, true);
  assert.match(buttons[1].textContent, /Signing out/);
  assert.equal(buttons[1].getAttribute("aria-busy"), "true");

  await act(async () => revokeDeferred.resolve(c.reply(c.RevokeMySessionResponseSchema, c.create(c.RevokeMySessionResponseSchema, {}))));
  await eventually(() => assert.equal(buttons[0].disabled, false));
});

test("useResource clears retrying state when setData or clearSettingsCache runs during an in-flight retry", { timeout: 30000 }, async context => {
  const answer = (schema, init) => c.reply(schema, c.create(schema, init));
  const baseToken = c.apiToken({ name: "bot", role: c.TokenRole.OPERATOR, prefix: "mch_abc", createdAt: "2026-11-20T00:00:00Z" });
  const retryDeferred1 = deferred();
  const retryDeferred2 = deferred();
  let tokenGetCalls = 0;

  const env = await setupDOM(context, {
    url: "http://localhost/#/settings/tokens",
    fetchImpl: async url => {
      if (isTokensCall(url, "ListTokens")) {
        tokenGetCalls += 1;
        if (tokenGetCalls === 1) return answer(c.ListTokensResponseSchema, { tokens: [baseToken] });
        if (tokenGetCalls === 2) return connectFailure("internal", "tokens refresh failed");
        if (tokenGetCalls === 3) return retryDeferred1.promise;
        if (tokenGetCalls === 4) return retryDeferred2.promise;
        return answer(c.ListTokensResponseSchema, { tokens: [baseToken] });
      }
      if (isTokensCall(url, "RegenerateToken")) {
        return answer(c.RegenerateTokenResponseSchema, { secret: "mch_new_secret", token: baseToken, tokens: [baseToken] });
      }
      return connectFailure("not_found", `unexpected ${url}`);
    },
  });

  const { TokensPage } = await env.server.ssrLoadModule("/src/settings/tokens/tokens-page.tsx");
  const { clearSettingsCache } = await env.server.ssrLoadModule("/src/settings/use-resource.ts");
  clearSettingsCache();

  // First mount populates resourceCache.
  let root = await env.render(React.createElement(TokensPage, { onSignedOut: () => {} }));
  await eventually(() => assert.equal(document.querySelectorAll("tr[data-token]").length, 1));
  await act(async () => root.unmount());

  // Second mount renders cached tokens while background revalidation fails, showing retryable ErrorBanner.
  root = await env.render(React.createElement(TokensPage, { onSignedOut: () => {} }));
  await eventually(() => assert.match(document.querySelector('[data-slot="error-banner"][role="alert"]')?.textContent || "", /Tokens refresh failed\./));

  // Start manual retry, then run a mutation (setData) before the retry resolves.
  const retryBtn = document.querySelector('[data-slot="error-banner"] button');
  await act(async () => { retryBtn.click(); });
  assert.equal(retryBtn.disabled, true);
  assert.match(retryBtn.textContent, /Retrying/);

  await act(async () => document.querySelector('[aria-label="Regenerate bot"]').click());
  const regenGroup = document.querySelector('[aria-label="Regenerate bot?"]');
  const confirmBtn = [...regenGroup.querySelectorAll("button")].find(btn => btn.textContent === "Regenerate token");
  await act(async () => { confirmBtn.click(); });
  await eventually(() => assert.ok(document.querySelector("[data-token-secret]")));

  // Resolving the superseded retry must clear retrying so the Retry button is not stuck disabled.
  await act(async () => retryDeferred1.resolve(answer(c.ListTokensResponseSchema, { tokens: [baseToken] })));
  await eventually(() => {
    const btn = document.querySelector('[data-slot="error-banner"] button');
    assert.ok(btn, "error banner remains visible after superseded retry");
    assert.equal(btn.disabled, false, "Retry button must not remain stuck disabled after setData");
    assert.match(btn.textContent, /^Retry$/);
    assert.equal(btn.querySelector(".lucide-loader-circle"), null);
  });

  // Start another manual retry, then call clearSettingsCache() before it settles.
  const retryBtn2 = document.querySelector('[data-slot="error-banner"] button');
  await act(async () => { retryBtn2.click(); });
  assert.equal(retryBtn2.disabled, true);
  clearSettingsCache();
  await act(async () => retryDeferred2.resolve(answer(c.ListTokensResponseSchema, { tokens: [baseToken] })));
  await eventually(() => {
    const btn = document.querySelector('[data-slot="error-banner"] button');
    assert.equal(btn.disabled, false, "Retry button must not remain stuck disabled after clearSettingsCache");
    assert.match(btn.textContent, /^Retry$/);
    assert.equal(btn.querySelector(".lucide-loader-circle"), null);
  });
});

test("useSetup clears retrying state when a mutation completes during an in-flight retry", { timeout: 30000 }, async context => {
  const answer = (schema, init) => c.reply(schema, c.create(schema, init));
  const setupOf = repositories => c.setupPage({ ready: true, projects: repositories.map(repository => ({ repository, source: c.ProjectSource.APP, addedBy: "alice" })) });
  const initialSetup = setupOf(["owner/app"]);
  const retryDeferred = deferred();
  let setupCalls = 0;

  const env = await setupDOM(context, {
    url: "http://localhost/#/settings/projects",
    fetchImpl: async url => {
      if (isSetupCall(url, "GetSetup")) {
        setupCalls += 1;
        if (setupCalls === 1) return connectFailure("internal", "setup refresh failed");
        if (setupCalls === 2) return retryDeferred.promise;
        return connectFailure("internal", "setup still unavailable");
      }
      if (isSetupCall(url, "AddProject")) return answer(c.AddProjectResponseSchema, { setup: setupOf(["owner/app", "owner/new"]) });
      return connectFailure("not_found", `unexpected ${url}`);
    },
  });

  const { ProjectsPage } = await env.server.ssrLoadModule("/src/settings/projects.tsx");
  const root = await env.render(React.createElement(ProjectsPage, { setup: initialSetup, onSignedOut: () => {}, onChange: () => {} }));

  // Initial background fetch fails while initialSetup is rendered, showing Retry alongside the form.
  const banner = () => document.querySelector('[data-slot="error-banner"][role="alert"]');
  await eventually(() => assert.match(banner()?.textContent || "", /Setup refresh failed\./));

  // Click Retry so retry() is in flight.
  const retryBtn = banner().querySelector("button");
  await act(async () => { retryBtn.click(); });
  assert.equal(retryBtn.disabled, true);
  assert.match(retryBtn.textContent, /Retrying/);

  // Complete a mutation via handle() while retry() is still in flight.
  await act(async () => setValue(document.querySelector("#project-repo"), "owner/new"));
  await act(async () => document.querySelector('form[data-project-add] button[type="submit"]').click());
  await eventually(() => assert.equal(document.querySelectorAll("[data-project]").length, 2));

  // Settle the superseded retry().
  await act(async () => retryDeferred.resolve(answer(c.GetSetupResponseSchema, { setup: initialSetup })));

  // Trigger a fresh background setup failure; the ErrorBanner Retry button must not be stuck spinning/disabled.
  await act(async () => {
    root.render(React.createElement(ProjectsPage, { setup: initialSetup, onSignedOut: () => {}, onChange: () => {} }));
  });
  await eventually(() => assert.match(banner()?.textContent || "", /Setup still unavailable\./));
  const nextRetryBtn = banner().querySelector("button");
  assert.equal(nextRetryBtn.disabled, false, "Retry button must not remain stuck disabled after concurrent mutation");
  assert.match(nextRetryBtn.textContent, /^Retry$/);
  assert.equal(nextRetryBtn.getAttribute("aria-busy"), null);
});
