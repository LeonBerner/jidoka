// Settings: Team and My Account as redesigned on the design system (#32):
// people and sessions in Tables, every change that takes something away asked
// in place first, sessions named by their device, and nothing drawn outside
// the tokens.
import { readdir, readFile } from "node:fs/promises";
import { expect, test, type TestContext } from "vitest";
import React, { act, type ComponentProps, type ComponentType } from "react";
import { JSDOM } from "jsdom";
import type { DescMessage, JsonObject, MessageInitShape } from "@bufbuild/protobuf";
import type { TeamPage } from "@/settings/team/team-page";
import { browserSession, connectFailure, connectRequest, create, GetMeResponseSchema, ListInvitesResponseSchema, ListMembersResponseSchema, ListMySessionsResponseSchema, ProfileSchema, RegenerateInviteResponseSchema, reply, RevokeInviteResponseSchema, RevokeMySessionResponseSchema, teamInvite, teamMember, UpdateMemberResponseSchema, UserRole } from "./test-fixtures";
import { srcDir } from "./test-files";
import { query, queryAll } from "./test-dom";


type Routes = Record<string, () => Response>;

// answer is a reply to a Connect call: the message of a schema, as the control
// plane sends it.
const answer = <S extends DescMessage>(schema: S, init: MessageInitShape<S>) => reply(schema, create(schema, init));

// signedInAs is the GetMeResponse the shell hands a page: a GitHub account
// with a role, or a token.
const signedInAs = ({ role = UserRole.ADMIN, user, tokenName }: { role?: UserRole; user?: MessageInitShape<typeof ProfileSchema>; tokenName?: string }) => create(GetMeResponseSchema, { role, identity: user ? { case: "user", value: user } : { case: "tokenName", value: tokenName ?? "" } });

async function eventually(check: () => void, attempts = 60) {
  for (let i = 0; i < attempts; i++) {
    try { check(); return; } catch (error) { if (i === attempts - 1) throw error; }
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }
}

// mount renders one page in a fresh DOM, its API answered by routes, which
// are keyed by procedure ("TeamService/ListMembers") and take the request's
// message. It records every call that changes something, as the procedure and
// the message it sent.
async function mount(context: TestContext, loadPage: () => Promise<ComponentType<ComponentProps<typeof TeamPage>>>, props: ComponentProps<typeof TeamPage>, routes: Routes) {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/settings", pretendToBeVisual: true });
  const previous = new Map<string, PropertyDescriptor | undefined>();
  for (const global of ["window", "document", "navigator", "HTMLElement", "Event", "KeyboardEvent", "getComputedStyle", "requestAnimationFrame", "cancelAnimationFrame", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(global, Object.getOwnPropertyDescriptor(globalThis, global));
    if (global in dom.window) Object.defineProperty(globalThis, global, { configurable: true, writable: true, value: dom.window[global] });
  }
  const calls: [string, JsonObject][] = [];
  globalThis.fetch = async (url, options = {}) => {
    const procedure = new URL(String(url), "http://localhost").pathname.replace("/api/jidoka.v1.", "");
    if ((options.method || "GET") !== "GET") calls.push([procedure, connectRequest(url, options)]);
    const route = routes[procedure];
    return route ? route() : connectFailure("not_found", `unexpected ${procedure}`);
  };
  Reflect.set(globalThis, "IS_REACT_ACT_ENVIRONMENT", true);
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(query("#root"));
  context.onTestFinished(async () => {
    await act(async () => root.unmount());
    dom.window.close();
    for (const [global, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, global, descriptor);
      else Reflect.deleteProperty(globalThis, global);
    }
  });
  (await (await import("@/settings/use-resource"))).clearSettingsCache();
  const Page = await loadPage();
  await act(async () => root.render(React.createElement(Page, { onSignedOut: () => {}, ...props })));
  return { calls };
}

const escape = (element: Element) => act(async () => element.dispatchEvent(new window.KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
const button = (scope: ParentNode, text: string) => {
  const found = queryAll<HTMLButtonElement>("button", scope).find(element => element.textContent === text);
  if (!found) throw new Error(`no button says ${text}`);
  return found;
};
const active = () => {
  if (!document.activeElement) throw new Error("nothing has focus");
  return document.activeElement;
};
const choose = (select: HTMLSelectElement, value: string | number) => act(async () => {
  select.value = String(value);
  select.dispatchEvent(new window.Event("change", { bubbles: true }));
});

const members = [
  teamMember({ id: "usr_1", role: UserRole.ADMIN, githubLogin: "boss", name: "Boss", email: "boss@team.example", lastSeenAt: "2026-11-26T12:00:00Z" }),
  teamMember({ id: "usr_2", role: UserRole.MEMBER, githubLogin: "dev", name: "Dev", email: "dev@team.example", lastSeenAt: "2026-11-26T11:00:00Z" }),
  teamMember({ id: "usr_3", role: UserRole.VIEWER, githubLogin: "ops", disabledAt: "2026-11-20T00:00:00Z" }),
];
const invites = [
  teamInvite({ id: "inv_1", role: UserRole.ADMIN, githubLogin: "newdev", expiresAt: "2026-12-03T00:00:00Z" }),
  teamInvite({ id: "inv_2", role: UserRole.VIEWER, email: "ann@team.example", expiresAt: "2026-12-04T00:00:00Z" }),
];
const teamRoutes = (overrides: Routes = {}) => ({
  "TeamService/ListMembers": () => answer(ListMembersResponseSchema, { members }),
  "TeamService/ListInvites": () => answer(ListInvitesResponseSchema, { invites }),
  "TeamService/UpdateMember": () => answer(UpdateMemberResponseSchema, { member: members[1] }),
  "TeamService/RevokeInvite": () => answer(RevokeInviteResponseSchema, {}),
  ...overrides,
});

test("deviceName reads a browser's User-Agent as the browser and the system, and leaves anything else as it is", async () => {
  const { deviceName, teamLine, accountLine, inviteTarget, displayRole } = await (await import("@/settings/people"));
  const agents = {
    "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/137.0.0.0 Safari/537.36": "Chrome on macOS",
    "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/137.0.0.0 Safari/537.36 Edg/137.0.0.0": "Edge on Windows",
    "Mozilla/5.0 (Macintosh; Intel Mac OS X 14.5; rv:139.0) Gecko/20100101 Firefox/139.0": "Firefox on macOS",
    "Mozilla/5.0 (iPhone; CPU iPhone OS 18_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.5 Mobile/15E148 Safari/604.1": "Safari on iPhone",
    "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/137.0.0.0 Mobile Safari/537.36": "Chrome on Android",
    "Mozilla/5.0 (X11; Linux x86_64; rv:139.0) Gecko/20100101 Firefox/139.0": "Firefox on Linux",
    "Firefox 139 on macOS": "Firefox 139 on macOS",
    "curl/8.7.1": "curl/8.7.1",
    "": "Unknown browser",
  };
  for (const [agent, name] of Object.entries(agents)) expect(deviceName(agent), agent).toBe(name);

  expect(teamLine(members, invites)).toBe("3 members, 1 disabled, 2 invites waiting");
  expect(teamLine(members.slice(0, 1), [])).toBe("1 member");
  expect(teamLine([], invites.slice(0, 1))).toBe("No members, 1 invite waiting");
  expect(accountLine(signedInAs({ user: { githubLogin: "boss" } }))).toBe("Signed in with GitHub as @boss");
  expect(accountLine(signedInAs({ tokenName: "admin" }))).toBe("Signed in with the admin token");
  expect(inviteTarget(invites[0])).toStrictEqual({ name: "@newdev", kind: "GitHub" });
  expect(inviteTarget(invites[1])).toStrictEqual({ name: "ann@team.example", kind: "Email" });
  expect(displayRole(UserRole.VIEWER)).toBe("Viewer");
});

test("members and invites are Tables, and roles, you and disabled are neutral badges, never a state's colours", { timeout: 30000 }, async context => {
  await mount(context, async () => (await import("@/settings/team/team-page")).TeamPage, { me: signedInAs({ user: { id: "usr_1", githubLogin: "boss" } }) }, teamRoutes());
  await eventually(() => expect(document.querySelector('tr[data-member="dev"]')).toBeTruthy());

  expect(query("h1").textContent).toBe("Team");
  expect(query("[data-settings-sub]").textContent).toBe("3 members, 1 disabled, 2 invites waiting");
  for (const label of ["Members", "Pending invites"]) expect(document.querySelector(`[data-slot="table"] table[aria-label="${label}"]`), `${label} is a Table`).toBeTruthy();
  expect(document.querySelector("[data-slot=status-badge]"), "nothing on Team is a job state").toBe(null);
  expect(queryAll('tr[data-member="boss"] [data-slot=badge]').map(badge => badge.textContent)).toStrictEqual(["You"]);
  expect(queryAll('tr[data-member="ops"] [data-slot=badge]').map(badge => badge.textContent)).toStrictEqual(["Disabled"]);
  expect(query('tr[data-member="ops"] th').textContent.includes("@ops"), "a member with no name goes by their login").toBe(true);
  expect(document.querySelector('tr[data-member="ops"] time'), "a member never seen says Never").toBe(null);
  expect(query('tr[data-member="ops"]').textContent).toMatch(/Never/);
  expect(queryAll("tr[data-invite] [data-slot=badge]").map(badge => badge.textContent)).toStrictEqual(["Admin", "Viewer"]);
  expect(query('tr[data-invite="inv_2"] th').textContent).toMatch(/ann@team\.example.*Email/);
  expect(document.querySelector('tr[data-member="ops"] button[aria-label="Re-enable ops"]'), "a disabled member can be re-enabled").toBeTruthy();
  expect(query<HTMLSelectElement>('tr[data-member="boss"] select').disabled, "the last active admin keeps the role").toBe(true);
});

test("changing a role asks first: Escape takes the old role back and the focus to the select, and Change role sends it", { timeout: 30000 }, async context => {
  const { calls } = await mount(context, async () => (await import("@/settings/team/team-page")).TeamPage, {}, teamRoutes());
  await eventually(() => expect(document.querySelector('tr[data-member="dev"]')).toBeTruthy());
  const select = () => query<HTMLSelectElement>('select[aria-label="Role for dev"]');
  const chosen = () => select().selectedOptions[0].textContent;

  await choose(select(), UserRole.ADMIN);
  let question = query("[data-confirm-row] [data-slot=confirm-inline]");
  expect(question.getAttribute("aria-label")).toBe("Change the role for dev?");
  expect(question.textContent).toMatch(/Dev becomes an admin/);
  expect(chosen(), "the select shows the role asked about").toBe("Admin");
  expect(query<HTMLInputElement>("#invite-target-value").disabled, "a question about a row leaves the invite form alone").toBe(false);
  expect(active().textContent, "the focus goes to the way back").toBe("Keep");
  expect(calls, "nothing changes before the answer").toStrictEqual([]);

  await escape(question);
  expect(document.querySelector("[data-confirm-row]")).toBe(null);
  expect(chosen(), "Escape takes the old role back").toBe("Member");
  expect(document.activeElement, "and the focus back to the select").toBe(select());

  await choose(select(), UserRole.VIEWER);
  question = query("[data-confirm-row] [data-slot=confirm-inline]");
  expect(question.textContent).toMatch(/Dev becomes a viewer/);
  await act(async () => button(question, "Change role").click());
  await eventually(() => expect(document.querySelector("[data-confirm-row]")).toBe(null));
  expect(calls).toStrictEqual([["TeamService/UpdateMember", { id: "usr_2", role: "USER_ROLE_VIEWER" }]]);
});

test("disabling a member and revoking an invite each ask first, and Keep puts the focus back on the button", { timeout: 30000 }, async context => {
  const { calls } = await mount(context, async () => (await import("@/settings/team/team-page")).TeamPage, {}, teamRoutes());
  await eventually(() => expect(document.querySelector('tr[data-member="dev"]')).toBeTruthy());

  const disable = query('button[aria-label="Disable dev"]');
  await act(async () => disable.click());
  expect(query("[data-confirm-row]").textContent).toMatch(/Dev can no longer sign in/);
  expect(query<HTMLButtonElement>('button[aria-label="Revoke the invite for @newdev"]').disabled, "one question at a time").toBe(true);
  await act(async () => button(query("[data-confirm-row]"), "Keep").click());
  expect(document.activeElement).toBe(document.querySelector('button[aria-label="Disable dev"]'));
  await act(async () => query('button[aria-label="Disable dev"]').click());
  await act(async () => button(query("[data-confirm-row]"), "Disable member").click());
  await eventually(() => expect(document.querySelector("[data-confirm-row]")).toBe(null));

  await act(async () => query('button[aria-label="Revoke the invite for @newdev"]').click());
  const question = query("[data-confirm-row] [data-slot=confirm-inline]");
  expect(question.getAttribute("aria-label")).toBe("Revoke the invite for @newdev?");
  expect(question.textContent).toMatch(/Its link stops working/);
  await escape(question);
  expect(document.activeElement).toBe(document.querySelector('button[aria-label="Revoke the invite for @newdev"]'));
  await act(async () => query('button[aria-label="Revoke the invite for @newdev"]').click());
  await act(async () => button(query("[data-confirm-row]"), "Revoke invite").click());
  await eventually(() => expect(document.querySelector("[data-confirm-row]")).toBe(null));

  expect(calls).toStrictEqual([
    ["TeamService/UpdateMember", { id: "usr_2", disabled: true }],
    ["TeamService/RevokeInvite", { id: "inv_1" }],
  ]);
});

test("a new link for an invite replaces the one shown, and a failed one keeps it and says why", { timeout: 30000 }, async context => {
  let fail = false;
  await mount(context, async () => (await import("@/settings/team/team-page")).TeamPage, {}, teamRoutes({
    "TeamService/RegenerateInvite": () => (fail
      ? connectFailure("internal", "Couldn’t make a new link. Try again.")
      : answer(RegenerateInviteResponseSchema, { invite: invites[0], inviteUrl: "https://jidoka.example/#/invite#minv_second" })),
  }));
  await eventually(() => expect(document.querySelector('tr[data-invite="inv_1"]')).toBeTruthy());
  const link = () => document.querySelector<HTMLInputElement>('[data-invite-link] input[aria-label="Invite link"]')?.value;
  await act(async () => query('button[aria-label="New link for @newdev"]').click());
  await eventually(() => expect(link()).toBe("https://jidoka.example/#/invite#minv_second"));
  expect(query("[data-invite-link] h3").textContent).toMatch(/for @newdev/);

  fail = true;
  await act(async () => query('button[aria-label="New link for @newdev"]').click());
  await eventually(() => expect(document.querySelector("[data-slot=error-banner]")?.textContent || "").toMatch(/Couldn’t make a new link/));
  expect(link(), "the link already shown stays").toBe("https://jidoka.example/#/invite#minv_second");
});

test("an empty team says how people join, and an empty invite list says what shows there", { timeout: 30000 }, async context => {
  await mount(context, async () => (await import("@/settings/team/team-page")).TeamPage, {}, teamRoutes({
    "TeamService/ListMembers": () => answer(ListMembersResponseSchema, { members: [] }),
    "TeamService/ListInvites": () => answer(ListInvitesResponseSchema, { invites: [] }),
  }));
  await eventually(() => expect(document.querySelector("[data-slot=empty-state]")).toBeTruthy());
  const empty = query("[data-slot=empty-state]");
  expect(query("h2", empty).textContent).toBe("No members yet");
  expect(empty.textContent).toMatch(/Invite a teammate above/);
  expect(empty.querySelector("[data-hairline]"), "Team has no figure of its own").toBe(null);
  expect(document.body.textContent).toMatch(/No invites are waiting/);
  expect(document.querySelector("table")).toBe(null);
});

test("a team that fails to load says why with Retry, and keeps the invite form", { timeout: 30000 }, async context => {
  await mount(context, async () => (await import("@/settings/team/team-page")).TeamPage, {}, teamRoutes({
    "TeamService/ListMembers": () => connectFailure("internal", "Couldn’t load the team. Check the database, then retry."),
  }));
  await eventually(() => expect(document.querySelector("[data-slot=error-banner]")).toBeTruthy());
  expect(query("[data-slot=error-banner]").textContent).toMatch(/Couldn’t load the team/);
  expect(button(query("[data-slot=error-banner]"), "Retry")).toBeTruthy();
  expect(document.querySelector("[data-invite-form]")).toBeTruthy();
  expect(document.querySelector("[data-settings-skeleton]"), "an error replaces the skeleton").toBe(null);
});

const sessions = [
  browserSession({ id: "ses_1", userAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 14.5; rv:139.0) Gecko/20100101 Firefox/139.0", ipAddress: "127.0.0.1", createdAt: "2026-11-26T12:00:00Z", lastSeenAt: "2026-11-26T12:00:00Z", current: true }),
  browserSession({ id: "ses_2", userAgent: "Safari on iPhone", ipAddress: "10.0.0.2", createdAt: "2026-11-25T12:00:00Z", lastSeenAt: "2026-11-25T12:00:00Z" }),
];

test("sessions show the device, when each was last seen and where from, and mark this browser", { timeout: 30000 }, async context => {
  await mount(context, async () => (await import("@/settings/account/account-page")).AccountPage, { me: signedInAs({ role: UserRole.MEMBER, user: { githubLogin: "dev", name: "Dev", email: "dev@team.example" } }) }, {
    "IdentityService/ListMySessions": () => answer(ListMySessionsResponseSchema, { sessions }),
  });
  await eventually(() => expect(document.querySelectorAll("tr[data-session]").length).toBe(2));
  expect(query("[data-settings-sub]").textContent).toBe("Signed in with GitHub as @dev");
  const profile = query("[data-account-profile]");
  expect(queryAll("dt", profile).map(term => term.textContent)).toStrictEqual(["Name", "GitHub", "Email", "Role"]);
  expect(query("[data-slot=badge]", profile).textContent).toBe("Member");
  expect(document.querySelector('[data-slot="table"] table[aria-label="Sessions"]')).toBeTruthy();
  expect(queryAll('table[aria-label="Sessions"] thead th').map(head => head.textContent.trim())).toStrictEqual(["Device", "Last seen", "IP address", "Signed in", "Actions"]);
  const current = query('tr[data-session="ses_1"]');
  expect(query("th", current).textContent).toMatch(/^Firefox on macOS/);
  expect(query("[data-slot=badge]", current).textContent).toBe("This browser");
  const lastActive = query("td time", current);
  expect(lastActive.getAttribute("datetime")).toBe("2026-11-26T12:00:00.000Z");
  expect(lastActive.getAttribute("title"), "the full time is in its title").toBeTruthy();
  expect(query('tr[data-session="ses_2"]').textContent).toMatch(/10\.0\.0\.2/);
});

test("signing out this browser warns first, Escape keeps it, and the answer signs you out", { timeout: 30000 }, async context => {
  let signedOut = 0;
  const { calls } = await mount(context, async () => (await import("@/settings/account/account-page")).AccountPage, { me: signedInAs({ role: UserRole.ADMIN, tokenName: "admin" }), onSignedOut: () => { signedOut += 1; } }, {
    "IdentityService/ListMySessions": () => answer(ListMySessionsResponseSchema, { sessions }),
    "IdentityService/RevokeMySession": () => answer(RevokeMySessionResponseSchema, {}),
  });
  await eventually(() => expect(document.querySelectorAll("tr[data-session]").length).toBe(2));
  expect(query("[data-settings-sub]").textContent).toBe("Signed in with the admin token");

  const signOut = () => query('button[aria-label="Sign out Firefox on macOS, this browser"]');
  await act(async () => signOut().click());
  const question = query("[data-confirm-row] [data-slot=confirm-inline]");
  expect(question.getAttribute("aria-label")).toBe("Sign out this browser?");
  expect(question.textContent).toMatch(/You will need to sign in again here/);
  expect(active().textContent).toBe("Keep");
  expect(calls).toStrictEqual([]);

  await escape(question);
  expect(document.querySelector("[data-confirm-row]")).toBe(null);
  expect(document.activeElement).toBe(signOut());

  await act(async () => signOut().click());
  await act(async () => button(query("[data-confirm-row]"), "Sign out here").click());
  await eventually(() => expect(signedOut).toBe(1));
  expect(calls).toStrictEqual([["IdentityService/RevokeMySession", { id: "ses_1" }]]);
});

test("an account with no sessions says what shows there", { timeout: 30000 }, async context => {
  await mount(context, async () => (await import("@/settings/account/account-page")).AccountPage, { me: signedInAs({ role: UserRole.VIEWER, user: { githubLogin: "ops" } }) }, {
    "IdentityService/ListMySessions": () => answer(ListMySessionsResponseSchema, { sessions: [] }),
  });
  await eventually(() => expect(document.body.textContent).toMatch(/No browser is signed in as you/));
  expect(document.querySelector("table")).toBe(null);
});

test("sessions that fail to load say why with Retry, and the profile still shows", { timeout: 30000 }, async context => {
  await mount(context, async () => (await import("@/settings/account/account-page")).AccountPage, { me: signedInAs({ role: UserRole.VIEWER, user: { githubLogin: "ops" } }) }, {
    "IdentityService/ListMySessions": () => connectFailure("internal", "Couldn’t load your sessions. Check the database, then retry."),
  });
  await eventually(() => expect(document.querySelector("[data-slot=error-banner]")).toBeTruthy());
  expect(button(query("[data-slot=error-banner]"), "Retry")).toBeTruthy();
  expect(document.querySelector("[data-account-profile]")).toBeTruthy();
  expect(document.querySelector("[data-settings-skeleton]")).toBe(null);
  expect(document.querySelector('table[aria-label="Sessions"]')).toBe(null);
});

test("Team and My Account draw on the tokens alone: no legacy class, colour literal or length in their JSX", async () => {
  const folders = ["./settings/team/", "./settings/account/"];
  const files = ["./settings/people.ts", "./settings/confirm-row.tsx", "./settings/table-skeleton.tsx", "./settings/use-confirm.ts"];
  for (const folder of folders) for (const name of await readdir(new URL(folder, srcDir))) files.push(folder + name);
  const legacy = /\b(?:pill|data-table|table-scroll|page-note|ticket-meta|form-error|panel|label|skeleton-[\w-]+|team-[\w-]+|session-[\w-]+|account-[\w-]+|role-select|field-control|state-working)\b/;
  for (const file of files) {
    const code = (await readFile(new URL(file, srcDir), "utf8")).replace(/\/\/.*$/gm, "").replace(/\{\/\*[\s\S]*?\*\/\}/g, "");
    for (const [, classes] of code.matchAll(/className="([^"]*)"/g)) expect(classes, `${file} uses a legacy class: ${classes}`).not.toMatch(legacy);
    expect(code, `${file} has a colour literal`).not.toMatch(/#[0-9a-f]{3,8}\b|\b(?:rgba?|hsla?|oklch)\(/i);
    expect(code, `${file} has a raw length or an inline style`).not.toMatch(/\d(?:px|rem)\b|style=\{/);
    expect(code, `${file} imports a legacy component`).not.toMatch(/components\/legacy/);
  }
  const styles = await readFile(new URL("./styles.css", srcDir), "utf8");
  expect(styles, "the screen's styles.css block is gone").not.toMatch(/\.(?:team-|account-|session-|data-table|role-select|skeleton-(?:team|invite|session|avatar))/);
});
