import { expect, test } from "vitest";
import { UserRole } from "./test-fixtures.js";

// routes.ts reads the generated roles, so it loads through Vite.
import { jobHref, navHref, navigation, navPage, phoneBarPages, redirectFor, routeFromHash, settingsHref } from "@/routes";

test("the dashboard, jobs, automations, the new job form and runners are addressable", () => {
  for (const view of ["dashboard", "jobs", "automations", "new", "runners"]) expect(routeFromHash(`#/${view}`)).toStrictEqual({ view, jobID: "" });
});

test("each Settings page has its own route", () => {
  for (const page of ["overview", "projects", "github", "linear", "tokens", "pipelines"]) {
    expect(routeFromHash(settingsHref(page))).toStrictEqual({ view: "settings", jobID: "", page });
    expect(redirectFor(settingsHref(page))).toBe("");
  }
});

test("#/settings/presets redirects cleanly to #/settings/pipelines", () => {
  for (const role of [UserRole.ADMIN, UserRole.MEMBER, UserRole.VIEWER]) {
    expect(routeFromHash("#/settings/presets", role)).toStrictEqual({ view: "settings", jobID: "", page: "pipelines" });
    expect(redirectFor("#/settings/presets", role)).toBe("#/settings/pipelines");
    expect(redirectFor("#settings/presets", role)).toBe("#/settings/pipelines");
  }
});

test("Settings with no page, or one it does not have, opens the overview", () => {
  for (const hash of ["#/settings", "#/settings/", "#/settings/nope"]) {
    expect(routeFromHash(hash)).toStrictEqual({ view: "settings", jobID: "", page: "overview" });
    expect(redirectFor(hash)).toBe("#/settings/overview");
  }
});

test("the old setup page redirects to the Settings overview", () => {
  expect(redirectFor("#/setup")).toBe("#/settings/overview");
  expect(redirectFor("#setup")).toBe("#/settings/overview");
  for (const hash of ["", "#/", "#/jobs", "#/jobs/t_1", "#/dashboard"]) expect(redirectFor(hash), hash).toBe("");
});

test("the app opens on the dashboard, and unknown routes return to it", () => {
  for (const hash of ["", "#/", "#/unknown", "#/home", "#/work"]) expect(routeFromHash(hash)).toStrictEqual({ view: "dashboard", jobID: "" });
  expect(routeFromHash("#/jobs/")).toStrictEqual({ view: "jobs", jobID: "" });
});

test("a job has its own route", () => {
  expect(routeFromHash("#/jobs/t_123")).toStrictEqual({ view: "job", jobID: "t_123" });
  expect(routeFromHash(jobHref("t/1"))).toStrictEqual({ view: "job", jobID: "t/1" });
});

test("a malformed job route opens the list", () => {
  expect(routeFromHash("#/jobs/%E0%A4%A")).toStrictEqual({ view: "jobs", jobID: "" });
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
    expect(routeFromHash(hash), hash).toStrictEqual(route);
    expect(redirectFor(hash), hash).toBe("");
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
      expect(redirectFor(hash, role), `${role} ${hash}`).toBe(target);
      const landed = routeFromHash(target || hash, role);
      expect(redirectFor(target || hash, role), `${role} ${hash} lands where it stays`).toBe("");
      expect(landed.view).not.toBe(undefined);
    }
  }
});

test("the inbox has its own route, and the nav names it first", () => {
  expect(routeFromHash("#/inbox")).toStrictEqual({ view: "inbox", jobID: "" });
  expect(redirectFor("#/inbox")).toBe("");
  expect(navigation.map(item => item.page)).toStrictEqual(["inbox", "dashboard", "jobs", "automations", "runners", "settings"]);
});

test("a phone's bottom bar keeps five pages, and Settings moves to its top bar", () => {
  expect(phoneBarPages).toStrictEqual(["inbox", "dashboard", "jobs", "automations", "runners"]);
});

test("a nav item goes to its page, and Settings to the first one the role may see", () => {
  expect(navHref("inbox")).toBe("#/inbox");
  expect(navHref("settings", UserRole.ADMIN)).toBe("#/settings/overview");
  expect(navHref("settings", UserRole.VIEWER)).toBe("#/settings/account");
  expect(navPage(routeFromHash("#/jobs/t_1"))).toBe("jobs");
  expect(navPage(routeFromHash("#/new"))).toBe("jobs");
  expect(navPage(routeFromHash("#/settings/github"))).toBe("settings");
});
