import { expect, test } from "vitest";
import React, { act } from "react";
import { JSDOM } from "jsdom";
import { connectFailure, connectReply, isAutomationsCall, isIdentityCall, isInsightsCall, isJobsCall, isListRunners, isPipelinesCall, isSetupCall, isTeamCall, isTokensCall, runner } from "./test-fixtures.js";

import * as c from "./test-fixtures.js";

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
  let root;
  context.onTestFinished(async () => {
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
    async render(element) {
      globalThis.IS_REACT_ACT_ENVIRONMENT = true;
      const { createRoot } = await import("react-dom/client");
      root = createRoot(document.getElementById("root"));
      await act(async () => { root.render(element); });
      return root;
    },
    async mountApp() {
      globalThis.IS_REACT_ACT_ENVIRONMENT = false;
      root = (await (await import("@/main"))).appRoot;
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

  const { NewJobPage } = await (await import("@/new-job/new-job-page"));
  await env.render(React.createElement(NewJobPage, { onSignedOut: () => {} }));

  // Initial fetch failure renders an ErrorBanner with a Retry button.
  await eventually(() => {
    const banner = document.querySelector('[data-slot="error-banner"][role="alert"]');
    expect(banner, "expected an error banner").toBeTruthy();
    expect(banner.textContent).toMatch(/pipelines temporarily unavailable/);
    expect(banner.querySelector("button"), "expected Retry button in error banner").toBeTruthy();
  });

  // Clicking Retry reloads options and displays the form.
  await act(async () => document.querySelector('[data-slot="error-banner"] button').click());
  await eventually(() => expect(document.querySelector("#new-job-prompt")).toBeTruthy());
  expect(document.querySelector('[data-slot="error-banner"]')).toBe(null);

  await act(async () => setValue(document.querySelector("#new-job-prompt"), "Fix the tests"));
  const submitBtn = document.querySelector('form[data-new-job] button[type="submit"]');
  await act(async () => { submitBtn.click(); });

  expect(document.querySelector("#new-job-repo").disabled, "repo select disabled while starting").toBe(true);
  expect(document.querySelector("#new-job-pipeline").disabled, "pipeline select disabled while starting").toBe(true);
  expect(document.querySelector("#new-job-harness").disabled, "harness select disabled while starting").toBe(true);
  expect(document.querySelector("#new-job-model").disabled, "model input disabled while starting").toBe(true);
  expect(document.querySelector("#new-job-prompt").disabled, "prompt textarea disabled while starting").toBe(true);
  expect(submitBtn.disabled).toBe(true);
  expect(submitBtn.textContent).toMatch(/Starting/);
  expect(submitBtn.querySelector(".lucide-loader-circle"), "expected the running LoaderCircle on submit button").toBeTruthy();

  // Rejecting submission re-enables controls and keeps the form usable.
  await act(async () => runDeferred.resolve(connectFailure("internal", "runner queue full")));
  await eventually(() => expect(document.querySelector("#new-job-prompt").disabled).toBe(false));
  expect(document.querySelector("#new-job-repo").disabled).toBe(false);
  expect(document.querySelector("#new-job-pipeline").disabled).toBe(false);
  expect(document.querySelector('[role="alert"]')?.textContent || "").toMatch(/runner queue full/);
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

  const { ProjectsPage } = await (await import("@/settings/projects"));
  await env.render(React.createElement(ProjectsPage, { onSignedOut: () => {} }));

  // Failed cold load shows a retryable error banner.
  const banner = () => document.querySelector('[data-slot="error-banner"][role="alert"]');
  await eventually(() => {
    expect(banner(), "expected an error banner on Projects load failure").toBeTruthy();
    expect(banner().textContent).toMatch(/Setup unavailable\./);
  });
  await act(async () => banner().querySelector("button").click());
  await eventually(() => expect(document.querySelector("#project-repo")).toBeTruthy());

  // Adding a project disables input + row buttons and shows spinner + Adding.
  await act(async () => setValue(document.querySelector("#project-repo"), "owner/new"));
  const addBtn = document.querySelector('form[data-project-add] button[type="submit"]');
  await act(async () => { addBtn.click(); });
  expect(document.querySelector("#project-repo").disabled, "repo input disabled while adding").toBe(true);
  expect(document.querySelector('[aria-label="Remove owner/app"]').disabled).toBe(true);
  expect(addBtn.textContent).toMatch(/Adding/);
  expect(addBtn.getAttribute("aria-busy")).toBe("true");
  expect(addBtn.querySelector("svg.lucide-loader-circle"), "expected spinner on Add button").toBeTruthy();

  await act(async () => addDeferred.resolve(answer(c.AddProjectResponseSchema, { setup: setupOf(["owner/app", "owner/new"]) })));
  await eventually(() => expect(document.querySelector("#project-repo").disabled).toBe(false));
  expect(document.querySelector("#project-repo").value, "the field empties once the repository is added").toBe("");

  // Remove asks in place first; Escape backs out and gives focus back to Remove.
  await act(async () => document.querySelector('[aria-label="Remove owner/app"]').click());
  const confirm = () => document.querySelector('[role="group"][aria-label="Remove owner/app?"]');
  expect(confirm(), "remove asks before it removes").toBeTruthy();
  expect(document.activeElement.textContent, "focus moves into the question").toBe("Keep");
  await act(async () => document.activeElement.dispatchEvent(new window.KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
  expect(confirm()).toBe(null);
  expect(document.activeElement, "focus returns to Remove").toBe(document.querySelector('[aria-label="Remove owner/app"]'));

  // Confirming disables input + sibling buttons and shows spinner + Removing on the active row.
  await act(async () => document.querySelector('[aria-label="Remove owner/app"]').click());
  const removeBtn = [...confirm().querySelectorAll("button")].find(button => button.textContent === "Remove repository");
  await act(async () => { removeBtn.click(); });
  expect(document.querySelector("#project-repo").disabled, "repo input disabled while removing").toBe(true);
  expect(document.querySelector('[aria-label="Remove owner/new"]').disabled).toBe(true);
  expect(removeBtn.textContent).toMatch(/Removing/);
  expect(removeBtn.getAttribute("aria-busy")).toBe("true");
  expect(removeBtn.querySelector("svg.lucide-loader-circle"), "expected spinner on the remove button").toBeTruthy();

  await act(async () => removeDeferred.resolve(answer(c.RemoveProjectResponseSchema, { setup: setupOf(["owner/new"]) })));
  await eventually(() => expect(document.querySelector('[data-project="owner/app"]')).toBe(null));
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

  const { RunnersPage } = await (await import("@/runners/runners-page"));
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
  expect(banner, "expected an error banner on RunnersPage").toBeTruthy();
  expect(banner.textContent).toMatch(/runner poll failed/);
  await act(async () => banner.querySelector("button").click());
  expect(retried).toBe(1);

  // Confirming runner removal disables Keep & Remove and shows spinner + Removing.
  await act(async () => document.querySelector('[aria-label="Remove old-box"]').click());
  const confirmGroup = document.querySelector('[aria-label="Remove old-box?"]');
  const keepBtn = [...confirmGroup.querySelectorAll("button")].find(btn => btn.textContent === "Keep");
  const removeBtn = [...confirmGroup.querySelectorAll("button")].find(btn => btn.textContent === "Remove");
  await act(async () => { removeBtn.click(); });

  expect(keepBtn.disabled).toBe(true);
  expect(removeBtn.disabled).toBe(true);
  expect(removeBtn.textContent).toMatch(/Removing/);
  expect(removeBtn.querySelector("svg[class*=animate-spin-running]"), "expected spinner on Remove runner confirm button").toBeTruthy();

  // On failure, confirmation state stays visible alongside the error.
  await act(async () => deleteDeferred.resolve(connectFailure("failed_precondition", "runner has active lease")));
  await eventually(() => expect(removeBtn.disabled).toBe(false));
  expect(document.querySelector('[aria-label="Remove old-box?"]'), "confirm controls must stay visible after remove error").toBeTruthy();
  expect(document.querySelector('[data-runner-actions] [role="alert"]').textContent).toMatch(/runner has active lease/);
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

  const { TokensPage } = await (await import("@/settings/tokens/tokens-page"));
  const { clearSettingsCache } = await (await import("@/settings/use-resource"));
  clearSettingsCache();
  await env.render(React.createElement(TokensPage, { onSignedOut: () => {} }));
  await eventually(() => expect(document.querySelectorAll("tr[data-token]").length).toBe(1));

  // Create form disables #token-name, #token-role, Cancel and every row's actions, and shows Creating + spinner.
  await act(async () => [...document.querySelectorAll("button")].find(btn => btn.textContent.includes("New token")).click());
  await act(async () => setValue(document.querySelector("#token-name"), "ci-bot"));
  const createBtn = document.querySelector('[data-token-form] button[type="submit"]');
  await act(async () => { createBtn.click(); });
  expect(document.querySelector("#token-name").disabled, "token name input disabled while creating").toBe(true);
  expect(document.querySelector("#token-role").disabled, "token role select disabled while creating").toBe(true);
  expect([...document.querySelectorAll("[data-token-form] button")].find(btn => btn.textContent === "Cancel").disabled).toBe(true);
  expect(document.querySelector('[aria-label="Regenerate bot"]').disabled, "row actions wait while a token is made").toBe(true);
  expect(createBtn.textContent).toMatch(/Creating/);
  expect(createBtn.getAttribute("aria-busy")).toBe("true");
  expect(createBtn.querySelector(".lucide-loader-circle"), "expected spinner on Create token button").toBeTruthy();

  const nextToken = c.apiToken({ name: "ci-bot", role: c.TokenRole.OPERATOR, prefix: "mch_def", createdAt: "2026-11-28T00:00:00Z" });
  tokens = [baseToken, nextToken];
  await act(async () => createDeferred.resolve(answer(c.CreateTokenResponseSchema, { secret: "mch_def_secret", token: nextToken, tokens })));
  await eventually(() => expect(document.querySelectorAll("tr[data-token]").length).toBe(2));

  // Regenerate confirmation shows Regenerating + spinner and disables Cancel.
  await act(async () => document.querySelector('[aria-label="Regenerate bot"]').click());
  const regenGroup = document.querySelector('[aria-label="Regenerate bot?"]');
  const regenConfirmBtn = [...regenGroup.querySelectorAll("button")].find(btn => btn.textContent === "Regenerate token");
  const regenCancelBtn = [...regenGroup.querySelectorAll("button")].find(btn => btn.textContent === "Keep");
  await act(async () => { regenConfirmBtn.click(); });
  expect(regenCancelBtn.disabled).toBe(true);
  expect(regenConfirmBtn.textContent).toMatch(/Regenerating/);
  expect(regenConfirmBtn.querySelector(".lucide-loader-circle"), "expected spinner on Regenerate confirm button").toBeTruthy();
  await act(async () => regenDeferred.resolve(answer(c.RegenerateTokenResponseSchema, { secret: "mch_abc2_secret", token: baseToken, tokens })));
  await eventually(() => expect(document.querySelector('[aria-label="Regenerate bot?"]')).toBe(null));

  // Revoke confirmation shows Revoking + spinner and disables Keep.
  await act(async () => document.querySelector('[aria-label="Revoke bot"]').click());
  const revokeGroup = document.querySelector('[aria-label="Revoke bot?"]');
  const revokeConfirmBtn = [...revokeGroup.querySelectorAll("button")].find(btn => btn.textContent === "Revoke token");
  const revokeKeepBtn = [...revokeGroup.querySelectorAll("button")].find(btn => btn.textContent === "Keep");
  await act(async () => { revokeConfirmBtn.click(); });
  expect(revokeKeepBtn.disabled).toBe(true);
  expect(revokeConfirmBtn.textContent).toMatch(/Revoking/);
  expect(revokeConfirmBtn.querySelector(".lucide-loader-circle"), "expected spinner on Revoke confirm button").toBeTruthy();
  tokens = [nextToken];
  await act(async () => revokeDeferred.resolve(answer(c.RevokeTokenResponseSchema, { tokens })));
  await eventually(() => expect(document.querySelectorAll("tr[data-token]").length).toBe(1));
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

  const { TeamPage } = await (await import("@/settings/team/team-page"));
  await env.render(React.createElement(TeamPage, { onSignedOut: () => {} }));

  // A failed load is an ErrorBanner with Retry.
  await eventually(() => {
    const banner = document.querySelector('[data-slot="error-banner"][role="alert"]');
    expect(banner, "expected an error banner on Team load failure").toBeTruthy();
    expect(banner.textContent).toMatch(/team db offline/);
  });
  await act(async () => document.querySelector('[data-slot="error-banner"] button').click());
  await eventually(() => expect(document.querySelector('tr[data-member="dev"]')).toBeTruthy());
  expect(document.querySelector('[data-slot="error-banner"]')).toBe(null);

  // Members are a Table, and every select is the Select primitive.
  expect(document.querySelector('[data-slot="table"] table[aria-label="Members"]')).toBeTruthy();
  expect(document.querySelectorAll('[data-slot="select"] select').length, "invite selects and member role selects use <Select>").toBe(5);

  // Creating an invite locks the form and shows a spinner and Creating.
  await act(async () => setValue(document.querySelector("#invite-target-value"), "newdev"));
  const inviteBtn = document.querySelector('[data-invite-form] button[type="submit"]');
  await act(async () => { inviteBtn.click(); });
  expect(document.querySelector("#invite-target-type").disabled).toBe(true);
  expect(document.querySelector("#invite-target-value").disabled).toBe(true);
  expect(document.querySelector("#invite-role").disabled).toBe(true);
  expect(inviteBtn.textContent).toMatch(/Creating/);
  expect(inviteBtn.getAttribute("aria-busy")).toBe("true");

  const createdInvite = c.teamInvite({ id: "inv_1", role: c.UserRole.MEMBER, githubLogin: "newdev", expiresAt: "2026-12-03T00:00:00Z" });
  const secondInvite = c.teamInvite({ id: "inv_2", role: c.UserRole.VIEWER, email: "second@team.example", expiresAt: "2026-12-04T00:00:00Z" });
  invites = [createdInvite, secondInvite];
  await act(async () => createInviteDeferred.resolve(answer(c.CreateInviteResponseSchema, { invite: createdInvite, inviteUrl: "https://jidoka.example/#/invite#tok_1" })));
  await eventually(() => expect(document.querySelector('tr[data-invite="inv_1"]')).toBeTruthy());
  expect(document.querySelector('[data-slot="table"] table[aria-label="Pending invites"]')).toBeTruthy();
  expect(document.querySelector("#invite-target-value").value, "the form clears once the invite is made").toBe("");

  // The one-time link is in a read-only field, copied by the clipboard fallback.
  const link = document.querySelector("[data-invite-link]");
  expect(link.querySelector("h3").textContent).toMatch(/Invite link for @newdev/);
  expect(link.querySelector('input[aria-label="Invite link"]').value).toBe("https://jidoka.example/#/invite#tok_1");
  expect(link.querySelector('input[aria-label="Invite link"]').readOnly).toBe(true);
  await act(async () => link.querySelector('button[aria-label="Copy invite link"]').click());
  expect(execCopied, "clipboard fallback should use document.execCommand('copy')").toBe(1);
  expect(link.querySelector('[data-slot="copy-status"]').textContent).toBe("Copied");

  // When both the Clipboard API and execCommand fail, it says so instead of claiming Copied.
  document.execCommand = () => false;
  await eventually(() => expect(link.querySelector('button[aria-label="Copy invite link"]')).toBeTruthy(), 120);
  await act(async () => link.querySelector('button[aria-label="Copy invite link"]').click());
  expect(link.querySelector('[data-slot="copy-status"]').textContent).toBe("Couldn’t copy");

  // Disabling a member asks first, then locks every other control while only its own button spins.
  const devRow = document.querySelector('tr[data-member="dev"]');
  const opsRow = document.querySelector('tr[data-member="ops"]');
  const invRow = document.querySelector('tr[data-invite="inv_1"]');
  const invRow2 = document.querySelector('tr[data-invite="inv_2"]');
  await act(async () => devRow.querySelector('button[aria-label="Disable dev"]').click());
  const confirmRow = devRow.nextElementSibling;
  expect(confirmRow.matches("[data-confirm-row]")).toBeTruthy();
  expect(confirmRow.textContent).toMatch(/Dev can no longer sign in/);
  const disableBtn = [...confirmRow.querySelectorAll("button")].find(button => button.textContent === "Disable member");
  await act(async () => { disableBtn.click(); });
  expect(devRow.querySelector("select").disabled).toBe(true);
  expect(disableBtn.textContent).toMatch(/Disabling/);
  expect(disableBtn.getAttribute("aria-busy")).toBe("true");
  expect(opsRow.querySelector("select").disabled, "sibling member role select disabled during row action").toBe(true);
  expect(opsRow.querySelector("button").disabled, "sibling member action button disabled during row action").toBe(true);
  expect(opsRow.querySelector("[aria-busy]"), "sibling member row must not show spinner").toBe(null);
  for (const btn of invRow.querySelectorAll("button")) expect(btn.disabled, "invite row controls disabled during member row action").toBe(true);
  expect(invRow.querySelector("[aria-busy]"), "invite row must not show spinner during member action").toBe(null);
  await act(async () => disableMemberDeferred.resolve(answer(c.UpdateMemberResponseSchema, { member: members[1] })));
  await eventually(() => expect(devRow.querySelector("select").disabled).toBe(false));
  expect(document.querySelector("[data-confirm-row]"), "the question closes once answered").toBe(null);
  expect(opsRow.querySelector("select").disabled).toBe(false);
  expect(opsRow.querySelector("button").disabled).toBe(false);

  // Revoking an invite asks first, then locks the rest while only its confirm button spins.
  await act(async () => invRow.querySelector('button[aria-label="Revoke the invite for @newdev"]').click());
  const revokeBtn = [...invRow.nextElementSibling.querySelectorAll("button")].find(button => button.textContent === "Revoke invite");
  await act(async () => { revokeBtn.click(); });
  expect(revokeBtn.textContent).toMatch(/Revoking/);
  expect(revokeBtn.getAttribute("aria-busy")).toBe("true");
  for (const btn of invRow.querySelectorAll("button")) expect(btn.disabled).toBe(true);
  for (const btn of invRow2.querySelectorAll("button")) expect(btn.disabled, "sibling invite row controls disabled during invite revoke").toBe(true);
  expect(invRow2.querySelector("[aria-busy]"), "sibling invite row must not show spinner").toBe(null);
  expect(opsRow.querySelector("select").disabled, "member role select disabled during invite revoke").toBe(true);
  invites = [secondInvite];
  await act(async () => revokeInviteDeferred.resolve(answer(c.RevokeInviteResponseSchema, {})));
  await eventually(() => expect(document.querySelector('tr[data-invite="inv_1"]')).toBe(null));
  expect(opsRow.querySelector("select").disabled).toBe(false);
  for (const btn of document.querySelector('tr[data-invite="inv_2"]').querySelectorAll("button")) expect(btn.disabled).toBe(false);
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
  await eventually(() => expect(signOutButton()).toBeTruthy());

  const signOutBtn = signOutButton();
  await act(async () => { signOutBtn.click(); });
  expect(signOutBtn.disabled, "Sign out button disabled while request is in flight").toBe(true);
  expect(signOutBtn.getAttribute("aria-busy")).toBe("true");
  expect(signOutBtn.textContent).toMatch(/Signing out/);
  expect(signOutBtn.querySelector(".animate-spin-running, [class*=animate-spin-running]"), "expected spinner on Sign out button").toBeTruthy();
  const iconOnly = document.querySelector('button[aria-label="Signing out"]');
  expect(iconOnly?.disabled, "the phone's icon button says it is signing out too").toBe(true);

  await act(async () => signOutDeferred.resolve(connectReply({})));
  await eventually(() => expect(document.querySelector("[data-sign-in]")).toBeTruthy());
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
  const { JobsPage } = await (await import("@/jobs/jobs-page"));
  let root = await env.render(React.createElement(JobsPage, { runners: [], onSignedOut: () => {} }));
  await eventually(() => expect(document.querySelector('[data-page="jobs"] [data-slot="error-banner"][role="alert"]')?.textContent || "").toMatch(/jobs fetch failed/));
  await act(async () => document.querySelector('[data-slot="error-banner"] button').click());
  await eventually(() => expect(document.querySelector('[data-slot="error-banner"]')).toBe(null));
  await act(async () => root.unmount());

  // DashboardPage
  const { DashboardPage } = await (await import("@/dashboard/dashboard-page"));
  root = await env.render(React.createElement(DashboardPage, { onSignedOut: () => {} }));
  await eventually(() => expect(document.querySelector('[data-slot=error-banner][role="alert"]')?.textContent || "").toMatch(/stats fetch failed/));
  await act(async () => document.querySelector("[data-slot=error-banner] button").click());
  await eventually(() => expect(document.querySelector("[data-slot=error-banner]")).toBe(null));
  await act(async () => root.unmount());

  // AutomationsPage
  const { AutomationsPage } = await (await import("@/automations/automations-page"));
  root = await env.render(React.createElement(AutomationsPage, { runners: [], onSignedOut: () => {} }));
  await eventually(() => expect(document.querySelector('[data-page="automations"] [data-slot="error-banner"][role="alert"]')?.textContent || "").toMatch(/automations fetch failed/));
  await act(async () => document.querySelector("[data-slot=\"error-banner\"] button").click());
  await eventually(() => expect(document.querySelector("[data-slot=\"error-banner\"]")).toBe(null));
  await act(async () => root.unmount());

  // JobPage
  const { JobPage } = await (await import("@/job/page"));
  root = await env.render(React.createElement(JobPage, { jobID: "t_42", onSignedOut: () => {} }));
  await eventually(() => expect(document.querySelector('[data-job-page] [data-slot="error-banner"][role="alert"]')?.textContent || "").toMatch(/job fetch failed/));
  await act(async () => document.querySelector('[data-slot="error-banner"] button').click());
  await eventually(() => expect(document.querySelector('[data-slot="error-banner"]')).toBe(null));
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
  const { GitHubPage } = await (await import("@/settings/github/github-page"));
  const { clearSettingsCache } = await (await import("@/settings/use-resource"));
  clearSettingsCache();
  root = await env.render(React.createElement(GitHubPage, { onSignedOut: () => {} }));
  await eventually(() => expect(document.querySelector('[data-slot="error-banner"][role="alert"]')?.textContent || "").toMatch(/Github unavailable\./));
  await act(async () => document.querySelector('[data-slot="error-banner"] button').click());
  await eventually(() => expect(document.querySelector('[data-slot="error-banner"]')).toBe(null));
  expect(document.querySelector("[data-github-connection]").textContent, "the retry loads the page").toMatch(/bot/);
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

  const { AccountPage } = await (await import("@/settings/account/account-page"));
  await env.render(React.createElement(AccountPage, {
    me: c.create(c.GetMeResponseSchema, { role: c.UserRole.ADMIN, identity: { case: "user", value: { githubLogin: "boss", name: "Boss" } } }),
    onSignedOut: () => {},
  }));

  await eventually(() => expect(document.querySelector('[data-slot="error-banner"][role="alert"]')?.textContent || "").toMatch(/sessions unavailable/));
  await act(async () => document.querySelector('[data-slot="error-banner"] button').click());
  await eventually(() => expect(document.querySelectorAll("tr[data-session]").length).toBe(2));

  const buttons = [...document.querySelectorAll("tr[data-session] button")];
  await act(async () => { buttons[1].click(); });
  expect(buttons[0].disabled, "sibling sign-out button disabled while signing out").toBe(true);
  expect(buttons[1].disabled).toBe(true);
  expect(buttons[1].textContent).toMatch(/Signing out/);
  expect(buttons[1].getAttribute("aria-busy")).toBe("true");

  await act(async () => revokeDeferred.resolve(c.reply(c.RevokeMySessionResponseSchema, c.create(c.RevokeMySessionResponseSchema, {}))));
  await eventually(() => expect(buttons[0].disabled).toBe(false));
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

  const { TokensPage } = await (await import("@/settings/tokens/tokens-page"));
  const { clearSettingsCache } = await (await import("@/settings/use-resource"));
  clearSettingsCache();

  // First mount populates resourceCache.
  let root = await env.render(React.createElement(TokensPage, { onSignedOut: () => {} }));
  await eventually(() => expect(document.querySelectorAll("tr[data-token]").length).toBe(1));
  await act(async () => root.unmount());

  // Second mount renders cached tokens while background revalidation fails, showing retryable ErrorBanner.
  root = await env.render(React.createElement(TokensPage, { onSignedOut: () => {} }));
  await eventually(() => expect(document.querySelector('[data-slot="error-banner"][role="alert"]')?.textContent || "").toMatch(/Tokens refresh failed\./));

  // Start manual retry, then run a mutation (setData) before the retry resolves.
  const retryBtn = document.querySelector('[data-slot="error-banner"] button');
  await act(async () => { retryBtn.click(); });
  expect(retryBtn.disabled).toBe(true);
  expect(retryBtn.textContent).toMatch(/Retrying/);

  await act(async () => document.querySelector('[aria-label="Regenerate bot"]').click());
  const regenGroup = document.querySelector('[aria-label="Regenerate bot?"]');
  const confirmBtn = [...regenGroup.querySelectorAll("button")].find(btn => btn.textContent === "Regenerate token");
  await act(async () => { confirmBtn.click(); });
  await eventually(() => expect(document.querySelector("[data-token-secret]")).toBeTruthy());

  // Resolving the superseded retry must clear retrying so the Retry button is not stuck disabled.
  await act(async () => retryDeferred1.resolve(answer(c.ListTokensResponseSchema, { tokens: [baseToken] })));
  await eventually(() => {
    const btn = document.querySelector('[data-slot="error-banner"] button');
    expect(btn, "error banner remains visible after superseded retry").toBeTruthy();
    expect(btn.disabled, "Retry button must not remain stuck disabled after setData").toBe(false);
    expect(btn.textContent).toMatch(/^Retry$/);
    expect(btn.querySelector(".lucide-loader-circle")).toBe(null);
  });

  // Start another manual retry, then call clearSettingsCache() before it settles.
  const retryBtn2 = document.querySelector('[data-slot="error-banner"] button');
  await act(async () => { retryBtn2.click(); });
  expect(retryBtn2.disabled).toBe(true);
  clearSettingsCache();
  await act(async () => retryDeferred2.resolve(answer(c.ListTokensResponseSchema, { tokens: [baseToken] })));
  await eventually(() => {
    const btn = document.querySelector('[data-slot="error-banner"] button');
    expect(btn.disabled, "Retry button must not remain stuck disabled after clearSettingsCache").toBe(false);
    expect(btn.textContent).toMatch(/^Retry$/);
    expect(btn.querySelector(".lucide-loader-circle")).toBe(null);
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

  const { ProjectsPage } = await (await import("@/settings/projects"));
  const root = await env.render(React.createElement(ProjectsPage, { setup: initialSetup, onSignedOut: () => {}, onChange: () => {} }));

  // Initial background fetch fails while initialSetup is rendered, showing Retry alongside the form.
  const banner = () => document.querySelector('[data-slot="error-banner"][role="alert"]');
  await eventually(() => expect(banner()?.textContent || "").toMatch(/Setup refresh failed\./));

  // Click Retry so retry() is in flight.
  const retryBtn = banner().querySelector("button");
  await act(async () => { retryBtn.click(); });
  expect(retryBtn.disabled).toBe(true);
  expect(retryBtn.textContent).toMatch(/Retrying/);

  // Complete a mutation via handle() while retry() is still in flight.
  await act(async () => setValue(document.querySelector("#project-repo"), "owner/new"));
  await act(async () => document.querySelector('form[data-project-add] button[type="submit"]').click());
  await eventually(() => expect(document.querySelectorAll("[data-project]").length).toBe(2));

  // Settle the superseded retry().
  await act(async () => retryDeferred.resolve(answer(c.GetSetupResponseSchema, { setup: initialSetup })));

  // Trigger a fresh background setup failure; the ErrorBanner Retry button must not be stuck spinning/disabled.
  await act(async () => {
    root.render(React.createElement(ProjectsPage, { setup: initialSetup, onSignedOut: () => {}, onChange: () => {} }));
  });
  await eventually(() => expect(banner()?.textContent || "").toMatch(/Setup still unavailable\./));
  const nextRetryBtn = banner().querySelector("button");
  expect(nextRetryBtn.disabled, "Retry button must not remain stuck disabled after concurrent mutation").toBe(false);
  expect(nextRetryBtn.textContent).toMatch(/^Retry$/);
  expect(nextRetryBtn.getAttribute("aria-busy")).toBe(null);
});
