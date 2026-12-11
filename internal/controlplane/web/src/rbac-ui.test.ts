import { expect, test } from "vitest";

import * as c from "./test-fixtures";
import { connectFailure, mockApi } from "./test-api";
import { click, eventually, navigate, openApp, query, queryAll, setValue } from "./test-dom";
const github = [c.AuthMethod.GITHUB];

test("Viewer UI hides write/admin controls, skips the setup, and opens My Account in Settings", async () => {
  const api = mockApi()
    .on(c.IdentityService.method.getAuthStatus, () => c.authStatus({ methods: github }))
    .on(c.IdentityService.method.getMe, () => c.me({ role: c.UserRole.VIEWER, user: { id: "usr_1", githubLogin: "obs", name: "Observer", email: "obs@example.com" } }))
    .on(c.SetupService.method.getSetup, () => connectFailure("permission_denied", "forbidden"))
    .on(c.RunnerService.method.listRunners, () => ({ runners: [c.runner({ name: "old-runner", kind: "local", lastContact: "2026-01-01T00:00:00Z" })], queue: { waiting: 0 } }))
    .on(c.JobService.method.listJobs, () => ({ doneTotal: 0 }))
    .on(c.IdentityService.method.listMySessions, () => ({ sessions: [c.browserSession({ id: "ses_1", userAgent: "Chrome", ipAddress: "127.0.0.1", createdAt: "2026-11-26T12:00:00Z", lastSeenAt: "2026-11-26T12:00:00Z", current: true })] }));
  await openApp("#/new");

  // Viewer visiting #/new is redirected to #/jobs and sees no "New job" button.
  await eventually(() => expect(window.location.hash).toBe("#/jobs"));
  await eventually(() => expect(document.querySelector("h1")?.textContent).toBe("Jobs"));
  expect(api.calls(c.SetupService.method.getSetup), "viewer must not ask for the setup").toHaveLength(0);
  expect(document.querySelector('a[href="#/new"]'), "viewer must not see New job or Start one link").toBe(null);
  expect(document.querySelector("[data-sidebar-user]")?.textContent || "").toMatch(/@obs/);

  // Viewer visiting #/runners sees no Remove button on offline runner.
  await navigate("#/runners");
  await eventually(() => expect(document.querySelector("h1")?.textContent).toBe("Runners"));
  expect(document.querySelector('button[aria-label="Remove old-runner"]'), "viewer must not see Remove runner").toBe(null);

  // Viewer visiting #/settings lands on My Account and only sees Pipelines + My Account tabs.
  await navigate("#/settings");
  await eventually(() => expect(document.querySelector("h1")?.textContent).toBe("My Account"));
  expect(queryAll("[data-settings-nav] a").map(a => a.getAttribute("href"))).toStrictEqual(["#/settings/pipelines", "#/settings/account"]);
  await eventually(() => expect(document.querySelector('table[aria-label="Sessions"]')?.textContent || "").toMatch(/Chrome/));
});

test("Admin Settings -> Team lists members, guards sole admin, and creates one-time fragment invite", async () => {
  const members = [
    c.teamMember({ id: "usr_1", role: c.UserRole.ADMIN, githubLogin: "boss", name: "Boss", email: "boss@team.example", lastSeenAt: "2026-11-26T12:00:00Z", createdAt: "2026-11-01T00:00:00Z" }),
    c.teamMember({ id: "usr_2", role: c.UserRole.MEMBER, githubLogin: "dev", name: "Dev", email: "dev@team.example", lastSeenAt: "2026-11-26T11:00:00Z", createdAt: "2026-11-02T00:00:00Z" }),
  ];
  let invites: c.Invite[] = [];

  const api = mockApi()
    .on(c.IdentityService.method.getAuthStatus, () => c.authStatus({ methods: github }))
    .on(c.IdentityService.method.getMe, () => c.me({ user: { id: "usr_1", githubLogin: "boss", name: "Boss", email: "boss@team.example" } }))
    .on(c.SetupService.method.getSetup, () => c.getSetup())
    .on(c.RunnerService.method.listRunners, () => ({ runners: [], queue: { waiting: 0 } }))
    .on(c.TeamService.method.listMembers, () => ({ members }))
    .on(c.TeamService.method.listInvites, () => ({ invites }))
    .on(c.TeamService.method.createInvite, ({ githubLogin }) => {
      const invite = c.teamInvite({ id: "inv_1", role: c.UserRole.MEMBER, githubLogin, createdBy: "usr_1", expiresAt: "2026-12-03T00:00:00Z", createdAt: "2026-11-26T12:00:00Z" });
      invites = [invite];
      return { invite, inviteUrl: "https://jidoka.example.com/#/invite#minv_onetime" };
    });
  await openApp("#/settings/team");

  await eventually(() => expect(document.querySelector("h1")?.textContent).toBe("Team"));
  await eventually(() => expect(document.querySelector('tr[data-member="boss"]')).toBeTruthy());
  // Sole admin role dropdown and Disable button are disabled.
  expect(query<HTMLSelectElement>('select[aria-label="Role for boss"]').disabled).toBe(true);
  expect(query<HTMLSelectElement>('select[aria-label="Role for dev"]').disabled).toBe(false);
  expect(query<HTMLButtonElement>('button[aria-label="Disable boss"]').disabled).toBe(true);
  expect(query<HTMLButtonElement>('button[aria-label="Disable dev"]').disabled).toBe(false);

  // Create invite and check one-time fragment banner.
  await setValue(query<HTMLInputElement>("#invite-target-value"), "newdev");
  await click(query("[data-invite-form] button[type='submit']"));
  await eventually(() => expect(document.querySelector<HTMLInputElement>('[data-invite-link] input[aria-label="Invite link"]')?.value || "").toMatch(/#\/invite#minv_onetime/));
  await eventually(() => expect(document.querySelector('tr[data-invite="inv_1"]')).toBeTruthy());
  expect(api.calls(c.TeamService.method.createInvite).map(call => call.request.githubLogin)).toStrictEqual(["newdev"]);
});

test("Member UI passes role through App to Day-1 empty states on Insights, Jobs, Runners, and New Job", async () => {
  mockApi()
    .on(c.IdentityService.method.getAuthStatus, () => c.authStatus({ methods: github }))
    .on(c.IdentityService.method.getMe, () => c.me({ role: c.UserRole.MEMBER, user: { id: "usr_2", githubLogin: "dev", name: "Dev", email: "dev@example.com" } }))
    .on(c.RunnerService.method.listRunners, () => ({ runners: [], queue: { waiting: 0 } }))
    .on(c.InsightsService.method.getStats, () => c.stats())
    .on(c.JobService.method.listJobs, () => ({ doneTotal: 0 }))
    .on(c.PipelineService.method.listPipelines, () => ({ defaultPipeline: "coding", pipelines: [{ name: "coding", description: "Code.", steps: [] }] }))
    .on(c.SetupService.method.listRepositories, () => c.listRepositories());
  await openApp("#/insights");

  // The Insights empty state lets a member start a job.
  await eventually(() => expect(document.querySelector("[data-slot=empty-state]")).toBeTruthy());
  expect(document.querySelector('[data-slot=empty-state] a[href="#/new"]'), "member sees New job CTA on empty Insights").toBeTruthy();

  // Runners empty state hides admin-only Tokens link from member.
  await navigate("#/runners");
  await eventually(() => expect(document.querySelector('[data-slot="empty-state"]')).toBeTruthy());
  expect(document.querySelector('a[href="#/settings/tokens"]'), "member must not see admin-only Tokens link on Runners").toBe(null);
  expect(query('[data-slot="empty-state"]').textContent).toMatch(/Ask an admin/);

  // New Job with 0 repos hides admin-only Projects link from member.
  await navigate("#/new");
  await eventually(() => expect(document.querySelector('[data-slot="empty-state"]')).toBeTruthy());
  expect(document.querySelector("form[data-new-job]")).toBe(null);
  expect(document.querySelector('a[href="#/settings/projects"]'), "member must not see admin-only Projects link on New Job").toBe(null);
  expect(query('[data-slot="empty-state"]').textContent).toMatch(/Ask an admin/);
});
