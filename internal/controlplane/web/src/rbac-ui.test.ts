import { expect, test, type TestContext } from "vitest";
import { act } from "react";
import { JSDOM } from "jsdom";
import type { DescMessage, JsonValue, MessageInitShape } from "@bufbuild/protobuf";
import type { Root } from "react-dom/client";
import { connectFailure, connectReply, connectRequest, isIdentityCall, isInsightsCall, isJobsCall, isListRunners, isPipelinesCall, isSetupCall, isTeamCall } from "./test-fixtures";

import * as c from "./test-fixtures";
import { query, queryAll } from "./test-dom";
const github = [c.AuthMethod.GITHUB];

async function eventually(check: () => void, attempts = 60) {
  for (let i = 0; i < attempts; i++) {
    try { check(); return; } catch (error) { if (i === attempts - 1) throw error; }
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }
}

async function mountApp(context: TestContext, { url, fetchImpl }: { url: string; fetchImpl: typeof fetch }) {
  const dom = new JSDOM('<div id="root"></div>', { url, pretendToBeVisual: true });
  const previous = new Map<string, PropertyDescriptor | undefined>();
  for (const name of ["window", "document", "navigator", "localStorage", "Event", "MouseEvent", "HTMLElement", "getComputedStyle", "requestAnimationFrame", "cancelAnimationFrame", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    if (name in dom.window) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: dom.window[name] });
  }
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

const reply = (status: number, body: JsonValue) => Response.json(body, { status });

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
  await eventually(() => expect(window.location.hash).toBe("#/jobs"));
  await eventually(() => expect(document.querySelector("h1")?.textContent).toBe("Jobs"));
  expect(fetchedSetup, "viewer must not ask for the setup").toBe(false);
  expect(document.querySelector('a[href="#/new"]'), "viewer must not see New job or Start one link").toBe(null);
  expect(document.querySelector("[data-sidebar-user]")?.textContent || "").toMatch(/@obs/);

  // Viewer visiting #/runners sees no Remove button on offline runner.
  await act(async () => {
    window.location.hash = "#/runners";
    window.dispatchEvent(new window.HashChangeEvent("hashchange"));
  });
  await eventually(() => expect(document.querySelector("h1")?.textContent).toBe("Runners"));
  expect(document.querySelector('button[aria-label="Remove old-runner"]'), "viewer must not see Remove runner").toBe(null);

  // Viewer visiting #/settings lands on My Account and only sees Pipelines + My Account tabs.
  await act(async () => {
    window.location.hash = "#/settings";
    window.dispatchEvent(new window.HashChangeEvent("hashchange"));
  });
  await eventually(() => expect(document.querySelector("h1")?.textContent).toBe("My Account"));
  expect(queryAll("[data-settings-nav] a").map(a => a.getAttribute("href"))).toStrictEqual(["#/settings/pipelines", "#/settings/account"]);
  await eventually(() => expect(document.querySelector('table[aria-label="Sessions"]')?.textContent || "").toMatch(/Chrome/));
});

test("Admin Settings -> Team lists members, guards sole admin, and creates one-time fragment invite", { timeout: 30000 }, async context => {
  const members = [
    c.teamMember({ id: "usr_1", role: c.UserRole.ADMIN, githubLogin: "boss", name: "Boss", email: "boss@team.example", lastSeenAt: "2026-11-26T12:00:00Z", createdAt: "2026-11-01T00:00:00Z" }),
    c.teamMember({ id: "usr_2", role: c.UserRole.MEMBER, githubLogin: "dev", name: "Dev", email: "dev@team.example", lastSeenAt: "2026-11-26T11:00:00Z", createdAt: "2026-11-02T00:00:00Z" }),
  ];
  let invites: c.Invite[] = [];
  const answer = <S extends DescMessage>(schema: S, init: MessageInitShape<S>) => c.reply(schema, c.create(schema, init));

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
        const body = connectRequest<{ githubLogin: string }>(url, options);
        expect(body.githubLogin).toBe("newdev");
        const inv = c.teamInvite({ id: "inv_1", role: c.UserRole.MEMBER, githubLogin: body.githubLogin, createdBy: "usr_1", expiresAt: "2026-12-03T00:00:00Z", createdAt: "2026-11-26T12:00:00Z" });
        invites = [inv];
        return answer(c.CreateInviteResponseSchema, { invite: inv, inviteUrl: "https://jidoka.example.com/#/invite#minv_onetime" });
      }
      return reply(404, { error: `unexpected ${url}` });
    },
  });

  await eventually(() => expect(document.querySelector("h1")?.textContent).toBe("Team"));
  await eventually(() => expect(document.querySelector('tr[data-member="boss"]')).toBeTruthy());
  // Sole admin role dropdown and Disable button are disabled.
  expect(query<HTMLSelectElement>('select[aria-label="Role for boss"]').disabled).toBe(true);
  expect(query<HTMLSelectElement>('select[aria-label="Role for dev"]').disabled).toBe(false);
  expect(query<HTMLButtonElement>('button[aria-label="Disable boss"]').disabled).toBe(true);
  expect(query<HTMLButtonElement>('button[aria-label="Disable dev"]').disabled).toBe(false);

  // Create invite and check one-time fragment banner.
  const input = query<HTMLInputElement>("#invite-target-value");
  const setter = Object.getOwnPropertyDescriptor(Object.getPrototypeOf(input), "value")?.set;
  if (!setter) throw new Error("the input has no value setter");
  await act(async () => {
    setter.call(input, "newdev");
    input.dispatchEvent(new window.Event("input", { bubbles: true }));
  });
  await act(async () => {
    query("[data-invite-form] button[type='submit']").click();
  });
  await eventually(() => expect(document.querySelector<HTMLInputElement>('[data-invite-link] input[aria-label="Invite link"]')?.value || "").toMatch(/#\/invite#minv_onetime/));
  await eventually(() => expect(document.querySelector('tr[data-invite="inv_1"]')).toBeTruthy());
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
  await eventually(() => expect(document.querySelector("[data-slot=empty-state]")).toBeTruthy());
  expect(document.querySelector('[data-slot=empty-state] a[href="#/new"]'), "member sees New job CTA on empty Dashboard").toBeTruthy();

  // Runners empty state hides admin-only Tokens link from member.
  await act(async () => {
    window.location.hash = "#/runners";
    window.dispatchEvent(new window.HashChangeEvent("hashchange"));
  });
  await eventually(() => expect(document.querySelector('[data-slot="empty-state"]')).toBeTruthy());
  expect(document.querySelector('a[href="#/settings/tokens"]'), "member must not see admin-only Tokens link on Runners").toBe(null);
  expect(query('[data-slot="empty-state"]').textContent).toMatch(/Ask an admin/);

  // New Job with 0 repos hides admin-only Projects link from member.
  await act(async () => {
    window.location.hash = "#/new";
    window.dispatchEvent(new window.HashChangeEvent("hashchange"));
  });
  await eventually(() => expect(document.querySelector('[data-slot="empty-state"]')).toBeTruthy());
  expect(document.querySelector("form[data-new-job]")).toBe(null);
  expect(document.querySelector('a[href="#/settings/projects"]'), "member must not see admin-only Projects link on New Job").toBe(null);
  expect(query('[data-slot="empty-state"]').textContent).toMatch(/Ask an admin/);
});
