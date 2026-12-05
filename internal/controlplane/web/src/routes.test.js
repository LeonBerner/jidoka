import assert from "node:assert/strict";
import test from "node:test";
import { contract } from "./test-fixtures.js";
import { testVite } from "./test-vite.js";

const { UserRole } = await contract();
// routes.ts reads the generated roles, so it loads through Vite.
const { jobHref, navHref, navigation, navPage, phoneBarPages, redirectFor, routeFromHash, settingsHref } = await (await testVite()).ssrLoadModule("/src/routes.ts");

test("the dashboard, jobs, automations, the new job form and runners are addressable", () => {
  for (const view of ["dashboard", "jobs", "automations", "new", "runners"]) assert.deepEqual(routeFromHash(`#/${view}`), { view, jobID: "" });
});

test("each Settings page has its own route", () => {
  for (const page of ["overview", "projects", "github", "linear", "tokens", "pipelines"]) {
    assert.deepEqual(routeFromHash(settingsHref(page)), { view: "settings", jobID: "", page });
    assert.equal(redirectFor(settingsHref(page)), "");
  }
});

test("#/settings/presets redirects cleanly to #/settings/pipelines", () => {
  for (const role of [UserRole.ADMIN, UserRole.MEMBER, UserRole.VIEWER]) {
    assert.deepEqual(routeFromHash("#/settings/presets", role), { view: "settings", jobID: "", page: "pipelines" });
    assert.equal(redirectFor("#/settings/presets", role), "#/settings/pipelines");
    assert.equal(redirectFor("#settings/presets", role), "#/settings/pipelines");
  }
});

test("Settings with no page, or one it does not have, opens the overview", () => {
  for (const hash of ["#/settings", "#/settings/", "#/settings/nope"]) {
    assert.deepEqual(routeFromHash(hash), { view: "settings", jobID: "", page: "overview" });
    assert.equal(redirectFor(hash), "#/settings/overview");
  }
});

test("the old setup page redirects to the Settings overview", () => {
  assert.equal(redirectFor("#/setup"), "#/settings/overview");
  assert.equal(redirectFor("#setup"), "#/settings/overview");
  for (const hash of ["", "#/", "#/jobs", "#/jobs/t_1", "#/dashboard"]) assert.equal(redirectFor(hash), "", hash);
});

test("the app opens on the dashboard, and unknown routes return to it", () => {
  for (const hash of ["", "#/", "#/unknown", "#/home", "#/work"]) assert.deepEqual(routeFromHash(hash), { view: "dashboard", jobID: "" });
  assert.deepEqual(routeFromHash("#/jobs/"), { view: "jobs", jobID: "" });
});

test("a job has its own route", () => {
  assert.deepEqual(routeFromHash("#/jobs/t_123"), { view: "job", jobID: "t_123" });
  assert.deepEqual(routeFromHash(jobHref("t/1")), { view: "job", jobID: "t/1" });
});

test("a malformed job route opens the list", () => {
  assert.deepEqual(routeFromHash("#/jobs/%E0%A4%A"), { view: "jobs", jobID: "" });
});

// Every address that worked before the inbox and the palette, and where it
// lands for each role. An old address may move, but only through redirectFor.
const addresses = [
  ["", { view: "dashboard", jobID: "" }],
  ["#/", { view: "dashboard", jobID: "" }],
  ["#/dashboard", { view: "dashboard", jobID: "" }],
  ["#/jobs", { view: "jobs", jobID: "" }],
  ["#/jobs/", { view: "jobs", jobID: "" }],
  ["#/jobs/t_123", { view: "job", jobID: "t_123" }],
  ["#/automations", { view: "automations", jobID: "" }],
  ["#/new", { view: "new", jobID: "" }],
  ["#/runners", { view: "runners", jobID: "" }],
  ["#/unknown", { view: "dashboard", jobID: "" }],
];

test("every address from before the inbox still opens the same page", () => {
  for (const [hash, route] of addresses) {
    assert.deepEqual(routeFromHash(hash), route, hash);
    assert.equal(redirectFor(hash), "", hash);
  }
});

test("every old address resolves for every role, through redirectFor where it moved", () => {
  const moved = {
    [UserRole.ADMIN]: { "#/setup": "#/settings/overview", "#/settings": "#/settings/overview", "#/settings/presets": "#/settings/pipelines", "#/settings/team": "" },
    [UserRole.MEMBER]: { "#/setup": "#/settings/account", "#/settings": "#/settings/account", "#/settings/presets": "#/settings/pipelines", "#/settings/team": "#/settings/account" },
    [UserRole.VIEWER]: { "#/setup": "#/settings/account", "#/settings": "#/settings/account", "#/settings/presets": "#/settings/pipelines", "#/settings/team": "#/settings/account", "#/new": "#/jobs" },
  };
  for (const [name, redirects] of Object.entries(moved)) {
    const role = Number(name);
    for (const [hash, target] of Object.entries(redirects)) {
      assert.equal(redirectFor(hash, role), target, `${role} ${hash}`);
      const landed = routeFromHash(target || hash, role);
      assert.equal(redirectFor(target || hash, role), "", `${role} ${hash} lands where it stays`);
      assert.notEqual(landed.view, undefined);
    }
  }
});

test("the inbox has its own route, and the nav names it first", () => {
  assert.deepEqual(routeFromHash("#/inbox"), { view: "inbox", jobID: "" });
  assert.equal(redirectFor("#/inbox"), "");
  assert.deepEqual(navigation.map(item => item.page), ["inbox", "dashboard", "jobs", "automations", "runners", "settings"]);
});

test("a phone's bottom bar keeps five pages, and Settings moves to its top bar", () => {
  assert.deepEqual(phoneBarPages, ["inbox", "dashboard", "jobs", "automations", "runners"]);
});

test("a nav item goes to its page, and Settings to the first one the role may see", () => {
  assert.equal(navHref("inbox"), "#/inbox");
  assert.equal(navHref("settings", UserRole.ADMIN), "#/settings/overview");
  assert.equal(navHref("settings", UserRole.VIEWER), "#/settings/account");
  assert.equal(navPage(routeFromHash("#/jobs/t_1")), "jobs");
  assert.equal(navPage(routeFromHash("#/new")), "jobs");
  assert.equal(navPage(routeFromHash("#/settings/github")), "settings");
});
