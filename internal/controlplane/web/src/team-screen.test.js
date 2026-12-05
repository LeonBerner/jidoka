// Settings: Team and My Account as redesigned on the design system (#32):
// people and sessions in Tables, every change that takes something away asked
// in place first, sessions named by their device, and nothing drawn outside
// the tokens.
import assert from "node:assert/strict";
import { readdir, readFile } from "node:fs/promises";
import test from "node:test";
import React, { act } from "react";
import { JSDOM } from "jsdom";
import { createServer } from "vite";

const reply = (status, body) => ({ ok: status < 400, status, json: async () => body });

async function eventually(check, attempts = 60) {
  for (let i = 0; i < attempts; i++) {
    try { check(); return; } catch (error) { if (i === attempts - 1) throw error; }
    await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  }
}

// mount renders one page in a fresh DOM, its API answered by routes, and
// records every request that changes something.
async function mount(context, file, name, props, routes) {
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/#/settings", pretendToBeVisual: true });
  const previous = new Map();
  for (const global of ["window", "document", "navigator", "HTMLElement", "Event", "KeyboardEvent", "getComputedStyle", "requestAnimationFrame", "cancelAnimationFrame", "fetch", "IS_REACT_ACT_ENVIRONMENT"]) {
    previous.set(global, Object.getOwnPropertyDescriptor(globalThis, global));
    if (global in dom.window) Object.defineProperty(globalThis, global, { configurable: true, writable: true, value: dom.window[global] });
  }
  const calls = [];
  globalThis.fetch = async (url, options = {}) => {
    const method = options.method || "GET";
    if (method !== "GET") calls.push([method, url, options.body ? JSON.parse(options.body) : undefined]);
    const route = routes[`${method} ${url}`];
    return route ? route() : reply(404, { error: `unexpected ${method} ${url}` });
  };
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;
  const server = await createServer({ server: { middlewareMode: true, hmr: false }, appType: "custom", logLevel: "silent" });
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(document.getElementById("root"));
  context.after(async () => {
    await act(async () => root.unmount());
    await server.close();
    dom.window.close();
    for (const [global, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, global, descriptor);
      else delete globalThis[global];
    }
  });
  const Page = (await server.ssrLoadModule(file))[name];
  await act(async () => root.render(React.createElement(Page, { onSignedOut: () => {}, ...props })));
  return { calls };
}

const escape = element => act(async () => element.dispatchEvent(new window.KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
const button = (scope, text) => [...scope.querySelectorAll("button")].find(element => element.textContent === text);
const choose = (select, value) => act(async () => {
  select.value = value;
  select.dispatchEvent(new window.Event("change", { bubbles: true }));
});

const members = [
  { id: "usr_1", role: "admin", github_login: "boss", name: "Boss", email: "boss@team.example", avatar_url: "", disabled_at: null, last_seen_at: "2026-11-26T12:00:00Z" },
  { id: "usr_2", role: "member", github_login: "dev", name: "Dev", email: "dev@team.example", avatar_url: "", disabled_at: null, last_seen_at: "2026-11-26T11:00:00Z" },
  { id: "usr_3", role: "viewer", github_login: "ops", name: "", email: "", avatar_url: "", disabled_at: "2026-11-20T00:00:00Z", last_seen_at: null },
];
const invites = [
  { id: "inv_1", role: "admin", github_login: "newdev", expires_at: "2026-12-03T00:00:00Z" },
  { id: "inv_2", role: "viewer", email: "ann@team.example", expires_at: "2026-12-04T00:00:00Z" },
];
const teamRoutes = (overrides = {}) => ({
  "GET /api/v1/team/members": () => reply(200, { members }),
  "GET /api/v1/team/invites": () => reply(200, { invites }),
  "PATCH /api/v1/team/members/usr_2": () => reply(200, { ok: true }),
  "DELETE /api/v1/team/invites/inv_1": () => reply(200, { ok: true }),
  ...overrides,
});

test("deviceName reads a browser's User-Agent as the browser and the system, and leaves anything else as it is", async context => {
  const server = await createServer({ server: { middlewareMode: true, hmr: false }, appType: "custom", logLevel: "silent" });
  context.after(() => server.close());
  const { deviceName, teamLine, accountLine, inviteTarget, displayRole } = await server.ssrLoadModule("/src/settings/people.js");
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
  assert.equal(accountLine({ user: { github_login: "boss" } }), "Signed in with GitHub as @boss");
  assert.equal(accountLine({ token_name: "admin" }), "Signed in with the admin token");
  assert.deepEqual(inviteTarget(invites[0]), { name: "@newdev", kind: "GitHub" });
  assert.deepEqual(inviteTarget(invites[1]), { name: "ann@team.example", kind: "Email" });
  assert.equal(displayRole("viewer"), "Viewer");
});

test("members and invites are Tables, and roles, you and disabled are neutral badges, never a state's colours", { timeout: 30000 }, async context => {
  await mount(context, "/src/settings/team/team-page.jsx", "TeamPage", { me: { user: { id: "usr_1" } } }, teamRoutes());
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
  const { calls } = await mount(context, "/src/settings/team/team-page.jsx", "TeamPage", {}, teamRoutes());
  await eventually(() => assert.ok(document.querySelector('tr[data-member="dev"]')));
  const select = () => document.querySelector('select[aria-label="Role for dev"]');

  await choose(select(), "admin");
  let question = document.querySelector("[data-confirm-row] [data-slot=confirm-inline]");
  assert.equal(question.getAttribute("aria-label"), "Change the role for dev?");
  assert.match(question.textContent, /Dev becomes an admin/);
  assert.equal(select().value, "admin", "the select shows the role asked about");
  assert.equal(document.querySelector("#invite-target-value").disabled, false, "a question about a row leaves the invite form alone");
  assert.equal(document.activeElement.textContent, "Keep", "the focus goes to the way back");
  assert.deepEqual(calls, [], "nothing changes before the answer");

  await escape(question);
  assert.equal(document.querySelector("[data-confirm-row]"), null);
  assert.equal(select().value, "member", "Escape takes the old role back");
  assert.equal(document.activeElement, select(), "and the focus back to the select");

  await choose(select(), "viewer");
  question = document.querySelector("[data-confirm-row] [data-slot=confirm-inline]");
  assert.match(question.textContent, /Dev becomes a viewer/);
  await act(async () => button(question, "Change role").click());
  await eventually(() => assert.equal(document.querySelector("[data-confirm-row]"), null));
  assert.deepEqual(calls, [["PATCH", "/api/v1/team/members/usr_2", { role: "viewer" }]]);
});

test("disabling a member and revoking an invite each ask first, and Keep puts the focus back on the button", { timeout: 30000 }, async context => {
  const { calls } = await mount(context, "/src/settings/team/team-page.jsx", "TeamPage", {}, teamRoutes());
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
    ["PATCH", "/api/v1/team/members/usr_2", { disabled: true }],
    ["DELETE", "/api/v1/team/invites/inv_1", undefined],
  ]);
});

test("a new link for an invite replaces the one shown, and a failed one keeps it and says why", { timeout: 30000 }, async context => {
  let fail = false;
  await mount(context, "/src/settings/team/team-page.jsx", "TeamPage", {}, teamRoutes({
    "POST /api/v1/team/invites/inv_1/regenerate": () => (fail
      ? reply(500, { error: "Couldn’t make a new link. Try again." })
      : reply(200, { invite: invites[0], invite_url: "https://jidoka.example/#/invite#minv_second" })),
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
  await mount(context, "/src/settings/team/team-page.jsx", "TeamPage", {}, teamRoutes({
    "GET /api/v1/team/members": () => reply(200, { members: [] }),
    "GET /api/v1/team/invites": () => reply(200, { invites: [] }),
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
  await mount(context, "/src/settings/team/team-page.jsx", "TeamPage", {}, teamRoutes({
    "GET /api/v1/team/members": () => reply(500, { error: "Couldn’t load the team. Check the database, then retry." }),
  }));
  await eventually(() => assert.ok(document.querySelector("[data-slot=error-banner]")));
  assert.match(document.querySelector("[data-slot=error-banner]").textContent, /Couldn’t load the team/);
  assert.ok(button(document.querySelector("[data-slot=error-banner]"), "Retry"));
  assert.ok(document.querySelector("[data-invite-form]"));
  assert.equal(document.querySelector("[data-settings-skeleton]"), null, "an error replaces the skeleton");
});

const sessions = [
  { id: "ses_1", user_agent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 14.5; rv:139.0) Gecko/20100101 Firefox/139.0", ip_address: "127.0.0.1", created_at: "2026-11-26T12:00:00Z", last_seen_at: "2026-11-26T12:00:00Z", current: true },
  { id: "ses_2", user_agent: "Safari on iPhone", ip_address: "10.0.0.2", created_at: "2026-11-25T12:00:00Z", last_seen_at: "2026-11-25T12:00:00Z", current: false },
];

test("sessions show the device, when each was last seen and where from, and mark this browser", { timeout: 30000 }, async context => {
  await mount(context, "/src/settings/account/account-page.jsx", "AccountPage", { me: { role: "member", user: { github_login: "dev", name: "Dev", email: "dev@team.example" } } }, {
    "GET /api/v1/me/sessions": () => reply(200, { sessions }),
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
  assert.equal(lastActive.getAttribute("datetime"), "2026-11-26T12:00:00Z");
  assert.ok(lastActive.getAttribute("title"), "the full time is in its title");
  assert.match(document.querySelector('tr[data-session="ses_2"]').textContent, /10\.0\.0\.2/);
});

test("signing out this browser warns first, Escape keeps it, and the answer signs you out", { timeout: 30000 }, async context => {
  let signedOut = 0;
  const { calls } = await mount(context, "/src/settings/account/account-page.jsx", "AccountPage", { me: { role: "admin", token_name: "admin" }, onSignedOut: () => { signedOut += 1; } }, {
    "GET /api/v1/me/sessions": () => reply(200, { sessions }),
    "DELETE /api/v1/me/sessions/ses_1": () => reply(200, { ok: true }),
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
  assert.deepEqual(calls, [["DELETE", "/api/v1/me/sessions/ses_1", undefined]]);
});

test("an account with no sessions says what shows there", { timeout: 30000 }, async context => {
  await mount(context, "/src/settings/account/account-page.jsx", "AccountPage", { me: { role: "viewer", user: { github_login: "ops" } } }, {
    "GET /api/v1/me/sessions": () => reply(200, { sessions: [] }),
  });
  await eventually(() => assert.match(document.body.textContent, /No browser is signed in as you/));
  assert.equal(document.querySelector("table"), null);
});

test("sessions that fail to load say why with Retry, and the profile still shows", { timeout: 30000 }, async context => {
  await mount(context, "/src/settings/account/account-page.jsx", "AccountPage", { me: { role: "viewer", user: { github_login: "ops" } } }, {
    "GET /api/v1/me/sessions": () => reply(500, { error: "Couldn’t load your sessions. Check the database, then retry." }),
  });
  await eventually(() => assert.ok(document.querySelector("[data-slot=error-banner]")));
  assert.ok(button(document.querySelector("[data-slot=error-banner]"), "Retry"));
  assert.ok(document.querySelector("[data-account-profile]"));
  assert.equal(document.querySelector("[data-settings-skeleton]"), null);
  assert.equal(document.querySelector('table[aria-label="Sessions"]'), null);
});

test("Team and My Account draw on the tokens alone: no legacy class, colour literal or length in their JSX", async () => {
  const folders = ["./settings/team/", "./settings/account/"];
  const files = ["./settings/people.js", "./settings/confirm-row.jsx", "./settings/table-skeleton.jsx", "./settings/use-confirm.js"];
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
