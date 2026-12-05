// Settings: Team and My Account as redesigned on the design system (#32):
// people and sessions in Tables, every change that takes something away asked
// in place first, sessions named by their device, and nothing drawn outside
// the tokens.
import assert from "node:assert/strict";
import { readdir, readFile } from "node:fs/promises";
import test from "node:test";
import React, { act } from "react";
import { JSDOM } from "jsdom";
import { connectFailure, connectRequest, contract } from "./test-fixtures.js";
import { testVite } from "./test-vite.js";

const { GetMeResponseSchema, ListInvitesResponseSchema, ListMembersResponseSchema, ListMySessionsResponseSchema, RegenerateInviteResponseSchema, RevokeInviteResponseSchema, RevokeMySessionResponseSchema, UpdateMemberResponseSchema, UserRole, browserSession, create, reply, teamInvite, teamMember } = await contract();

// answer is a reply to a Connect call: the message of a schema, as the control
// plane sends it.
const answer = (schema, init) => reply(schema, create(schema, init));

// signedInAs is the GetMeResponse the shell hands a page: a GitHub account
// with a role, or a token.
const signedInAs = ({ role = UserRole.ADMIN, user, tokenName }) => create(GetMeResponseSchema, { role, identity: user ? { case: "user", value: user } : { case: "tokenName", value: tokenName } });

async function eventually(check, attempts = 60) {
  for (let i = 0; i < attempts; i++) {
    try { check(); return; } catch (error) { if (i === attempts - 1) throw error; }
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }
}

// mount renders one page in a fresh DOM, its API answered by routes, which
// are keyed by procedure ("TeamService/ListMembers") and take the request's
// message. It records every call that changes something, as the procedure and
// the message it sent.
async function mount(context, file, name, props, routes) {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/settings", pretendToBeVisual: true });
  const previous = new Map();
  for (const global of ["window", "document", "navigator", "HTMLElement", "Event", "KeyboardEvent", "getComputedStyle", "requestAnimationFrame", "cancelAnimationFrame", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(global, Object.getOwnPropertyDescriptor(globalThis, global));
    if (global in dom.window) Object.defineProperty(globalThis, global, { configurable: true, writable: true, value: dom.window[global] });
  }
  const calls = [];
  globalThis.fetch = async (url, options = {}) => {
    const procedure = new URL(String(url), "http://localhost").pathname.replace("/api/jidoka.v1.", "");
    if ((options.method || "GET") !== "GET") calls.push([procedure, connectRequest(url, options)]);
    const route = routes[procedure];
    return route ? route() : connectFailure("not_found", `unexpected ${procedure}`);
  };
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;
  const server = await testVite();
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(document.getElementById("root"));
  context.after(async () => {
    await act(async () => root.unmount());
    dom.window.close();
    for (const [global, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, global, descriptor);
      else delete globalThis[global];
    }
  });
  (await server.ssrLoadModule("/src/settings/use-resource.ts")).clearSettingsCache();
  const Page = (await server.ssrLoadModule(file))[name];
  await act(async () => root.render(React.createElement(Page, { onSignedOut: () => {}, ...props })));
  return { calls };
}

const escape = element => act(async () => element.dispatchEvent(new window.KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
const button = (scope, text) => [...scope.querySelectorAll("button")].find(element => element.textContent === text);
const choose = (select, value) => act(async () => {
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
const teamRoutes = (overrides = {}) => ({
  "TeamService/ListMembers": () => answer(ListMembersResponseSchema, { members }),
  "TeamService/ListInvites": () => answer(ListInvitesResponseSchema, { invites }),
  "TeamService/UpdateMember": () => answer(UpdateMemberResponseSchema, { member: members[1] }),
  "TeamService/RevokeInvite": () => answer(RevokeInviteResponseSchema, {}),
  ...overrides,
});

test("deviceName reads a browser's User-Agent as the browser and the system, and leaves anything else as it is", async () => {
  const server = await testVite();
  const { deviceName, teamLine, accountLine, inviteTarget, displayRole } = await server.ssrLoadModule("/src/settings/people.ts");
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
  for (const [agent, name] of Object.entries(agents)) assert.equal(deviceName(agent), name, agent);

  assert.equal(teamLine(members, invites), "3 members, 1 disabled, 2 invites waiting");
  assert.equal(teamLine(members.slice(0, 1), []), "1 member");
  assert.equal(teamLine([], invites.slice(0, 1)), "No members, 1 invite waiting");
  assert.equal(accountLine(signedInAs({ user: { githubLogin: "boss" } })), "Signed in with GitHub as @boss");
  assert.equal(accountLine(signedInAs({ tokenName: "admin" })), "Signed in with the admin token");
  assert.deepEqual(inviteTarget(invites[0]), { name: "@newdev", kind: "GitHub" });
  assert.deepEqual(inviteTarget(invites[1]), { name: "ann@team.example", kind: "Email" });
  assert.equal(displayRole(UserRole.VIEWER), "Viewer");
});

test("members and invites are Tables, and roles, you and disabled are neutral badges, never a state's colours", { timeout: 30000 }, async context => {
  await mount(context, "/src/settings/team/team-page.tsx", "TeamPage", { me: signedInAs({ user: { id: "usr_1", githubLogin: "boss" } }) }, teamRoutes());
  await eventually(() => assert.ok(document.querySelector('tr[data-member="dev"]')));

  assert.equal(document.querySelector("h1").textContent, "Team");
  assert.equal(document.querySelector("[data-settings-sub]").textContent, "3 members, 1 disabled, 2 invites waiting");
  for (const label of ["Members", "Pending invites"]) assert.ok(document.querySelector(`[data-slot="table"] table[aria-label="${label}"]`), `${label} is a Table`);
  assert.equal(document.querySelector("[data-slot=status-badge]"), null, "nothing on Team is a job state");
  assert.deepEqual([...document.querySelectorAll('tr[data-member="boss"] [data-slot=badge]')].map(badge => badge.textContent), ["You"]);
  assert.deepEqual([...document.querySelectorAll('tr[data-member="ops"] [data-slot=badge]')].map(badge => badge.textContent), ["Disabled"]);
  assert.equal(document.querySelector('tr[data-member="ops"] th').textContent.includes("@ops"), true, "a member with no name goes by their login");
  assert.equal(document.querySelector('tr[data-member="ops"] time'), null, "a member never seen says Never");
  assert.match(document.querySelector('tr[data-member="ops"]').textContent, /Never/);
  assert.deepEqual([...document.querySelectorAll("tr[data-invite] [data-slot=badge]")].map(badge => badge.textContent), ["Admin", "Viewer"]);
  assert.match(document.querySelector('tr[data-invite="inv_2"] th').textContent, /ann@team\.example.*Email/);
  assert.ok(document.querySelector('tr[data-member="ops"] button[aria-label="Re-enable ops"]'), "a disabled member can be re-enabled");
  assert.equal(document.querySelector('tr[data-member="boss"] select').disabled, true, "the last active admin keeps the role");
});

test("changing a role asks first: Escape takes the old role back and the focus to the select, and Change role sends it", { timeout: 30000 }, async context => {
  const { calls } = await mount(context, "/src/settings/team/team-page.tsx", "TeamPage", {}, teamRoutes());
  await eventually(() => assert.ok(document.querySelector('tr[data-member="dev"]')));
  const select = () => document.querySelector('select[aria-label="Role for dev"]');
  const chosen = () => select().selectedOptions[0].textContent;

  await choose(select(), UserRole.ADMIN);
  let question = document.querySelector("[data-confirm-row] [data-slot=confirm-inline]");
  assert.equal(question.getAttribute("aria-label"), "Change the role for dev?");
  assert.match(question.textContent, /Dev becomes an admin/);
  assert.equal(chosen(), "Admin", "the select shows the role asked about");
  assert.equal(document.querySelector("#invite-target-value").disabled, false, "a question about a row leaves the invite form alone");
  assert.equal(document.activeElement.textContent, "Keep", "the focus goes to the way back");
  assert.deepEqual(calls, [], "nothing changes before the answer");

  await escape(question);
  assert.equal(document.querySelector("[data-confirm-row]"), null);
  assert.equal(chosen(), "Member", "Escape takes the old role back");
  assert.equal(document.activeElement, select(), "and the focus back to the select");

  await choose(select(), UserRole.VIEWER);
  question = document.querySelector("[data-confirm-row] [data-slot=confirm-inline]");
  assert.match(question.textContent, /Dev becomes a viewer/);
  await act(async () => button(question, "Change role").click());
  await eventually(() => assert.equal(document.querySelector("[data-confirm-row]"), null));
  assert.deepEqual(calls, [["TeamService/UpdateMember", { id: "usr_2", role: "USER_ROLE_VIEWER" }]]);
});

test("disabling a member and revoking an invite each ask first, and Keep puts the focus back on the button", { timeout: 30000 }, async context => {
  const { calls } = await mount(context, "/src/settings/team/team-page.tsx", "TeamPage", {}, teamRoutes());
  await eventually(() => assert.ok(document.querySelector('tr[data-member="dev"]')));

  const disable = document.querySelector('button[aria-label="Disable dev"]');
  await act(async () => disable.click());
  assert.match(document.querySelector("[data-confirm-row]").textContent, /Dev can no longer sign in/);
  assert.equal(document.querySelector('button[aria-label="Revoke the invite for @newdev"]').disabled, true, "one question at a time");
  await act(async () => button(document.querySelector("[data-confirm-row]"), "Keep").click());
  assert.equal(document.activeElement, document.querySelector('button[aria-label="Disable dev"]'));
  await act(async () => document.querySelector('button[aria-label="Disable dev"]').click());
  await act(async () => button(document.querySelector("[data-confirm-row]"), "Disable member").click());
  await eventually(() => assert.equal(document.querySelector("[data-confirm-row]"), null));

  await act(async () => document.querySelector('button[aria-label="Revoke the invite for @newdev"]').click());
  const question = document.querySelector("[data-confirm-row] [data-slot=confirm-inline]");
  assert.equal(question.getAttribute("aria-label"), "Revoke the invite for @newdev?");
  assert.match(question.textContent, /Its link stops working/);
  await escape(question);
  assert.equal(document.activeElement, document.querySelector('button[aria-label="Revoke the invite for @newdev"]'));
  await act(async () => document.querySelector('button[aria-label="Revoke the invite for @newdev"]').click());
  await act(async () => button(document.querySelector("[data-confirm-row]"), "Revoke invite").click());
  await eventually(() => assert.equal(document.querySelector("[data-confirm-row]"), null));

  assert.deepEqual(calls, [
    ["TeamService/UpdateMember", { id: "usr_2", disabled: true }],
    ["TeamService/RevokeInvite", { id: "inv_1" }],
  ]);
});

test("a new link for an invite replaces the one shown, and a failed one keeps it and says why", { timeout: 30000 }, async context => {
  let fail = false;
  await mount(context, "/src/settings/team/team-page.tsx", "TeamPage", {}, teamRoutes({
    "TeamService/RegenerateInvite": () => (fail
      ? connectFailure("internal", "Couldn’t make a new link. Try again.")
      : answer(RegenerateInviteResponseSchema, { invite: invites[0], inviteUrl: "https://jidoka.example/#/invite#minv_second" })),
  }));
  await eventually(() => assert.ok(document.querySelector('tr[data-invite="inv_1"]')));
  const link = () => document.querySelector('[data-invite-link] input[aria-label="Invite link"]')?.value;
  await act(async () => document.querySelector('button[aria-label="New link for @newdev"]').click());
  await eventually(() => assert.equal(link(), "https://jidoka.example/#/invite#minv_second"));
  assert.match(document.querySelector("[data-invite-link] h3").textContent, /for @newdev/);

  fail = true;
  await act(async () => document.querySelector('button[aria-label="New link for @newdev"]').click());
  await eventually(() => assert.match(document.querySelector("[data-slot=error-banner]")?.textContent || "", /Couldn’t make a new link/));
  assert.equal(link(), "https://jidoka.example/#/invite#minv_second", "the link already shown stays");
});

test("an empty team says how people join, and an empty invite list says what shows there", { timeout: 30000 }, async context => {
  await mount(context, "/src/settings/team/team-page.tsx", "TeamPage", {}, teamRoutes({
    "TeamService/ListMembers": () => answer(ListMembersResponseSchema, { members: [] }),
    "TeamService/ListInvites": () => answer(ListInvitesResponseSchema, { invites: [] }),
  }));
  await eventually(() => assert.ok(document.querySelector("[data-slot=empty-state]")));
  const empty = document.querySelector("[data-slot=empty-state]");
  assert.equal(empty.querySelector("h2").textContent, "No members yet");
  assert.match(empty.textContent, /Invite a teammate above/);
  assert.equal(empty.querySelector("[data-hairline]"), null, "Team has no figure of its own");
  assert.match(document.body.textContent, /No invites are waiting/);
  assert.equal(document.querySelector("table"), null);
});

test("a team that fails to load says why with Retry, and keeps the invite form", { timeout: 30000 }, async context => {
  await mount(context, "/src/settings/team/team-page.tsx", "TeamPage", {}, teamRoutes({
    "TeamService/ListMembers": () => connectFailure("internal", "Couldn’t load the team. Check the database, then retry."),
  }));
  await eventually(() => assert.ok(document.querySelector("[data-slot=error-banner]")));
  assert.match(document.querySelector("[data-slot=error-banner]").textContent, /Couldn’t load the team/);
  assert.ok(button(document.querySelector("[data-slot=error-banner]"), "Retry"));
  assert.ok(document.querySelector("[data-invite-form]"));
  assert.equal(document.querySelector("[data-settings-skeleton]"), null, "an error replaces the skeleton");
});

const sessions = [
  browserSession({ id: "ses_1", userAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 14.5; rv:139.0) Gecko/20100101 Firefox/139.0", ipAddress: "127.0.0.1", createdAt: "2026-11-26T12:00:00Z", lastSeenAt: "2026-11-26T12:00:00Z", current: true }),
  browserSession({ id: "ses_2", userAgent: "Safari on iPhone", ipAddress: "10.0.0.2", createdAt: "2026-11-25T12:00:00Z", lastSeenAt: "2026-11-25T12:00:00Z" }),
];

test("sessions show the device, when each was last seen and where from, and mark this browser", { timeout: 30000 }, async context => {
  await mount(context, "/src/settings/account/account-page.tsx", "AccountPage", { me: signedInAs({ role: UserRole.MEMBER, user: { githubLogin: "dev", name: "Dev", email: "dev@team.example" } }) }, {
    "IdentityService/ListMySessions": () => answer(ListMySessionsResponseSchema, { sessions }),
  });
  await eventually(() => assert.equal(document.querySelectorAll("tr[data-session]").length, 2));
  assert.equal(document.querySelector("[data-settings-sub]").textContent, "Signed in with GitHub as @dev");
  const profile = document.querySelector("[data-account-profile]");
  assert.deepEqual([...profile.querySelectorAll("dt")].map(term => term.textContent), ["Name", "GitHub", "Email", "Role"]);
  assert.equal(profile.querySelector("[data-slot=badge]").textContent, "Member");
  assert.ok(document.querySelector('[data-slot="table"] table[aria-label="Sessions"]'));
  assert.deepEqual([...document.querySelectorAll('table[aria-label="Sessions"] thead th')].map(head => head.textContent.trim()), ["Device", "Last seen", "IP address", "Signed in", "Actions"]);
  const current = document.querySelector('tr[data-session="ses_1"]');
  assert.match(current.querySelector("th").textContent, /^Firefox on macOS/);
  assert.equal(current.querySelector("[data-slot=badge]").textContent, "This browser");
  const lastActive = current.querySelector("td time");
  assert.equal(lastActive.getAttribute("datetime"), "2026-11-26T12:00:00.000Z");
  assert.ok(lastActive.getAttribute("title"), "the full time is in its title");
  assert.match(document.querySelector('tr[data-session="ses_2"]').textContent, /10\.0\.0\.2/);
});

test("signing out this browser warns first, Escape keeps it, and the answer signs you out", { timeout: 30000 }, async context => {
  let signedOut = 0;
  const { calls } = await mount(context, "/src/settings/account/account-page.tsx", "AccountPage", { me: signedInAs({ role: UserRole.ADMIN, tokenName: "admin" }), onSignedOut: () => { signedOut += 1; } }, {
    "IdentityService/ListMySessions": () => answer(ListMySessionsResponseSchema, { sessions }),
    "IdentityService/RevokeMySession": () => answer(RevokeMySessionResponseSchema, {}),
  });
  await eventually(() => assert.equal(document.querySelectorAll("tr[data-session]").length, 2));
  assert.equal(document.querySelector("[data-settings-sub]").textContent, "Signed in with the admin token");

  const signOut = () => document.querySelector('button[aria-label="Sign out Firefox on macOS, this browser"]');
  await act(async () => signOut().click());
  const question = document.querySelector("[data-confirm-row] [data-slot=confirm-inline]");
  assert.equal(question.getAttribute("aria-label"), "Sign out this browser?");
  assert.match(question.textContent, /You will need to sign in again here/);
  assert.equal(document.activeElement.textContent, "Keep");
  assert.deepEqual(calls, []);

  await escape(question);
  assert.equal(document.querySelector("[data-confirm-row]"), null);
  assert.equal(document.activeElement, signOut());

  await act(async () => signOut().click());
  await act(async () => button(document.querySelector("[data-confirm-row]"), "Sign out here").click());
  await eventually(() => assert.equal(signedOut, 1));
  assert.deepEqual(calls, [["IdentityService/RevokeMySession", { id: "ses_1" }]]);
});

test("an account with no sessions says what shows there", { timeout: 30000 }, async context => {
  await mount(context, "/src/settings/account/account-page.tsx", "AccountPage", { me: signedInAs({ role: UserRole.VIEWER, user: { githubLogin: "ops" } }) }, {
    "IdentityService/ListMySessions": () => answer(ListMySessionsResponseSchema, { sessions: [] }),
  });
  await eventually(() => assert.match(document.body.textContent, /No browser is signed in as you/));
  assert.equal(document.querySelector("table"), null);
});

test("sessions that fail to load say why with Retry, and the profile still shows", { timeout: 30000 }, async context => {
  await mount(context, "/src/settings/account/account-page.tsx", "AccountPage", { me: signedInAs({ role: UserRole.VIEWER, user: { githubLogin: "ops" } }) }, {
    "IdentityService/ListMySessions": () => connectFailure("internal", "Couldn’t load your sessions. Check the database, then retry."),
  });
  await eventually(() => assert.ok(document.querySelector("[data-slot=error-banner]")));
  assert.ok(button(document.querySelector("[data-slot=error-banner]"), "Retry"));
  assert.ok(document.querySelector("[data-account-profile]"));
  assert.equal(document.querySelector("[data-settings-skeleton]"), null);
  assert.equal(document.querySelector('table[aria-label="Sessions"]'), null);
});

test("Team and My Account draw on the tokens alone: no legacy class, colour literal or length in their JSX", async () => {
  const folders = ["./settings/team/", "./settings/account/"];
  const files = ["./settings/people.ts", "./settings/confirm-row.tsx", "./settings/table-skeleton.tsx", "./settings/use-confirm.ts"];
  for (const folder of folders) for (const name of await readdir(new URL(folder, import.meta.url))) files.push(folder + name);
  const legacy = /\b(?:pill|data-table|table-scroll|page-note|ticket-meta|form-error|panel|label|skeleton-[\w-]+|team-[\w-]+|session-[\w-]+|account-[\w-]+|role-select|field-control|state-working)\b/;
  for (const file of files) {
    const code = (await readFile(new URL(file, import.meta.url), "utf8")).replace(/\/\/.*$/gm, "").replace(/\{\/\*[\s\S]*?\*\/\}/g, "");
    for (const [, classes] of code.matchAll(/className="([^"]*)"/g)) assert.doesNotMatch(classes, legacy, `${file} uses a legacy class: ${classes}`);
    assert.doesNotMatch(code, /#[0-9a-f]{3,8}\b|\b(?:rgba?|hsla?|oklch)\(/i, `${file} has a colour literal`);
    assert.doesNotMatch(code, /\d(?:px|rem)\b|style=\{/, `${file} has a raw length or an inline style`);
    assert.doesNotMatch(code, /components\/legacy/, `${file} imports a legacy component`);
  }
  const styles = await readFile(new URL("./styles.css", import.meta.url), "utf8");
  assert.doesNotMatch(styles, /\.(?:team-|account-|session-|data-table|role-select|skeleton-(?:team|invite|session|avatar))/, "the screen's styles.css block is gone");
});
