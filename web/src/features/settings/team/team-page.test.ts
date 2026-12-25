import { expect, test, onTestFinished } from "vitest";
import React from "react";
import type { MessageInitShape } from "@bufbuild/protobuf";
import { AccountPage } from "../account/account-page";
import { accountLine, deviceName, displayRole, inviteTarget, teamLine } from "../people";
import { TeamPage } from "./team-page";
import * as c from "@/testing/fixtures";
import { AuthMethod, browserSession, create, GetMeResponseSchema, IdentityService, ProfileSchema, TeamService, teamInvite, teamMember, UserRole } from "@/testing/fixtures";
import { connectFailure, mockApi } from "@/testing/api";
import { active, buttonNamed, click, eventually, press, query, queryAll, render, setValue, signedOut, deferred, found, visit } from "@/testing/dom";

const signedInAs = ({ role = UserRole.ADMIN, user, tokenName }: { role?: UserRole; user?: MessageInitShape<typeof ProfileSchema>; tokenName?: string }) => create(GetMeResponseSchema, { role, identity: user ? { case: "user", value: user } : { case: "tokenName", value: tokenName ?? "" } });

const onGitHub = (accountId: string, login: string) => ({ host: "github.com", accountId, login });
const members = [
  teamMember({ id: "usr_1", role: UserRole.ADMIN, githubLogin: "boss", accounts: [onGitHub("1", "boss")], name: "Boss", email: "boss@team.example", lastSeenAt: "2026-11-26T12:00:00Z" }),
  teamMember({ id: "usr_2", role: UserRole.MEMBER, githubLogin: "dev", accounts: [onGitHub("2", "dev"), { host: "forgejo.test", accountId: "77", login: "dev-fj" }], name: "Dev", email: "dev@team.example", lastSeenAt: "2026-11-26T11:00:00Z" }),
  teamMember({ id: "usr_3", role: UserRole.VIEWER, githubLogin: "ops", accounts: [onGitHub("3", "ops")], disabledAt: "2026-11-20T00:00:00Z" }),
];
const invites = [
  teamInvite({ id: "inv_1", role: UserRole.ADMIN, githubLogin: "newdev", expiresAt: "2026-12-03T00:00:00Z" }),
  teamInvite({ id: "inv_2", role: UserRole.VIEWER, email: "ann@team.example", expiresAt: "2026-12-04T00:00:00Z" }),
];
const teamApi = () => mockApi()
  .on(TeamService.method.listMembers, () => ({ members, linkableHosts: ["forgejo.test"] }))
  .on(TeamService.method.listInvites, () => ({ invites }))
  .on(TeamService.method.updateMember, () => ({ member: members[1] }))
  .on(TeamService.method.revokeInvite, () => ({}))
  .on(TeamService.method.linkForgeAccount, () => ({ member: members[0] }))
  .on(TeamService.method.unlinkForgeAccount, () => ({ member: members[1] }));

test("deviceName reads a browser's User-Agent as the browser and the system, and leaves anything else as it is", () => {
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
  expect(accountLine({ ...signedInAs({ user: { githubLogin: "boss" } }), authMethod: AuthMethod.PROXY })).toBe("Signed in as @boss by the proxy in front of Jidoka, where you sign out");
  expect(inviteTarget(invites[0])).toStrictEqual({ name: "@newdev", kind: "GitHub" });
  expect(inviteTarget(invites[1])).toStrictEqual({ name: "ann@team.example", kind: "Email" });
  expect(displayRole(UserRole.VIEWER)).toBe("Viewer");
});

test("members and invites are Tables, and roles, you and disabled are neutral badges, never a state's colours", async () => {
  teamApi();
  await render(React.createElement(TeamPage, { me: signedInAs({ user: { id: "usr_1", githubLogin: "boss" } }) }));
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

test("changing a role asks first: Escape takes the old role back and the focus to the select, and Change role sends it", async () => {
  const api = teamApi();
  await render(React.createElement(TeamPage));
  await eventually(() => expect(document.querySelector('tr[data-member="dev"]')).toBeTruthy());
  const select = () => query<HTMLSelectElement>('select[aria-label="Role for dev"]');
  const chosen = () => select().selectedOptions[0].textContent;

  await setValue(select(), String(UserRole.ADMIN));
  let question = query("[data-confirm-row] [data-slot=confirm-inline]");
  expect(question.getAttribute("aria-label")).toBe("Change the role for dev?");
  expect(question.textContent).toMatch(/Dev becomes an admin/);
  expect(chosen(), "the select shows the role asked about").toBe("Admin");
  expect(query<HTMLInputElement>("#invite-target-value").disabled, "a question about a row leaves the invite form alone").toBe(false);
  expect(active().textContent, "the focus goes to the way back").toBe("Keep");
  expect(api.writes(), "nothing changes before the answer").toStrictEqual([]);

  await press(question, "Escape");
  expect(document.querySelector("[data-confirm-row]")).toBe(null);
  expect(chosen(), "Escape takes the old role back").toBe("Member");
  expect(document.activeElement, "and the focus back to the select").toBe(select());

  await setValue(select(), String(UserRole.VIEWER));
  question = query("[data-confirm-row] [data-slot=confirm-inline]");
  expect(question.textContent).toMatch(/Dev becomes a viewer and loses each token they own that a viewer could not have/);
  await click(buttonNamed("Change role", question));
  await eventually(() => expect(document.querySelector("[data-confirm-row]")).toBe(null));
  expect(api.writes()).toStrictEqual([["TeamService/UpdateMember", { id: "usr_2", role: "USER_ROLE_VIEWER" }]]);
});

test("disabling a member and revoking an invite each ask first, and Keep puts the focus back on the button", async () => {
  const api = teamApi();
  await render(React.createElement(TeamPage));
  await eventually(() => expect(document.querySelector('tr[data-member="dev"]')).toBeTruthy());

  const disable = query('button[aria-label="Disable dev"]');
  await click(disable);
  expect(query("[data-confirm-row]").textContent).toMatch(/Dev can no longer sign in, and the tokens they own stop working/);
  expect(query<HTMLButtonElement>('button[aria-label="Revoke the invite for @newdev"]').disabled, "one question at a time").toBe(true);
  await click(buttonNamed("Keep", query("[data-confirm-row]")));
  expect(document.activeElement).toBe(document.querySelector('button[aria-label="Disable dev"]'));
  await click(query('button[aria-label="Disable dev"]'));
  await click(buttonNamed("Disable member", query("[data-confirm-row]")));
  await eventually(() => expect(document.querySelector("[data-confirm-row]")).toBe(null));

  await click(query('button[aria-label="Revoke the invite for @newdev"]'));
  const question = query("[data-confirm-row] [data-slot=confirm-inline]");
  expect(question.getAttribute("aria-label")).toBe("Revoke the invite for @newdev?");
  expect(question.textContent).toMatch(/Its link stops working/);
  await press(question, "Escape");
  expect(document.activeElement).toBe(document.querySelector('button[aria-label="Revoke the invite for @newdev"]'));
  await click(query('button[aria-label="Revoke the invite for @newdev"]'));
  await click(buttonNamed("Revoke invite", query("[data-confirm-row]")));
  await eventually(() => expect(document.querySelector("[data-confirm-row]")).toBe(null));

  expect(api.writes()).toStrictEqual([["TeamService/UpdateMember", { id: "usr_2", disabled: true }], ["TeamService/RevokeInvite", { id: "inv_1" }]]);
});

test("each member's forge accounts show one forge to a line: GitHub's never unlinks, and a forge they have none on offers Link", async () => {
  teamApi();
  await render(React.createElement(TeamPage, { me: signedInAs({ user: { id: "usr_1", githubLogin: "boss" } }) }));
  await eventually(() => expect(document.querySelector('tr[data-member="dev"]')).toBeTruthy());
  expect(queryAll('table[aria-label="Members"] thead th').map(head => head.textContent.trim())).toStrictEqual(["Member", "Email", "Forge accounts", "Role", "Last seen", "Actions"]);
  const lines = (login: string) => queryAll(`tr[data-member="${login}"] li[data-account]`).map(line => line.textContent);
  expect(lines("dev")).toStrictEqual(["GitHub@dev", "forgejo.test@dev-fj"]);
  expect(lines("boss")).toStrictEqual(["GitHub@boss", "forgejo.testLink"]);
  expect(document.querySelector('li[data-account="github.com"] button'), "GitHub's account comes from signing in").toBe(null);
  expect(query('tr[data-member="dev"] button[aria-label="Unlink @dev-fj on forgejo.test"]')).toBeTruthy();
  expect(query('tr[data-member="boss"] button[aria-label="Link boss on forgejo.test"]')).toBeTruthy();
});

test("a team on GitHub alone has no forge accounts column: each login stays under the member's name", async () => {
  teamApi().on(TeamService.method.listMembers, () => ({ members: [members[0], members[2]] }));
  await render(React.createElement(TeamPage));
  await eventually(() => expect(document.querySelector('tr[data-member="boss"]')).toBeTruthy());
  expect(queryAll('table[aria-label="Members"] thead th').map(head => head.textContent.trim())).toStrictEqual(["Member", "Email", "Role", "Last seen", "Actions"]);
  expect(document.querySelector("li[data-account]")).toBe(null);
});

test("linking asks for the login in place: Escape takes the focus back to Link, a refusal shows under the login, and Link account sends it", async () => {
  let refuse = true;
  const api = teamApi().on(TeamService.method.linkForgeAccount, () => (refuse
    ? connectFailure("already_exists", "another member is linked to ana on forgejo.test")
    : { member: members[0] }));
  await render(React.createElement(TeamPage));
  await eventually(() => expect(document.querySelector('tr[data-member="boss"]')).toBeTruthy());
  const link = () => query('button[aria-label="Link boss on forgejo.test"]');

  await click(link());
  const form = () => query('[data-link-row] form[aria-label="Link boss on forgejo.test"]');
  const login = () => query<HTMLInputElement>("input", form());
  expect(document.activeElement, "the focus goes to the login").toBe(login());
  expect(query("label", form()).textContent).toBe("Boss’s login on forgejo.test");
  expect(query<HTMLButtonElement>('button[aria-label="Disable dev"]').disabled, "one question at a time").toBe(true);
  await press(form(), "Escape");
  expect(document.querySelector("[data-link-row]")).toBe(null);
  expect(document.activeElement, "Escape takes the focus back to Link").toBe(link());

  await click(link());
  await setValue(login(), " ana ");
  await click(buttonNamed("Link account", form()));
  await eventually(() => expect(query("[data-link-row] [role=alert]").textContent).toBe("Another member is linked to ana on forgejo.test."));
  expect(login().getAttribute("aria-invalid"), "the login says it was refused").toBe("true");
  expect(document.querySelector("[data-slot=error-banner]"), "the refusal is the row's to show").toBe(null);

  refuse = false;
  await click(buttonNamed("Link account", form()));
  await eventually(() => expect(document.querySelector("[data-link-row]")).toBe(null));
  expect(api.writes()).toStrictEqual([
    ["TeamService/LinkForgeAccount", { memberId: "usr_1", host: "forgejo.test", login: "ana" }],
    ["TeamService/LinkForgeAccount", { memberId: "usr_1", host: "forgejo.test", login: "ana" }],
  ]);
});

test("unlinking an account asks first, Keep puts the focus back, and Unlink account sends it", async () => {
  const api = teamApi();
  await render(React.createElement(TeamPage));
  await eventually(() => expect(document.querySelector('tr[data-member="dev"]')).toBeTruthy());
  const unlink = () => query('button[aria-label="Unlink @dev-fj on forgejo.test"]');

  await click(unlink());
  const question = query("[data-confirm-row] [data-slot=confirm-inline]");
  expect(question.getAttribute("aria-label")).toBe("Unlink @dev-fj on forgejo.test?");
  expect(question.textContent).toMatch(/Jidoka no longer takes @dev-fj on forgejo\.test for Dev/);
  await click(buttonNamed("Keep", question));
  expect(document.activeElement).toBe(unlink());
  expect(api.writes()).toStrictEqual([]);

  await click(unlink());
  await click(buttonNamed("Unlink account", query("[data-confirm-row]")));
  await eventually(() => expect(document.querySelector("[data-confirm-row]")).toBe(null));
  expect(api.writes()).toStrictEqual([["TeamService/UnlinkForgeAccount", { memberId: "usr_2", host: "forgejo.test" }]]);
});

test("a new link for an invite replaces the one shown, and a failed one keeps it and says why", async () => {
  let fail = false;
  teamApi().on(TeamService.method.regenerateInvite, () => (fail
    ? connectFailure("internal", "Couldn’t make a new link. Try again.")
    : { invite: invites[0], inviteUrl: "https://jidoka.example/#/invite#minv_second" }));
  await render(React.createElement(TeamPage));
  await eventually(() => expect(document.querySelector('tr[data-invite="inv_1"]')).toBeTruthy());
  const link = () => document.querySelector<HTMLInputElement>('[data-invite-link] input[aria-label="Invite link"]')?.value;
  await click(query('button[aria-label="New link for @newdev"]'));
  await eventually(() => expect(link()).toBe("https://jidoka.example/#/invite#minv_second"));
  expect(query("[data-invite-link] h3").textContent).toMatch(/for @newdev/);

  fail = true;
  await click(query('button[aria-label="New link for @newdev"]'));
  await eventually(() => expect(document.querySelector("[data-slot=error-banner]")?.textContent || "").toMatch(/Couldn’t make a new link/));
  expect(link(), "the link already shown stays").toBe("https://jidoka.example/#/invite#minv_second");
});

test("revoking the invite whose link shows takes the link away, and revoking another keeps it", async () => {
  teamApi().on(TeamService.method.regenerateInvite, () => ({ invite: invites[0], inviteUrl: "https://jidoka.example/#/invite#minv_second" }));
  await render(React.createElement(TeamPage));
  await eventually(() => expect(document.querySelector('tr[data-invite="inv_1"]')).toBeTruthy());
  await click(query('button[aria-label="New link for @newdev"]'));
  await eventually(() => expect(document.querySelector("[data-invite-link]")).toBeTruthy());

  await click(query('button[aria-label="Revoke the invite for ann@team.example"]'));
  await click(buttonNamed("Revoke invite", query("[data-confirm-row]")));
  await eventually(() => expect(document.querySelector("[data-confirm-row]")).toBe(null));
  expect(document.querySelector("[data-invite-link]"), "another invite's revoke keeps the link").toBeTruthy();

  await click(query('button[aria-label="Revoke the invite for @newdev"]'));
  await click(buttonNamed("Revoke invite", query("[data-confirm-row]")));
  await eventually(() => expect(document.querySelector("[data-invite-link]")).toBe(null));
});

test("an empty team says how people join, and an empty invite list says what shows there", async () => {
  teamApi()
    .on(TeamService.method.listMembers, () => ({ members: [] }))
    .on(TeamService.method.listInvites, () => ({ invites: [] }));
  await render(React.createElement(TeamPage));
  await eventually(() => expect(document.querySelector("[data-slot=empty-state]")).toBeTruthy());
  const empty = query("[data-slot=empty-state]");
  expect(query("h2", empty).textContent).toBe("No members yet");
  expect(empty.textContent).toMatch(/Invite a teammate above/);
  expect(empty.querySelector("[data-hairline]"), "Team has no figure of its own").toBe(null);
  expect(document.body.textContent).toMatch(/No invites are waiting/);
  expect(document.querySelector("table")).toBe(null);
});

test("a team that fails to load says why with Retry, and keeps the invite form", async () => {
  teamApi().on(TeamService.method.listMembers, () => connectFailure("internal", "Couldn’t load the team. Check the database, then retry."));
  await render(React.createElement(TeamPage));
  await eventually(() => expect(document.querySelector("[data-slot=error-banner]")).toBeTruthy());
  expect(query("[data-slot=error-banner]").textContent).toMatch(/Couldn’t load the team/);
  expect(buttonNamed("Retry", query("[data-slot=error-banner]"))).toBeTruthy();
  expect(document.querySelector("[data-invite-form]")).toBeTruthy();
  expect(document.querySelector("[data-settings-skeleton]"), "an error replaces the skeleton").toBe(null);
});

const sessions = [
  browserSession({ id: "ses_1", userAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 14.5; rv:139.0) Gecko/20100101 Firefox/139.0", ipAddress: "127.0.0.1", createdAt: "2026-11-26T12:00:00Z", lastSeenAt: "2026-11-26T12:00:00Z", current: true }),
  browserSession({ id: "ses_2", userAgent: "Safari on iPhone", ipAddress: "10.0.0.2", createdAt: "2026-11-25T12:00:00Z", lastSeenAt: "2026-11-25T12:00:00Z" }),
];

test("sessions show the device, when each was last seen and where from, and mark this browser", async () => {
  mockApi().on(IdentityService.method.listMySessions, () => ({ sessions }));
  await render(React.createElement(AccountPage, { me: signedInAs({ role: UserRole.MEMBER, user: { githubLogin: "dev", accounts: [onGitHub("2", "dev")], name: "Dev", email: "dev@team.example" } }) }));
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

test("My account lists your account on each forge, GitHub's first, and changes none of them", async () => {
  mockApi().on(IdentityService.method.listMySessions, () => ({ sessions }));
  const accounts = [onGitHub("2", "dev"), { host: "forgejo.test", accountId: "77", login: "dev-fj" }];
  await render(React.createElement(AccountPage, { me: signedInAs({ role: UserRole.MEMBER, user: { githubLogin: "dev", accounts, name: "Dev" } }) }));
  await eventually(() => expect(document.querySelectorAll("tr[data-session]").length).toBe(2));
  const profile = query("[data-account-profile]");
  expect(queryAll("dt", profile).map(term => term.textContent)).toStrictEqual(["Name", "GitHub", "forgejo.test", "Role"]);
  expect(queryAll("dd", profile).slice(1, 3).map(value => value.textContent)).toStrictEqual(["@dev", "@dev-fj"]);
  expect(profile.querySelector("button"), "an admin links accounts on Team").toBe(null);
});

test("signing out this browser warns first, Escape keeps it, and the answer signs you out", async () => {
  const api = mockApi()
    .on(IdentityService.method.listMySessions, () => ({ sessions }))
    .on(IdentityService.method.revokeMySession, () => ({}));
  await render(React.createElement(AccountPage, { me: signedInAs({ role: UserRole.ADMIN, tokenName: "admin" }) }));
  await eventually(() => expect(document.querySelectorAll("tr[data-session]").length).toBe(2));
  expect(query("[data-settings-sub]").textContent).toBe("Signed in with the admin token");

  const signOut = () => query('button[aria-label="Sign out Firefox on macOS, this browser"]');
  await click(signOut());
  const question = query("[data-confirm-row] [data-slot=confirm-inline]");
  expect(question.getAttribute("aria-label")).toBe("Sign out this browser?");
  expect(question.textContent).toMatch(/You will need to sign in again here/);
  expect(active().textContent).toBe("Keep");
  expect(api.writes()).toStrictEqual([]);

  await press(question, "Escape");
  expect(document.querySelector("[data-confirm-row]")).toBe(null);
  expect(document.activeElement).toBe(signOut());

  await click(signOut());
  await click(buttonNamed("Sign out here", query("[data-confirm-row]")));
  await eventually(() => expect(signedOut).toHaveBeenCalledTimes(1));
  expect(api.writes()).toStrictEqual([["IdentityService/RevokeMySession", { id: "ses_1" }]]);
});

test("an account with no sessions says what shows there", async () => {
  mockApi().on(IdentityService.method.listMySessions, () => ({ sessions: [] }));
  await render(React.createElement(AccountPage, { me: signedInAs({ role: UserRole.VIEWER, user: { githubLogin: "ops" } }) }));
  await eventually(() => expect(document.body.textContent).toMatch(/No browser is signed in as you/));
  expect(document.querySelector("table")).toBe(null);
});

test("sessions that fail to load say why with Retry, and the profile still shows", async () => {
  mockApi().on(IdentityService.method.listMySessions, () => connectFailure("internal", "Couldn’t load your sessions. Check the database, then retry."));
  await render(React.createElement(AccountPage, { me: signedInAs({ role: UserRole.VIEWER, user: { githubLogin: "ops" } }) }));
  await eventually(() => expect(document.querySelector("[data-slot=error-banner]")).toBeTruthy());
  expect(buttonNamed("Retry", query("[data-slot=error-banner]"))).toBeTruthy();
  expect(document.querySelector("[data-account-profile]")).toBeTruthy();
  expect(document.querySelector("[data-settings-skeleton]")).toBe(null);
  expect(document.querySelector('table[aria-label="Sessions"]')).toBe(null);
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

  // Without navigator.clipboard, the copy falls back to execCommand.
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

  await eventually(() => {
    const banner = document.querySelector('[data-slot="error-banner"][role="alert"]');
    expect(banner, "expected an error banner on Team load failure").toBeTruthy();
    expect(banner?.textContent).toMatch(/team db offline/);
  });
  await click(query('[data-slot="error-banner"] button'));
  await eventually(() => expect(document.querySelector('tr[data-member="dev"]')).toBeTruthy());
  expect(document.querySelector('[data-slot="error-banner"]')).toBe(null);

  expect(document.querySelector('[data-slot="table"] table[aria-label="Members"]')).toBeTruthy();
  expect(document.querySelectorAll('[data-slot="select"] select').length, "invite selects and member role selects use <Select>").toBe(5);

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

  const link = query("[data-invite-link]");
  expect(query("h3", link).textContent).toMatch(/Invite link for @newdev/);
  expect(query<HTMLInputElement>('input[aria-label="Invite link"]', link).value).toBe("https://jidoka.example/#/invite#tok_1");
  expect(query<HTMLInputElement>('input[aria-label="Invite link"]', link).readOnly).toBe(true);
  await click(query('button[aria-label="Copy invite link"]', link));
  expect(execCopied, "clipboard fallback should use document.execCommand('copy')").toBe(1);
  expect(query('[data-slot="copy-status"]', link).textContent).toBe("Copied");

  document.execCommand = () => false;
  await eventually(() => expect(link.querySelector('button[aria-label="Copy invite link"]')).toBeTruthy(), 120);
  await click(query('button[aria-label="Copy invite link"]', link));
  expect(query('[data-slot="copy-status"]', link).textContent).toBe("Couldn’t copy");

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
