import { expect, onTestFinished, test } from "vitest";
import React, { act } from "react";
import { AutomationsPage } from "@/automations/automations-page";
import { InsightsPage } from "@/insights/insights-page";
import { JobPage } from "@/job/page";
import { JobsPage } from "@/jobs/jobs-page";
import { NewJobPage } from "@/new-job/new-job-page";
import { RunnersPage } from "@/runners/runners-page";
import { AccountPage } from "@/settings/account/account-page";
import { GitHubPage } from "@/settings/github/github-page";
import { ProjectsPage } from "@/settings/projects";
import { TeamPage } from "@/settings/team/team-page";
import { TokensPage } from "@/settings/tokens/tokens-page";

import * as c from "./test-fixtures";
import { connectFailure, mockApi } from "./test-api";
import { active, buttonNamed, click, deferred, eventually, found, openApp, press, query, queryAll, render, setValue, signedOut, unmount, visit } from "./test-dom";

test("NewJobPage disables all sibling inputs with spinner while starting, and retries failed page load", async () => {
  let pipelineCalls = 0;
  const createJob = deferred();
  mockApi()
    .on(c.PipelineService.method.listPipelines, () => {
      pipelineCalls += 1;
      if (pipelineCalls === 1) return connectFailure("internal", "pipelines temporarily unavailable");
      return { defaultPipeline: "ship", pipelines: [{ name: "ship", description: "Ship it", steps: [{ name: "code" }] }] };
    })
    .on(c.SetupService.method.listRepositories, () => ({ repositories: ["owner/repo"] }))
    .on(c.RunnerService.method.listRunners, () => ({ runners: [] }))
    .on(c.JobService.method.createJob, () => createJob.promise);

  visit("#/new");
  await render(React.createElement(NewJobPage));

  // Initial fetch failure renders an ErrorBanner with a Retry button.
  await eventually(() => {
    const banner = document.querySelector('[data-slot="error-banner"][role="alert"]');
    expect(banner, "expected an error banner").toBeTruthy();
    expect(banner?.textContent).toMatch(/pipelines temporarily unavailable/);
    expect(banner?.querySelector("button"), "expected Retry button in error banner").toBeTruthy();
  });

  // Clicking Retry reloads options and displays the form.
  await click(query('[data-slot="error-banner"] button'));
  await eventually(() => expect(document.querySelector("#new-job-prompt")).toBeTruthy());
  expect(document.querySelector('[data-slot="error-banner"]')).toBe(null);

  await setValue(query<HTMLTextAreaElement>("#new-job-prompt"), "Fix the tests");
  const submitBtn = query<HTMLButtonElement>('form[data-new-job] button[type="submit"]');
  await click(submitBtn);

  expect(query<HTMLSelectElement>("#new-job-repo").disabled, "repo select disabled while starting").toBe(true);
  expect(query<HTMLSelectElement>("#new-job-pipeline").disabled, "pipeline select disabled while starting").toBe(true);
  expect(query<HTMLSelectElement>("#new-job-harness").disabled, "harness select disabled while starting").toBe(true);
  expect(query<HTMLInputElement>("#new-job-model").disabled, "model input disabled while starting").toBe(true);
  expect(query<HTMLTextAreaElement>("#new-job-prompt").disabled, "prompt textarea disabled while starting").toBe(true);
  expect(submitBtn.disabled).toBe(true);
  expect(submitBtn.textContent).toMatch(/Starting/);
  expect(submitBtn.querySelector(".lucide-loader-circle"), "expected the running LoaderCircle on submit button").toBeTruthy();

  // Rejecting submission re-enables controls and keeps the form usable.
  createJob.resolve(connectFailure("internal", "runner queue full"));
  await eventually(() => expect(query<HTMLTextAreaElement>("#new-job-prompt").disabled).toBe(false));
  expect(query<HTMLSelectElement>("#new-job-repo").disabled).toBe(false);
  expect(query<HTMLSelectElement>("#new-job-pipeline").disabled).toBe(false);
  expect(document.querySelector('[role="alert"]')?.textContent || "").toMatch(/runner queue full/);
});

test("ProjectsPage disables sibling inputs with spinners during add/remove and retries failed load", async () => {
  let setupCalls = 0;
  const addProject = deferred<c.AddProjectResponse>();
  const removeProject = deferred<c.RemoveProjectResponse>();
  const setupOf = (projects: string[]) => c.setupPage({ ready: true, projects: projects.map(repository => ({ repository, source: c.ProjectSource.APP, addedBy: "alice" })) });
  const setupData = setupOf(["owner/app"]);
  mockApi()
    .on(c.SetupService.method.getSetup, () => {
      setupCalls += 1;
      if (setupCalls === 1) return connectFailure("internal", "setup unavailable");
      return { setup: setupData };
    })
    .on(c.SetupService.method.addProject, () => addProject.promise)
    .on(c.SetupService.method.removeProject, () => removeProject.promise);

  visit("#/settings/projects");
  await render(React.createElement(ProjectsPage));

  // Failed cold load shows a retryable error banner.
  const banner = () => document.querySelector('[data-slot="error-banner"][role="alert"]');
  await eventually(() => {
    expect(banner(), "expected an error banner on Projects load failure").toBeTruthy();
    expect(banner()?.textContent).toMatch(/Setup unavailable\./);
  });
  await click(query('[data-slot="error-banner"][role="alert"] button'));
  await eventually(() => expect(document.querySelector("#project-repo")).toBeTruthy());

  // Adding a project disables input + row buttons and shows spinner + Adding.
  await setValue(query<HTMLInputElement>("#project-repo"), "owner/new");
  const addBtn = query<HTMLButtonElement>('form[data-project-add] button[type="submit"]');
  await click(addBtn);
  expect(query<HTMLInputElement>("#project-repo").disabled, "repo input disabled while adding").toBe(true);
  expect(query<HTMLButtonElement>('[aria-label="Remove owner/app"]').disabled).toBe(true);
  expect(addBtn.textContent).toMatch(/Adding/);
  expect(addBtn.getAttribute("aria-busy")).toBe("true");
  expect(addBtn.querySelector("svg.lucide-loader-circle"), "expected spinner on Add button").toBeTruthy();

  addProject.resolve(c.create(c.AddProjectResponseSchema, { setup: setupOf(["owner/app", "owner/new"]) }));
  await eventually(() => expect(query<HTMLInputElement>("#project-repo").disabled).toBe(false));
  expect(query<HTMLInputElement>("#project-repo").value, "the field empties once the repository is added").toBe("");

  // Remove asks in place first; Escape backs out and gives focus back to Remove.
  await click(query('[aria-label="Remove owner/app"]'));
  const confirm = () => document.querySelector('[role="group"][aria-label="Remove owner/app?"]');
  expect(confirm(), "remove asks before it removes").toBeTruthy();
  expect(document.activeElement?.textContent, "focus moves into the question").toBe("Keep");
  await press(active(), "Escape");
  expect(confirm()).toBe(null);
  expect(document.activeElement, "focus returns to Remove").toBe(document.querySelector('[aria-label="Remove owner/app"]'));

  // Confirming disables input + sibling buttons and shows spinner + Removing on the active row.
  await click(query('[aria-label="Remove owner/app"]'));
  const removeBtn = buttonNamed("Remove repository", query('[role="group"][aria-label="Remove owner/app?"]'));
  await click(removeBtn);
  expect(query<HTMLInputElement>("#project-repo").disabled, "repo input disabled while removing").toBe(true);
  expect(query<HTMLButtonElement>('[aria-label="Remove owner/new"]').disabled).toBe(true);
  expect(removeBtn.textContent).toMatch(/Removing/);
  expect(removeBtn.getAttribute("aria-busy")).toBe("true");
  expect(removeBtn.querySelector("svg.lucide-loader-circle"), "expected spinner on the remove button").toBeTruthy();

  removeProject.resolve(c.create(c.RemoveProjectResponseSchema, { setup: setupOf(["owner/new"]) }));
  await eventually(() => expect(document.querySelector('[data-project="owner/app"]')).toBe(null));
});

test("RunnersPage keeps remove confirmation visible on error, shows spinner while removing, and retries page errors", async () => {
  const removeRunner = deferred();
  let retried = 0;
  mockApi().on(c.RunnerService.method.removeRunner, () => removeRunner.promise);

  visit("#/runners");
  await render(React.createElement(RunnersPage, {
    runners: [c.runner({ name: "old-box", kind: "local", lastContact: "2026-01-01T00:00:00Z" })],
    queue: c.runQueue({ waiting: 0 }),
    loaded: true,
    error: "runner poll failed",
    role: c.UserRole.ADMIN,
    onRetry: async () => { retried += 1; },
  }));

  // Page error renders in the error banner with a Retry button.
  const banner = document.querySelector('[data-page="runners"] [data-slot="error-banner"][role="alert"]');
  expect(banner, "expected an error banner on RunnersPage").toBeTruthy();
  expect(banner?.textContent).toMatch(/runner poll failed/);
  await click(query('[data-page="runners"] [data-slot="error-banner"][role="alert"] button'));
  expect(retried).toBe(1);

  // Confirming runner removal disables Keep & Remove and shows spinner + Removing.
  await click(query('[aria-label="Remove old-box"]'));
  const confirmGroup = query('[aria-label="Remove old-box?"]');
  const keepBtn = buttonNamed("Keep", confirmGroup);
  const removeBtn = buttonNamed("Remove", confirmGroup);
  await click(removeBtn);

  expect(keepBtn.disabled).toBe(true);
  expect(removeBtn.disabled).toBe(true);
  expect(removeBtn.textContent).toMatch(/Removing/);
  expect(removeBtn.querySelector("svg[class*=animate-spin-running]"), "expected spinner on Remove runner confirm button").toBeTruthy();

  // On failure, confirmation state stays visible alongside the error.
  removeRunner.resolve(connectFailure("failed_precondition", "runner has active lease"));
  await eventually(() => expect(removeBtn.disabled).toBe(false));
  expect(document.querySelector('[aria-label="Remove old-box?"]'), "confirm controls must stay visible after remove error").toBeTruthy();
  expect(query('[data-runner-actions] [role="alert"]').textContent).toMatch(/runner has active lease/);
});

test("TokensPage disables sibling inputs and shows spinners during create, regenerate, and revoke", async () => {
  const createToken = deferred<c.CreateTokenResponse>();
  const regenerateToken = deferred<c.RegenerateTokenResponse>();
  const revokeToken = deferred<c.RevokeTokenResponse>();
  const baseToken = c.apiToken({ name: "bot", role: c.TokenRole.OPERATOR, prefix: "mch_abc", createdAt: "2026-11-20T00:00:00Z" });
  let tokens = [baseToken];
  mockApi()
    .on(c.TokenService.method.listTokens, () => ({ tokens }))
    .on(c.TokenService.method.createToken, () => createToken.promise)
    .on(c.TokenService.method.regenerateToken, () => regenerateToken.promise)
    .on(c.TokenService.method.revokeToken, () => revokeToken.promise);

  visit("#/settings/tokens");
  await render(React.createElement(TokensPage));
  await eventually(() => expect(document.querySelectorAll("tr[data-token]").length).toBe(1));

  // Create form disables #token-name, #token-role, Cancel and every row's actions, and shows Creating + spinner.
  await click(buttonNamed("New token"));
  await setValue(query<HTMLInputElement>("#token-name"), "ci-bot");
  const createBtn = query<HTMLButtonElement>('[data-token-form] button[type="submit"]');
  await click(createBtn);
  expect(query<HTMLInputElement>("#token-name").disabled, "token name input disabled while creating").toBe(true);
  expect(query<HTMLSelectElement>("#token-role").disabled, "token role select disabled while creating").toBe(true);
  expect(buttonNamed("Cancel", query("[data-token-form]")).disabled).toBe(true);
  expect(query<HTMLButtonElement>('[aria-label="Regenerate bot"]').disabled, "row actions wait while a token is made").toBe(true);
  expect(createBtn.textContent).toMatch(/Creating/);
  expect(createBtn.getAttribute("aria-busy")).toBe("true");
  expect(createBtn.querySelector(".lucide-loader-circle"), "expected spinner on Create token button").toBeTruthy();

  const nextToken = c.apiToken({ name: "ci-bot", role: c.TokenRole.OPERATOR, prefix: "mch_def", createdAt: "2026-11-28T00:00:00Z" });
  tokens = [baseToken, nextToken];
  createToken.resolve(c.create(c.CreateTokenResponseSchema, { secret: "mch_def_secret", token: nextToken, tokens }));
  await eventually(() => expect(document.querySelectorAll("tr[data-token]").length).toBe(2));

  // Regenerate confirmation shows Regenerating + spinner and disables Cancel.
  await click(query('[aria-label="Regenerate bot"]'));
  const regenGroup = query('[aria-label="Regenerate bot?"]');
  const regenConfirmBtn = buttonNamed("Regenerate token", regenGroup);
  const regenCancelBtn = buttonNamed("Keep", regenGroup);
  await click(regenConfirmBtn);
  expect(regenCancelBtn.disabled).toBe(true);
  expect(regenConfirmBtn.textContent).toMatch(/Regenerating/);
  expect(regenConfirmBtn.querySelector(".lucide-loader-circle"), "expected spinner on Regenerate confirm button").toBeTruthy();
  regenerateToken.resolve(c.create(c.RegenerateTokenResponseSchema, { secret: "mch_abc2_secret", token: baseToken, tokens }));
  await eventually(() => expect(document.querySelector('[aria-label="Regenerate bot?"]')).toBe(null));

  // Revoke confirmation shows Revoking + spinner and disables Keep.
  await click(query('[aria-label="Revoke bot"]'));
  const revokeGroup = query('[aria-label="Revoke bot?"]');
  const revokeConfirmBtn = buttonNamed("Revoke token", revokeGroup);
  const revokeKeepBtn = buttonNamed("Keep", revokeGroup);
  await click(revokeConfirmBtn);
  expect(revokeKeepBtn.disabled).toBe(true);
  expect(revokeConfirmBtn.textContent).toMatch(/Revoking/);
  expect(revokeConfirmBtn.querySelector(".lucide-loader-circle"), "expected spinner on Revoke confirm button").toBeTruthy();
  tokens = [nextToken];
  revokeToken.resolve(c.create(c.RevokeTokenResponseSchema, { tokens }));
  await eventually(() => expect(document.querySelectorAll("tr[data-token]").length).toBe(1));
});

test("TeamPage locks sibling controls while a change runs, scopes the spinner to it, and shows the one-time link with a clipboard fallback", async () => {
  const createInvite = deferred<c.CreateInviteResponse>();
  const updateMember = deferred<c.UpdateMemberResponse>();
  const revokeInvite = deferred<c.RevokeInviteResponse>();
  const members = [
    c.teamMember({ id: "usr_1", role: c.UserRole.ADMIN, githubLogin: "boss", name: "Boss", email: "boss@team.example", lastSeenAt: "2026-11-26T12:00:00Z" }),
    c.teamMember({ id: "usr_2", role: c.UserRole.MEMBER, githubLogin: "dev", name: "Dev", email: "dev@team.example", lastSeenAt: "2026-11-26T11:00:00Z" }),
    c.teamMember({ id: "usr_3", role: c.UserRole.VIEWER, githubLogin: "ops", name: "Ops", email: "ops@team.example", lastSeenAt: "2026-11-26T10:00:00Z" }),
  ];
  let invites: c.Invite[] = [];
  let teamLoadCalls = 0;

  mockApi()
    .on(c.TeamService.method.listMembers, () => {
      teamLoadCalls += 1;
      if (teamLoadCalls === 1) return connectFailure("internal", "team db offline");
      return { members };
    })
    .on(c.TeamService.method.listInvites, () => ({ invites }))
    .on(c.TeamService.method.createInvite, () => createInvite.promise)
    .on(c.TeamService.method.updateMember, () => updateMember.promise)
    .on(c.TeamService.method.revokeInvite, () => revokeInvite.promise);

  // Remove navigator.clipboard to verify execCommand fallback.
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: undefined });
  let execCopied = 0;
  document.execCommand = command => {
    if (command === "copy") { execCopied += 1; return true; }
    return false;
  };
  onTestFinished(() => {
    Reflect.deleteProperty(navigator, "clipboard");
    Reflect.deleteProperty(document, "execCommand");
  });

  visit("#/settings/team");
  await render(React.createElement(TeamPage));

  // A failed load is an ErrorBanner with Retry.
  await eventually(() => {
    const banner = document.querySelector('[data-slot="error-banner"][role="alert"]');
    expect(banner, "expected an error banner on Team load failure").toBeTruthy();
    expect(banner?.textContent).toMatch(/team db offline/);
  });
  await click(query('[data-slot="error-banner"] button'));
  await eventually(() => expect(document.querySelector('tr[data-member="dev"]')).toBeTruthy());
  expect(document.querySelector('[data-slot="error-banner"]')).toBe(null);

  // Members are a Table, and every select is the Select primitive.
  expect(document.querySelector('[data-slot="table"] table[aria-label="Members"]')).toBeTruthy();
  expect(document.querySelectorAll('[data-slot="select"] select').length, "invite selects and member role selects use <Select>").toBe(5);

  // Creating an invite locks the form and shows a spinner and Creating.
  await setValue(query<HTMLInputElement>("#invite-target-value"), "newdev");
  const inviteBtn = query<HTMLButtonElement>('[data-invite-form] button[type="submit"]');
  await click(inviteBtn);
  expect(query<HTMLSelectElement>("#invite-target-type").disabled).toBe(true);
  expect(query<HTMLInputElement>("#invite-target-value").disabled).toBe(true);
  expect(query<HTMLSelectElement>("#invite-role").disabled).toBe(true);
  expect(inviteBtn.textContent).toMatch(/Creating/);
  expect(inviteBtn.getAttribute("aria-busy")).toBe("true");

  const createdInvite = c.teamInvite({ id: "inv_1", role: c.UserRole.MEMBER, githubLogin: "newdev", expiresAt: "2026-12-03T00:00:00Z" });
  const secondInvite = c.teamInvite({ id: "inv_2", role: c.UserRole.VIEWER, email: "second@team.example", expiresAt: "2026-12-04T00:00:00Z" });
  invites = [createdInvite, secondInvite];
  createInvite.resolve(c.create(c.CreateInviteResponseSchema, { invite: createdInvite, inviteUrl: "https://jidoka.example/#/invite#tok_1" }));
  await eventually(() => expect(document.querySelector('tr[data-invite="inv_1"]')).toBeTruthy());
  expect(document.querySelector('[data-slot="table"] table[aria-label="Pending invites"]')).toBeTruthy();
  expect(query<HTMLInputElement>("#invite-target-value").value, "the form clears once the invite is made").toBe("");

  // The one-time link is in a read-only field, copied by the clipboard fallback.
  const link = query("[data-invite-link]");
  expect(query("h3", link).textContent).toMatch(/Invite link for @newdev/);
  expect(query<HTMLInputElement>('input[aria-label="Invite link"]', link).value).toBe("https://jidoka.example/#/invite#tok_1");
  expect(query<HTMLInputElement>('input[aria-label="Invite link"]', link).readOnly).toBe(true);
  await click(query('button[aria-label="Copy invite link"]', link));
  expect(execCopied, "clipboard fallback should use document.execCommand('copy')").toBe(1);
  expect(query('[data-slot="copy-status"]', link).textContent).toBe("Copied");

  // When both the Clipboard API and execCommand fail, it says so instead of claiming Copied.
  document.execCommand = () => false;
  await eventually(() => expect(link.querySelector('button[aria-label="Copy invite link"]')).toBeTruthy(), 120);
  await click(query('button[aria-label="Copy invite link"]', link));
  expect(query('[data-slot="copy-status"]', link).textContent).toBe("Couldn’t copy");

  // Disabling a member asks first, then locks every other control while only its own button spins.
  const devRow = query('tr[data-member="dev"]');
  const opsRow = query('tr[data-member="ops"]');
  const invRow = query('tr[data-invite="inv_1"]');
  const invRow2 = query('tr[data-invite="inv_2"]');
  await click(query('button[aria-label="Disable dev"]', devRow));
  const confirmRow = devRow.nextElementSibling;
  expect(confirmRow?.matches("[data-confirm-row]")).toBeTruthy();
  expect(confirmRow?.textContent).toMatch(/Dev can no longer sign in/);
  const disableBtn = buttonNamed("Disable member", found(confirmRow));
  await click(disableBtn);
  expect(query<HTMLSelectElement>("select", devRow).disabled).toBe(true);
  expect(disableBtn.textContent).toMatch(/Disabling/);
  expect(disableBtn.getAttribute("aria-busy")).toBe("true");
  expect(query<HTMLSelectElement>("select", opsRow).disabled, "sibling member role select disabled during row action").toBe(true);
  expect(query<HTMLButtonElement>("button", opsRow).disabled, "sibling member action button disabled during row action").toBe(true);
  expect(opsRow.querySelector("[aria-busy]"), "sibling member row must not show spinner").toBe(null);
  for (const btn of queryAll<HTMLButtonElement>("button", invRow)) expect(btn.disabled, "invite row controls disabled during member row action").toBe(true);
  expect(invRow.querySelector("[aria-busy]"), "invite row must not show spinner during member action").toBe(null);
  updateMember.resolve(c.create(c.UpdateMemberResponseSchema, { member: members[1] }));
  await eventually(() => expect(query<HTMLSelectElement>("select", devRow).disabled).toBe(false));
  expect(document.querySelector("[data-confirm-row]"), "the question closes once answered").toBe(null);
  expect(query<HTMLSelectElement>("select", opsRow).disabled).toBe(false);
  expect(query<HTMLButtonElement>("button", opsRow).disabled).toBe(false);

  // Revoking an invite asks first, then locks the rest while only its confirm button spins.
  await click(query('button[aria-label="Revoke the invite for @newdev"]', invRow));
  const revokeBtn = buttonNamed("Revoke invite", found(invRow.nextElementSibling));
  await click(revokeBtn);
  expect(revokeBtn.textContent).toMatch(/Revoking/);
  expect(revokeBtn.getAttribute("aria-busy")).toBe("true");
  for (const btn of queryAll<HTMLButtonElement>("button", invRow)) expect(btn.disabled).toBe(true);
  for (const btn of queryAll<HTMLButtonElement>("button", invRow2)) expect(btn.disabled, "sibling invite row controls disabled during invite revoke").toBe(true);
  expect(invRow2.querySelector("[aria-busy]"), "sibling invite row must not show spinner").toBe(null);
  expect(query<HTMLSelectElement>("select", opsRow).disabled, "member role select disabled during invite revoke").toBe(true);
  invites = [secondInvite];
  revokeInvite.resolve(c.create(c.RevokeInviteResponseSchema, {}));
  await eventually(() => expect(document.querySelector('tr[data-invite="inv_1"]')).toBe(null));
  expect(query<HTMLSelectElement>("select", opsRow).disabled).toBe(false);
  for (const btn of queryAll<HTMLButtonElement>("button", query('tr[data-invite="inv_2"]'))) expect(btn.disabled).toBe(false);
});

test("Sign Out button disables and shows spinner while signing out", async () => {
  const signOut = deferred<c.SignOutResponse>();
  mockApi()
    .on(c.IdentityService.method.getAuthStatus, () => c.authStatus())
    .on(c.IdentityService.method.getMe, () => c.me())
    .on(c.SetupService.method.getSetup, () => c.getSetup())
    .on(c.RunnerService.method.listRunners, () => ({ runners: [], queue: { waiting: 0 } }))
    .on(c.IdentityService.method.signOut, () => signOut.promise);
  await openApp("#/runners");

  await eventually(() => buttonNamed("Sign out"));
  const signOutBtn = buttonNamed("Sign out");
  await click(signOutBtn);
  expect(signOutBtn.disabled, "Sign out button disabled while request is in flight").toBe(true);
  expect(signOutBtn.getAttribute("aria-busy")).toBe("true");
  expect(signOutBtn.textContent).toMatch(/Signing out/);
  expect(signOutBtn.querySelector(".animate-spin-running, [class*=animate-spin-running]"), "expected spinner on Sign out button").toBeTruthy();
  const iconOnly = document.querySelector<HTMLButtonElement>('button[aria-label="Signing out"]');
  expect(iconOnly?.disabled, "the phone's icon button says it is signing out too").toBe(true);

  signOut.resolve(c.create(c.SignOutResponseSchema, {}));
  await eventually(() => expect(document.querySelector("[data-sign-in]")).toBeTruthy());
});

// A person the proxy in front signed in has no session here: the proxy signs
// them in again on the next request, so they sign out at the proxy.
test("a person the proxy signed in is offered no Sign out", async () => {
  mockApi()
    .on(c.IdentityService.method.getAuthStatus, () => c.authStatus())
    .on(c.IdentityService.method.getMe, () => c.me({ authMethod: c.AuthMethod.PROXY, user: { id: "usr_1", githubLogin: "boss" } }))
    .on(c.SetupService.method.getSetup, () => c.getSetup())
    .on(c.RunnerService.method.listRunners, () => ({ runners: [], queue: { waiting: 0 } }));
  await openApp("#/runners");

  await eventually(() => query("[data-sidebar-user]"));
  expect(query("[data-sidebar-user]").textContent).toMatch(/@boss/);
  expect(queryAll("button").filter(button => /Sign out/.test(button.textContent ?? "") || button.getAttribute("aria-label") === "Sign out")).toStrictEqual([]);
});

test("Page-level fetch errors render styled retryable error banners on Jobs, Insights, Automations, and Job pages", async () => {
  let jobsCalls = 0;
  let statsCalls = 0;
  let autoCalls = 0;
  let jobCalls = 0;
  let githubCalls = 0;

  mockApi()
    .on(c.JobService.method.listJobs, () => {
      jobsCalls += 1;
      if (jobsCalls === 1) return connectFailure("internal", "jobs fetch failed");
      return c.listJobs({ doneTotal: 0 });
    })
    .on(c.InsightsService.method.getStats, () => {
      statsCalls += 1;
      if (statsCalls === 1) return connectFailure("internal", "stats fetch failed");
      return c.stats();
    })
    .on(c.AutomationService.method.listAutomations, () => {
      autoCalls += 1;
      if (autoCalls === 1) return connectFailure("internal", "automations fetch failed");
      return {};
    })
    .on(c.JobService.method.getJob, () => {
      jobCalls += 1;
      if (jobCalls === 1) return connectFailure("internal", "job fetch failed");
      return c.getJob({ job: c.job({ id: "j_42", title: "Demo", repository: "o/r", pipeline: "ship", state: c.JobState.DONE, createdBy: "alice", createdAt: "2026-11-28T00:00:00Z" }) });
    })
    .on(c.SetupService.method.getGitHubSettings, () => {
      githubCalls += 1;
      if (githubCalls === 1) return connectFailure("internal", "github unavailable");
      return c.githubSettings({ handle: "bot" });
    });

  visit("#/jobs");

  // JobsPage
  await render(React.createElement(JobsPage, { runners: [] }));
  await eventually(() => expect(document.querySelector('[data-page="jobs"] [data-slot="error-banner"][role="alert"]')?.textContent || "").toMatch(/jobs fetch failed/));
  await click(query('[data-slot="error-banner"] button'));
  await eventually(() => expect(document.querySelector('[data-slot="error-banner"]')).toBe(null));

  // InsightsPage
  await render(React.createElement(InsightsPage));
  await eventually(() => expect(document.querySelector('[data-slot=error-banner][role="alert"]')?.textContent || "").toMatch(/stats fetch failed/));
  await click(query("[data-slot=error-banner] button"));
  await eventually(() => expect(document.querySelector("[data-slot=error-banner]")).toBe(null));

  // AutomationsPage
  await render(React.createElement(AutomationsPage, { runners: [] }));
  await eventually(() => expect(document.querySelector('[data-page="automations"] [data-slot="error-banner"][role="alert"]')?.textContent || "").toMatch(/automations fetch failed/));
  await click(query("[data-slot=\"error-banner\"] button"));
  await eventually(() => expect(document.querySelector("[data-slot=\"error-banner\"]")).toBe(null));

  // JobPage
  await render(React.createElement(JobPage, { jobID: "j_42" }));
  await eventually(() => expect(document.querySelector('[data-job-page] [data-slot="error-banner"][role="alert"]')?.textContent || "").toMatch(/job fetch failed/));
  await click(query('[data-slot="error-banner"] button'));
  await eventually(() => expect(document.querySelector('[data-slot="error-banner"]')).toBe(null));

  // Settings (GitHubPage)
  await render(React.createElement(GitHubPage));
  await eventually(() => expect(document.querySelector('[data-slot="error-banner"][role="alert"]')?.textContent || "").toMatch(/Github unavailable\./));
  await click(query('[data-slot="error-banner"] button'));
  await eventually(() => expect(document.querySelector('[data-slot="error-banner"]')).toBe(null));
  expect(query("[data-github-connection]").textContent, "the retry loads the page").toMatch(/bot/);
});

test("AccountPage retries failed session loads and locks sibling sign-out buttons with spinner", async () => {
  let sessionCalls = 0;
  const revokeSession = deferred<c.RevokeMySessionResponse>();
  const sessions = [
    c.browserSession({ id: "ses_1", userAgent: "Chrome", ipAddress: "127.0.0.1", createdAt: "2026-11-26T12:00:00Z", lastSeenAt: "2026-11-26T12:00:00Z", current: true }),
    c.browserSession({ id: "ses_2", userAgent: "Safari", ipAddress: "10.0.0.2", createdAt: "2026-11-25T12:00:00Z", lastSeenAt: "2026-11-25T12:00:00Z" }),
  ];
  mockApi()
    .on(c.IdentityService.method.listMySessions, () => {
      sessionCalls += 1;
      if (sessionCalls === 1) return connectFailure("internal", "sessions unavailable");
      return { sessions };
    })
    .on(c.IdentityService.method.revokeMySession, () => revokeSession.promise);

  visit("#/settings/account");
  await render(React.createElement(AccountPage, {
    me: c.create(c.GetMeResponseSchema, { role: c.UserRole.ADMIN, identity: { case: "user", value: { githubLogin: "boss", name: "Boss" } } }),
  }));

  await eventually(() => expect(document.querySelector('[data-slot="error-banner"][role="alert"]')?.textContent || "").toMatch(/sessions unavailable/));
  await click(query('[data-slot="error-banner"] button'));
  await eventually(() => expect(document.querySelectorAll("tr[data-session]").length).toBe(2));

  const buttons = queryAll<HTMLButtonElement>("tr[data-session] button");
  await click(buttons[1]);
  expect(buttons[0].disabled, "sibling sign-out button disabled while signing out").toBe(true);
  expect(buttons[1].disabled).toBe(true);
  expect(buttons[1].textContent).toMatch(/Signing out/);
  expect(buttons[1].getAttribute("aria-busy")).toBe("true");

  revokeSession.resolve(c.create(c.RevokeMySessionResponseSchema, {}));
  await eventually(() => expect(buttons[0].disabled).toBe(false));
});

// A page that held a list from an earlier visit, and fails to refresh it, offers Retry. These two tests
// are about what a Retry in flight does when something else settles the list under it.
async function tokensWithAFailedRefresh(retry: ReturnType<typeof deferred<c.ListTokensResponse | Response>>) {
  const baseToken = c.apiToken({ name: "bot", role: c.TokenRole.OPERATOR, prefix: "mch_abc", createdAt: "2026-11-20T00:00:00Z" });
  let tokenGetCalls = 0;
  mockApi()
    .on(c.TokenService.method.listTokens, () => {
      tokenGetCalls += 1;
      if (tokenGetCalls === 1) return { tokens: [baseToken] };
      if (tokenGetCalls === 2) return connectFailure("internal", "tokens refresh failed");
      return retry.promise;
    })
    .on(c.TokenService.method.regenerateToken, () => ({ secret: "mch_new_secret", token: baseToken, tokens: [baseToken] }));

  visit("#/settings/tokens");

  // First mount puts the tokens in the cache.
  await render(React.createElement(TokensPage));
  await eventually(() => expect(document.querySelectorAll("tr[data-token]").length).toBe(1));
  await unmount();

  // Second mount renders the cached tokens while background revalidation fails, showing a retryable ErrorBanner.
  await render(React.createElement(TokensPage));
  await eventually(() => expect(document.querySelector('[data-slot="error-banner"][role="alert"]')?.textContent || "").toMatch(/Tokens refresh failed\./));
  return query<HTMLButtonElement>('[data-slot="error-banner"] button');
}

test("a write that answers with the list settles a Retry in flight, and the stale error goes with it", async () => {
  const retry = deferred<c.ListTokensResponse | Response>();
  const retryBtn = await tokensWithAFailedRefresh(retry);
  await click(retryBtn);
  expect(retryBtn.disabled).toBe(true);
  expect(retryBtn.textContent).toMatch(/Retrying/);

  // The write's answer is the list as it is now, so the retry it overtakes is cancelled.
  await click(query('[aria-label="Regenerate bot"]'));
  const regenGroup = query('[aria-label="Regenerate bot?"]');
  await click(buttonNamed("Regenerate token", regenGroup));
  await eventually(() => expect(document.querySelector("[data-token-secret]")).toBeTruthy());
  await eventually(() => expect(document.querySelector('[data-slot="error-banner"]'), "the list is fresh, so there is nothing left to retry").toBe(null));

  // Settling the superseded retry changes nothing and leaves no Retry stuck.
  retry.resolve(c.create(c.ListTokensResponseSchema, { tokens: [] }));
  await act(async () => { await Promise.resolve(); });
  expect(document.querySelectorAll("tr[data-token]").length, "the late answer does not replace the list the write returned").toBe(1);
  expect(document.querySelector(".lucide-loader-circle"), "nothing is left spinning").toBe(null);
});

test("a Retry in flight when the person is signed out settles, and shows no error for it", async () => {
  const retry = deferred<c.ListTokensResponse | Response>();
  const retryBtn = await tokensWithAFailedRefresh(retry);
  await click(retryBtn);
  expect(retryBtn.disabled).toBe(true);

  retry.resolve(connectFailure("unauthenticated", "a token is required"));
  await eventually(() => expect(signedOut).toHaveBeenCalledTimes(1));
  await eventually(() => expect(document.querySelector('[data-slot="error-banner"]'), "a sign-out is for the sign-in screen to say").toBe(null));
});

test("a project added during a Retry in flight settles it, and a later failure offers a Retry that is not stuck", async () => {
  const setupOf = (repositories: string[]) => c.setupPage({ ready: true, projects: repositories.map(repository => ({ repository, source: c.ProjectSource.APP, addedBy: "alice" })) });
  const retry = deferred<c.GetSetupResponse>();
  let setupCalls = 0;

  mockApi()
    .on(c.SetupService.method.getSetup, () => {
      setupCalls += 1;
      if (setupCalls === 1) return { setup: setupOf(["owner/app"]) };
      if (setupCalls === 2) return connectFailure("internal", "setup refresh failed");
      if (setupCalls === 3) return retry.promise;
      return connectFailure("internal", "setup still unavailable");
    })
    .on(c.SetupService.method.addProject, () => ({ setup: setupOf(["owner/app", "owner/new"]) }));

  visit("#/settings/projects");
  await render(React.createElement(ProjectsPage));
  await eventually(() => expect(document.querySelectorAll("[data-project]").length).toBe(1));
  await unmount();

  // The setup of the first visit is shown while the refresh fails, with Retry alongside the form.
  await render(React.createElement(ProjectsPage));
  const banner = () => document.querySelector('[data-slot="error-banner"][role="alert"]');
  await eventually(() => expect(banner()?.textContent || "").toMatch(/Setup refresh failed\./));
  expect(document.querySelectorAll("[data-project]").length, "the cached projects stay on screen").toBe(1);

  // Click Retry so it is in flight.
  const retryBtn = query<HTMLButtonElement>('[data-slot="error-banner"][role="alert"] button');
  await click(retryBtn);
  expect(retryBtn.disabled).toBe(true);
  expect(retryBtn.textContent).toMatch(/Retrying/);

  // Add a project while the retry is still in flight: the answer is the setup as it is now.
  await setValue(query<HTMLInputElement>("#project-repo"), "owner/new");
  await click(query('form[data-project-add] button[type="submit"]'));
  await eventually(() => expect(document.querySelectorAll("[data-project]").length).toBe(2));
  await eventually(() => expect(banner(), "the setup is fresh, so there is nothing left to retry").toBe(null));

  // Settle the superseded retry: the list the add returned stays.
  retry.resolve(c.create(c.GetSetupResponseSchema, { setup: setupOf(["owner/app"]) }));
  await act(async () => { await Promise.resolve(); });
  expect(document.querySelectorAll("[data-project]").length, "the late answer does not replace the setup the add returned").toBe(2);

  // A fresh failure on a new visit offers a Retry that is not stuck spinning or disabled.
  await unmount();
  await render(React.createElement(ProjectsPage));
  await eventually(() => expect(banner()?.textContent || "").toMatch(/Setup still unavailable\./));
  const nextRetryBtn = query<HTMLButtonElement>('[data-slot="error-banner"][role="alert"] button');
  expect(nextRetryBtn.disabled, "Retry button must not remain stuck disabled after the concurrent add").toBe(false);
  expect(nextRetryBtn.textContent).toMatch(/^Retry$/);
  expect(nextRetryBtn.getAttribute("aria-busy")).toBe(null);
});
