import { UserRole } from "@/gen/jidoka/v1/identity_pb";
import { defaultSettingsPage, openSettingsPages, resolveSettingsPage, settingsTopic } from "./settings";

// navigation is the app's primary nav, in order: the work (what waits on you,
// then every job), the factory that does it, and how it runs. Settings sits
// apart, at the foot of the sidebar and in the phone's top bar.
// docs/design-system.md (Information architecture) says why.
export const navigation = [
  { page: "home", label: "Home", group: "work" },
  { page: "jobs", label: "Jobs", group: "work" },
  { page: "pipelines", label: "Pipelines", group: "factory" },
  { page: "agents", label: "Agents", group: "factory" },
  { page: "automations", label: "Automations", group: "factory" },
  { page: "evals", label: "Evals", group: "factory" },
  { page: "runners", label: "Runners", group: "operate" },
  { page: "insights", label: "Insights", group: "operate" },
  { page: "settings", label: "Settings", group: "settings" },
] as const;

// NavPage is a page of the primary nav.
export type NavPage = (typeof navigation)[number]["page"];

// NavGroup is a group of the primary nav.
export type NavGroup = (typeof navigation)[number]["group"];

// groupHeadings are the headings over the groups that have one. The work
// leads the nav without one, and Settings sits apart.
export const groupHeadings: Partial<Record<NavGroup, string>> = { factory: "Factory", operate: "Operate" };

// phoneBarPages are the five pages along the bottom of a phone. Search and
// Settings are in the top bar instead, so the bar keeps five.
export const phoneBarPages: NavPage[] = ["home", "jobs", "pipelines", "runners", "insights"];

// View is what a route shows: a page of the nav, one job, one pipeline, one
// eval, or the new job form.
export type View = NavPage | "job" | "pipeline" | "eval" | "new";

// Route is where an address points: the view to show, the job it opens, for
// Settings the page, the pipeline it opens or starts a job on, the eval it
// opens, and for the new job form the job it starts from.
export type Route = { view: View; jobID: string; page?: string; pipeline?: string; eval?: string; from?: string };

// views are the views an address names by itself: every page of the nav, and
// the new job form. A job and a Settings page are named under theirs.
const views = new Set<string>([...navigation.map(item => item.page), "new"]);

// #/<page> opens a page of the nav, #/jobs/<id> opens one job,
// #/pipelines/<name> one pipeline, #/evals/<name> Evals on one eval, #/new
// starts a job, #/new?from=<id> starts one like that job,
// #/new?pipeline=<name> one on that pipeline, and
// #/settings/<page> shows one page of settings, such as
// #/settings/integrations/github. #/, and any address the app does not know,
// opens Home.
export function routeFromHash(hash: string, role: UserRole = UserRole.ADMIN): Route {
  const value = hash.replace(/^#\//, "");
  if (value.startsWith("new?")) {
    const query = new URLSearchParams(value.slice("new?".length));
    const pipeline = query.get("pipeline");
    return { view: "new", jobID: "", from: query.get("from") ?? "", ...(pipeline && { pipeline }) };
  }
  if (value.startsWith("pipelines/") && value.slice(10)) {
    try {
      return { view: "pipeline", jobID: "", pipeline: decodeURIComponent(value.slice(10)) };
    } catch {
      return { view: "pipelines", jobID: "" };
    }
  }
  if (value.startsWith("evals/") && value.slice(6)) {
    try {
      return { view: "eval", jobID: "", eval: decodeURIComponent(value.slice(6)) };
    } catch {
      return { view: "evals", jobID: "" };
    }
  }
  if (value.startsWith("jobs/") && value.slice(5)) {
    try {
      return { view: "job", jobID: decodeURIComponent(value.slice(5)) };
    } catch {
      return { view: "jobs", jobID: "" };
    }
  }
  if (value === "jobs/") return { view: "jobs", jobID: "" };
  if (value === "settings" || value.startsWith("settings/")) {
    return { view: "settings", jobID: "", page: resolveSettingsPage(value.slice("settings/".length), role) };
  }
  return { view: views.has(value) ? value as View : "home", jobID: "" };
}

// redirectFor is the hash a route moved to, or "" when it has not moved: a
// Settings address names the page it opened, and a viewer has no new job form.
export function redirectFor(hash: string, role: UserRole = UserRole.ADMIN): string {
  const value = hash.replace(/^#\/?/, "");
  if (role === UserRole.VIEWER && (value === "new" || value.startsWith("new?"))) return "#/jobs";
  const route = routeFromHash(hash, role);
  if (route.view === "settings" && route.page && hash !== settingsHref(route.page)) return settingsHref(route.page);
  return "";
}

// galleryHash is the primitives gallery. Nothing links to it.
export const galleryHash = "#/gallery";

export function jobHref(id: string): string {
  return `#/jobs/${encodeURIComponent(id)}`;
}

// newJobHref opens the new job form, filled from the job from when one is given.
export function newJobHref(from = ""): string {
  return from ? `#/new?from=${encodeURIComponent(from)}` : "#/new";
}

// startOnPipelineHref opens the new job form on a pipeline.
export function startOnPipelineHref(name: string): string {
  return `#/new?pipeline=${encodeURIComponent(name)}`;
}

// pipelineHref opens one pipeline's page.
export function pipelineHref(name: string): string {
  return `#/pipelines/${encodeURIComponent(name)}`;
}

// evalHref opens Evals on one eval.
export function evalHref(name: string): string {
  return `#/evals/${encodeURIComponent(name)}`;
}

// shortEvalName is an eval's name as the app shows it: the first seven
// characters of its candidate's hash, as git shortens a commit.
export function shortEvalName(name: string): string {
  return name.slice(0, 7);
}

export function settingsHref(page: string): string {
  return `#/settings/${page}`;
}

// navHref is where a nav item goes. Settings opens the first page the role may see.
export function navHref(page: NavPage, role: UserRole = UserRole.ADMIN): string {
  return page === "settings" ? settingsHref(defaultSettingsPage(role)) : `#/${page}`;
}

// navPage is the nav item a route lights up: a job and the new job form are
// part of Jobs, a pipeline of Pipelines and an eval of Evals.
export function navPage(route: Route): NavPage {
  if (route.view === "pipeline") return "pipelines";
  if (route.view === "eval") return "evals";
  return route.view === "job" || route.view === "new" ? "jobs" : route.view;
}

// Crumb is one step of the trail to a page: its label, and where it goes. The
// page itself and a group's heading go nowhere.
export type Crumb = { label: string; href?: string };

const settingsLabels = new Map(openSettingsPages().map(entry => [entry.page, entry.label]));

// settingsTrail is the trail inside Settings: a page of the side nav, or a
// page under one, after the page it sits under.
function settingsTrail(page = ""): Crumb[] {
  const label = settingsLabels.get(page);
  if (!label) return [];
  const topic = settingsTopic(page);
  return topic === page ? [{ label }] : [{ label: settingsLabels.get(topic) ?? topic, href: settingsHref(topic) }, { label }];
}

// subpages are the pages a route shows under its nav item, for the views that
// have them.
const subpages: Partial<Record<View, (route: Route) => Crumb[]>> = {
  job: route => route.jobID ? [{ label: route.jobID }] : [],
  pipeline: route => route.pipeline ? [{ label: route.pipeline }] : [],
  eval: route => route.eval ? [{ label: shortEvalName(route.eval) }] : [],
  new: () => [{ label: "New job" }],
  settings: route => settingsTrail(route.page),
};

// breadcrumbs is the trail to a route: its group's heading, if the group has
// one, then its nav item, then the pages under that item, if there are any.
export function breadcrumbs(route: Route, role: UserRole = UserRole.ADMIN): Crumb[] {
  const page = navPage(route);
  const item = navigation.find(entry => entry.page === page) ?? navigation[0];
  const heading = groupHeadings[item.group];
  const trail: Crumb[] = heading ? [{ label: heading }] : [];
  const under = subpages[route.view]?.(route) ?? [];
  if (!under.length) return [...trail, { label: item.label }];
  return [...trail, { label: item.label, href: navHref(item.page, role) }, ...under];
}
