import { expect, test } from "vitest";
import { UserRole } from "./test-fixtures";
import { breadcrumbs, evalHref, groupHeadings, jobHref, navHref, navigation, navPage, newJobHref, phoneBarPages, pipelineHref, redirectFor, routeFromHash, settingsHref, startOnPipelineHref, type Route } from "@/routes";

test("the nav is Home and Jobs, then the factory, then how it runs, with Settings apart", () => {
  const groups = Object.entries(Object.groupBy(navigation, item => groupHeadings[item.group] ?? item.group)).map(([heading, items]) => [heading, items?.map(item => item.label)]);
  expect(groups).toStrictEqual([
    ["work", ["Home", "Jobs"]],
    ["Factory", ["Pipelines", "Agents", "Automations", "Evals"]],
    ["Operate", ["Runners", "Insights"]],
    ["settings", ["Settings"]],
  ]);
});

test("every nav item opens its own page and lights itself up, for every role", () => {
  for (const role of [UserRole.ADMIN, UserRole.MEMBER, UserRole.VIEWER]) {
    for (const { page } of navigation) {
      const href = navHref(page, role);
      expect(redirectFor(href, role), `${role} ${href}`).toBe("");
      expect(navPage(routeFromHash(href, role)), `${role} ${href}`).toBe(page);
    }
  }
});

test("each Settings page has its own route, and so does each page under Integrations", () => {
  for (const page of ["projects", "integrations", "integrations/github", "integrations/linear", "team", "tokens", "account"]) {
    expect(routeFromHash(settingsHref(page))).toStrictEqual({ view: "settings", jobID: "", page });
    expect(redirectFor(settingsHref(page))).toBe("");
  }
});

test("Settings with no page, or one it does not have, opens Projects", () => {
  for (const hash of ["#/settings", "#/settings/", "#/settings/nope", "#/settings/overview", "#/settings/github", "#/settings/integrations/nope"]) {
    expect(routeFromHash(hash), hash).toStrictEqual({ view: "settings", jobID: "", page: "projects" });
    expect(redirectFor(hash), hash).toBe("#/settings/projects");
  }
});

test("the old setup page has no address: it opens Home, like any address the app does not know", () => {
  for (const hash of ["#/setup", "#setup"]) {
    expect(routeFromHash(hash), hash).toStrictEqual({ view: "home", jobID: "" });
    expect(redirectFor(hash), hash).toBe("");
  }
  for (const hash of ["", "#/", "#/jobs", "#/jobs/j_1", "#/home"]) expect(redirectFor(hash), hash).toBe("");
});

test("the app opens on Home, and an address it does not know opens Home too", () => {
  for (const hash of ["", "#/", "#/home", "#/unknown", "#/work"]) expect(routeFromHash(hash)).toStrictEqual({ view: "home", jobID: "" });
  expect(routeFromHash("#/jobs/")).toStrictEqual({ view: "jobs", jobID: "" });
});

test("the inbox and the dashboard have no address of their own: each opens Home in place", () => {
  for (const hash of ["#/inbox", "#/dashboard"]) {
    expect(routeFromHash(hash), hash).toStrictEqual({ view: "home", jobID: "" });
    expect(redirectFor(hash), hash).toBe("");
  }
});

test("a job has its own route", () => {
  expect(routeFromHash("#/jobs/j_123")).toStrictEqual({ view: "job", jobID: "j_123" });
  expect(routeFromHash(jobHref("t/1"))).toStrictEqual({ view: "job", jobID: "t/1" });
});

test("the new job form can start from another job, which a viewer cannot", () => {
  expect(newJobHref()).toBe("#/new");
  expect(routeFromHash(newJobHref("j_1"))).toStrictEqual({ view: "new", jobID: "", from: "j_1" });
  expect(routeFromHash(newJobHref("t/1 2")).from).toBe("t/1 2");
  expect(redirectFor(newJobHref("j_1"))).toBe("");
  expect(redirectFor(newJobHref("j_1"), UserRole.VIEWER)).toBe("#/jobs");
  expect(navPage(routeFromHash(newJobHref("j_1")))).toBe("jobs");
});

test("a pipeline has its own page under Pipelines, which starts a job on it", () => {
  expect(routeFromHash(pipelineHref("default"))).toStrictEqual({ view: "pipeline", jobID: "", pipeline: "default" });
  expect(routeFromHash(pipelineHref("a b/c")).pipeline).toBe("a b/c");
  expect(navPage(routeFromHash(pipelineHref("default")))).toBe("pipelines");
  expect(routeFromHash("#/pipelines/%E0%A4%A"), "a malformed name opens the list").toStrictEqual({ view: "pipelines", jobID: "" });
  expect(routeFromHash(startOnPipelineHref("web"))).toStrictEqual({ view: "new", jobID: "", from: "", pipeline: "web" });
  expect(redirectFor(startOnPipelineHref("web"), UserRole.VIEWER)).toBe("#/jobs");
});

test("Evals opens on one eval at its own address", () => {
  expect(routeFromHash(evalHref("9b20e41c7d3a"))).toStrictEqual({ view: "eval", jobID: "", eval: "9b20e41c7d3a" });
  expect(navPage(routeFromHash(evalHref("9b20e41c7d3a")))).toBe("evals");
  expect(routeFromHash("#/evals/%E0%A4%A"), "a malformed name opens Evals").toStrictEqual({ view: "evals", jobID: "" });
});

test("a malformed job route opens the list", () => {
  expect(routeFromHash("#/jobs/%E0%A4%A")).toStrictEqual({ view: "jobs", jobID: "" });
});

// The addresses the app keeps, and where each lands. An address may move, but
// only through redirectFor.
const addresses: [string, Route][] = [
  ["", { view: "home", jobID: "" }],
  ["#/", { view: "home", jobID: "" }],
  ["#/jobs", { view: "jobs", jobID: "" }],
  ["#/jobs/", { view: "jobs", jobID: "" }],
  ["#/jobs/j_123", { view: "job", jobID: "j_123" }],
  ["#/automations", { view: "automations", jobID: "" }],
  ["#/new", { view: "new", jobID: "" }],
  ["#/runners", { view: "runners", jobID: "" }],
  ["#/pipelines", { view: "pipelines", jobID: "" }],
  ["#/pipelines/default", { view: "pipeline", jobID: "", pipeline: "default" }],
  ["#/agents", { view: "agents", jobID: "" }],
  ["#/evals", { view: "evals", jobID: "" }],
  ["#/evals/9b20e41c7d3a", { view: "eval", jobID: "", eval: "9b20e41c7d3a" }],
  ["#/insights", { view: "insights", jobID: "" }],
];

test("every address the app keeps opens its page in place", () => {
  for (const [hash, route] of addresses) {
    expect(routeFromHash(hash), hash).toStrictEqual(route);
    expect(redirectFor(hash), hash).toBe("");
  }
});

test("every old address resolves for every role, through redirectFor where it moved", () => {
  const moved = {
    [UserRole.ADMIN]: { "#/settings": "#/settings/projects", "#/settings/team": "" },
    [UserRole.MEMBER]: { "#/settings": "#/settings/account", "#/settings/team": "#/settings/account", "#/settings/integrations/github": "#/settings/account" },
    [UserRole.VIEWER]: { "#/settings": "#/settings/account", "#/settings/team": "#/settings/account", "#/new": "#/jobs" },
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

test("a phone's bottom bar keeps five pages, and Settings moves to its top bar", () => {
  expect(phoneBarPages).toStrictEqual(["home", "jobs", "pipelines", "runners", "insights"]);
});

test("a nav item goes to its page, and Settings to the first one the role may see", () => {
  expect(navHref("home")).toBe("#/home");
  expect(navHref("insights")).toBe("#/insights");
  expect(navHref("settings", UserRole.ADMIN)).toBe("#/settings/projects");
  expect(navHref("settings", UserRole.VIEWER)).toBe("#/settings/account");
  expect(navPage(routeFromHash("#/jobs/j_1"))).toBe("jobs");
  expect(navPage(routeFromHash("#/new"))).toBe("jobs");
  expect(navPage(routeFromHash("#/settings/integrations/github"))).toBe("settings");
});

test("the trail to a page names its group, then the page", () => {
  const trail = (hash: string, role?: UserRole) => breadcrumbs(routeFromHash(hash, role), role);
  expect(trail("#/")).toStrictEqual([{ label: "Home" }]);
  expect(trail("#/jobs")).toStrictEqual([{ label: "Jobs" }]);
  expect(trail("#/pipelines")).toStrictEqual([{ label: "Factory" }, { label: "Pipelines" }]);
  expect(trail("#/evals")).toStrictEqual([{ label: "Factory" }, { label: "Evals" }]);
  expect(trail("#/runners")).toStrictEqual([{ label: "Operate" }, { label: "Runners" }]);
  expect(trail("#/insights")).toStrictEqual([{ label: "Operate" }, { label: "Insights" }]);
});

test("the trail to a page under a nav item links back to that item", () => {
  const trail = (hash: string, role?: UserRole) => breadcrumbs(routeFromHash(hash, role), role);
  expect(trail("#/jobs/j_123")).toStrictEqual([{ label: "Jobs", href: "#/jobs" }, { label: "j_123" }]);
  expect(trail("#/new")).toStrictEqual([{ label: "Jobs", href: "#/jobs" }, { label: "New job" }]);
  expect(trail("#/settings/integrations")).toStrictEqual([{ label: "Settings", href: "#/settings/projects" }, { label: "Integrations" }]);
  expect(trail("#/settings/integrations/github"), "a page under Integrations links back to it").toStrictEqual([{ label: "Settings", href: "#/settings/projects" }, { label: "Integrations", href: "#/settings/integrations" }, { label: "GitHub" }]);
  expect(trail("#/pipelines/schema-change")).toStrictEqual([{ label: "Factory" }, { label: "Pipelines", href: "#/pipelines" }, { label: "schema-change" }]);
  expect(trail("#/evals/9b20e41c7d3a"), "an eval goes by its short name").toStrictEqual([{ label: "Factory" }, { label: "Evals", href: "#/evals" }, { label: "9b20e41" }]);
  expect(trail("#/settings/team", UserRole.MEMBER), "a page the role may not see is its first one").toStrictEqual([{ label: "Settings", href: "#/settings/account" }, { label: "My account" }]);
});
