import assert from "node:assert/strict";
import test from "node:test";
import { act } from "react";
import { JSDOM } from "jsdom";
import { testVite } from "./test-vite.js";
import { connectFailure, connectReply, connectRequest, contract, isIdentityCall, isInsightsCall, isJobsCall, isListRunners, isPipelinesCall, isSetupCall, isTeamCall } from "./test-fixtures.js";

const c = await contract();
const github = [c.AuthMethod.GITHUB];

async function eventually(check, attempts = 60) {
  for (let i = 0; i < attempts; i++) {
    try { check(); return; } catch (error) { if (i === attempts - 1) throw error; }
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }
}

async function mountApp(context, { url, fetchImpl }) {
  const dom = new JSDOM('<div id="root"></div>', { url, pretendToBeVisual: true });
  const previous = new Map();
  for (const name of ["window", "document", "navigator", "localStorage", "Event", "MouseEvent", "HTMLElement", "getComputedStyle", "requestAnimationFrame", "cancelAnimationFrame", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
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
  globalThis.IS_REACT_ACT_ENVIRONMENT = false;
  root = (await server.ssrLoadModule("/src/main.tsx")).appRoot;
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;
}

const reply = (status, body) => ({ ok: status < 400, status, json: async () => body });

test("Viewer UI hides write/admin controls, skips the setup, and opens My Account in Settings", { timeout: 30000 }, async context => {
  let fetchedSetup = false;
  await mountApp(context, {
    url: "http://localhost/#/new",
    fetchImpl: async url => {
      if (isIdentityCall(url, "GetAuthStatus")) return c.reply(c.GetAuthStatusResponseSchema, c.authStatus({ methods: github }));
      if (isIdentityCall(url, "GetMe")) return c.reply(c.GetMeResponseSchema, c.me({ role: c.UserRole.VIEWER, user: { id: "usr_1", githubLogin: "obs", name: "Observer", email: "obs@example.com" } }));
      if (isSetupCall(url, "GetSetup")) { fetchedSetup = true; return connectFailure("permission_denied", "forbidden"); }
      if (isListRunners(url)) return connectReply({ runners: [{ name: "old-runner", kind: "local", lastContact: "2026-01-01T00:00:00Z", jobs: [] }], queue: { waiting: 0 } });
      if (isJobsCall(url, "ListJobs")) return connectReply({ doneTotal: 0 });
      if (isIdentityCall(url, "ListMySessions")) return c.reply(c.ListMySessionsResponseSchema, c.create(c.ListMySessionsResponseSchema, { sessions: [c.browserSession({ id: "ses_1", userAgent: "Chrome", ipAddress: "127.0.0.1", createdAt: "2026-11-26T12:00:00Z", lastSeenAt: "2026-11-26T12:00:00Z", current: true })] }));
      return reply(404, { error: `unexpected ${url}` });
    },
  });

  // Viewer visiting #/new is redirected to #/jobs and sees no "New job" button.
  await eventually(() => assert.equal(window.location.hash, "#/jobs"));
  await eventually(() => assert.equal(document.querySelector("h1")?.textContent, "Jobs"));
  assert.equal(fetchedSetup, false, "viewer must not ask for the setup");
  assert.equal(document.querySelector('a[href="#/new"]'), null, "viewer must not see New job or Start one link");
  assert.match(document.querySelector("[data-sidebar-user]")?.textContent || "", /@obs/);

  // Viewer visiting #/runners sees no Remove button on offline runner.
  await act(async () => {
    window.location.hash = "#/runners";
    window.dispatchEvent(new window.HashChangeEvent("hashchange"));
  });
  await eventually(() => assert.equal(document.querySelector("h1")?.textContent, "Runners"));
  assert.equal(document.querySelector('button[aria-label="Remove old-runner"]'), null, "viewer must not see Remove runner");

  // Viewer visiting #/settings lands on My Account and only sees Pipelines + My Account tabs.
  await act(async () => {
    window.location.hash = "#/settings";
    window.dispatchEvent(new window.HashChangeEvent("hashchange"));
  });
  await eventually(() => assert.equal(document.querySelector("h1")?.textContent, "My Account"));
  assert.deepEqual([...document.querySelectorAll("[data-settings-nav] a")].map(a => a.getAttribute("href")), ["#/settings/pipelines", "#/settings/account"]);
  await eventually(() => assert.match(document.querySelector('table[aria-label="Sessions"]')?.textContent || "", /Chrome/));
});

test("Admin Settings -> Team lists members, guards sole admin, and creates one-time fragment invite", { timeout: 30000 }, async context => {
  const members = [
    c.teamMember({ id: "usr_1", role: c.UserRole.ADMIN, githubLogin: "boss", name: "Boss", email: "boss@team.example", lastSeenAt: "2026-11-26T12:00:00Z", createdAt: "2026-11-01T00:00:00Z" }),
    c.teamMember({ id: "usr_2", role: c.UserRole.MEMBER, githubLogin: "dev", name: "Dev", email: "dev@team.example", lastSeenAt: "2026-11-26T11:00:00Z", createdAt: "2026-11-02T00:00:00Z" }),
  ];
  let invites = [];
  const answer = (schema, init) => c.reply(schema, c.create(schema, init));

  await mountApp(context, {
    url: "http://localhost/#/settings/team",
    fetchImpl: async (url, options = {}) => {
      if (isIdentityCall(url, "GetAuthStatus")) return c.reply(c.GetAuthStatusResponseSchema, c.authStatus({ methods: github }));
      if (isIdentityCall(url, "GetMe")) return c.reply(c.GetMeResponseSchema, c.me({ user: { id: "usr_1", githubLogin: "boss", name: "Boss", email: "boss@team.example" } }));
      if (isSetupCall(url, "GetSetup")) return c.reply(c.GetSetupResponseSchema, c.getSetup());
      if (isListRunners(url)) return connectReply({ runners: [], queue: { waiting: 0 } });
      if (isTeamCall(url, "ListMembers")) return answer(c.ListMembersResponseSchema, { members });
      if (isTeamCall(url, "ListInvites")) return answer(c.ListInvitesResponseSchema, { invites });
      if (isTeamCall(url, "CreateInvite")) {
        const body = connectRequest(url, options);
        assert.equal(body.githubLogin, "newdev");
        const inv = c.teamInvite({ id: "inv_1", role: c.UserRole.MEMBER, githubLogin: body.githubLogin, createdBy: "usr_1", expiresAt: "2026-12-03T00:00:00Z", createdAt: "2026-11-26T12:00:00Z" });
        invites = [inv];
        return answer(c.CreateInviteResponseSchema, { invite: inv, inviteUrl: "https://jidoka.example.com/#/invite#minv_onetime" });
      }
      return reply(404, { error: `unexpected ${url}` });
    },
  });

  await eventually(() => assert.equal(document.querySelector("h1")?.textContent, "Team"));
  await eventually(() => assert.ok(document.querySelector('tr[data-member="boss"]')));
  // Sole admin role dropdown and Disable button are disabled.
  assert.equal(document.querySelector('select[aria-label="Role for boss"]').disabled, true);
  assert.equal(document.querySelector('select[aria-label="Role for dev"]').disabled, false);
  assert.equal(document.querySelector('button[aria-label="Disable boss"]').disabled, true);
  assert.equal(document.querySelector('button[aria-label="Disable dev"]').disabled, false);

  // Create invite and check one-time fragment banner.
  const input = document.querySelector("#invite-target-value");
  const setter = Object.getOwnPropertyDescriptor(Object.getPrototypeOf(input), "value").set;
  await act(async () => {
    setter.call(input, "newdev");
    input.dispatchEvent(new window.Event("input", { bubbles: true }));
  });
  await act(async () => {
    document.querySelector("[data-invite-form] button[type='submit']").click();
  });
  await eventually(() => assert.match(document.querySelector('[data-invite-link] input[aria-label="Invite link"]')?.value || "", /#\/invite#minv_onetime/));
  await eventually(() => assert.ok(document.querySelector('tr[data-invite="inv_1"]')));
});

test("Member UI passes role through App to Day-1 empty states on Dashboard, Jobs, Runners, and New Job", { timeout: 30000 }, async context => {
  await mountApp(context, {
    url: "http://localhost/#/dashboard",
    fetchImpl: async url => {
      if (isIdentityCall(url, "GetAuthStatus")) return c.reply(c.GetAuthStatusResponseSchema, c.authStatus({ methods: github }));
      if (isIdentityCall(url, "GetMe")) return c.reply(c.GetMeResponseSchema, c.me({ role: c.UserRole.MEMBER, user: { id: "usr_2", githubLogin: "dev", name: "Dev", email: "dev@example.com" } }));
      if (isListRunners(url)) return connectReply({ runners: [], queue: { waiting: 0 } });
      if (isInsightsCall(url, "GetStats")) return c.reply(c.GetStatsResponseSchema, c.stats());
      if (isJobsCall(url, "ListJobs")) return connectReply({ doneTotal: 0 });
      if (isPipelinesCall(url, "ListPipelines")) return connectReply({ defaultPipeline: "coding", pipelines: [{ name: "coding", description: "Code.", steps: [] }] });
      if (isSetupCall(url, "ListRepositories")) return c.reply(c.ListRepositoriesResponseSchema, c.listRepositories());
      return reply(404, { error: `unexpected ${url}` });
    },
  });

  // Dashboard empty state lets member start a job.
  await eventually(() => assert.ok(document.querySelector("[data-slot=empty-state]")));
  assert.ok(document.querySelector('[data-slot=empty-state] a[href="#/new"]'), "member sees New job CTA on empty Dashboard");

  // Runners empty state hides admin-only Tokens link from member.
  await act(async () => {
    window.location.hash = "#/runners";
    window.dispatchEvent(new window.HashChangeEvent("hashchange"));
  });
  await eventually(() => assert.ok(document.querySelector('[data-slot="empty-state"]')));
  assert.equal(document.querySelector('a[href="#/settings/tokens"]'), null, "member must not see admin-only Tokens link on Runners");
  assert.match(document.querySelector('[data-slot="empty-state"]').textContent, /Ask an admin/);

  // New Job with 0 repos hides admin-only Projects link from member.
  await act(async () => {
    window.location.hash = "#/new";
    window.dispatchEvent(new window.HashChangeEvent("hashchange"));
  });
  await eventually(() => assert.ok(document.querySelector('[data-slot="empty-state"]')));
  assert.equal(document.querySelector("form[data-new-job]"), null);
  assert.equal(document.querySelector('a[href="#/settings/projects"]'), null, "member must not see admin-only Projects link on New Job");
  assert.match(document.querySelector('[data-slot="empty-state"]').textContent, /Ask an admin/);
});
