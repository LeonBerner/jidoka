import { UserRole } from "@/gen/jidoka/v1/identity_pb";
import { defaultSettingsPage, settingsPages, visibleSettingsPages } from "./settings";

// navigation is the app's primary nav, in order, in two groups: the work
// (what waits on you, how the line runs, every job) and the factory that does
// it. Settings sits apart, at the foot of the sidebar and in the phone's top
// bar. docs/design-system.md (Information architecture) says why.
export const navigation = [
  { page: "inbox", label: "Inbox", group: "work" },
  { page: "dashboard", label: "Dashboard", group: "work" },
  { page: "jobs", label: "Jobs", group: "work" },
  { page: "automations", label: "Automations", group: "factory" },
  { page: "runners", label: "Runners", group: "factory" },
  { page: "settings", label: "Settings", group: "settings" },
] as const;

// NavPage is a page of the primary nav.
export type NavPage = (typeof navigation)[number]["page"];

// phoneBarPages are the five pages along the bottom of a phone. Settings is in
// the top bar instead, so the bar keeps five.
export const phoneBarPages = navigation.filter(item => item.group !== "settings").map(item => item.page);

// Route is where an address points: the view to show, the job it opens, and
// for Settings the page.
export type Route = { view: string; jobID: string; page?: string };

const pages = new Set(["inbox", "dashboard", "jobs", "automations", "new", "runners"]);
const settingsPageNames = new Set(settingsPages.map(([page]) => page));

// #/dashboard shows the numbers and is where the app opens, #/inbox lists what waits on you, #/jobs lists jobs,
// #/jobs/<id> opens one, #/automations lists automations, #/new starts a job, #/runners lists runners and
// #/settings/<page> shows one page of settings.
export function routeFromHash(hash: string, role: UserRole = UserRole.ADMIN): Route {
  const value = hash.replace(/^#\//, "");
  if (value.startsWith("jobs/") && value.slice(5)) {
    try {
      return { view: "job", jobID: decodeURIComponent(value.slice(5)) };
    } catch {
      return { view: "jobs", jobID: "" };
    }
  }
  if (value === "jobs/") return { view: "jobs", jobID: "" };
  if (value === "settings" || value.startsWith("settings/")) {
    const rawPage = value.slice("settings/".length);
    const page = rawPage === "presets" ? "pipelines" : rawPage;
    const allowed = new Set(visibleSettingsPages(role).map(([name]) => name));
    const fallback = defaultSettingsPage(role);
    return { view: "settings", jobID: "", page: settingsPageNames.has(page) && allowed.has(page) ? page : fallback };
  }
  return { view: pages.has(value) ? value : "dashboard", jobID: "" };
}

// redirectFor is the hash a route moved to, or "" when it has not moved. The
// old setup page is now the Settings overview, and #/settings/presets moved to
// #/settings/pipelines.
export function redirectFor(hash: string, role: UserRole = UserRole.ADMIN): string {
  const value = hash.replace(/^#\/?/, "");
  if (value === "setup" || value.startsWith("setup/")) return settingsHref(defaultSettingsPage(role));
  if (value === "settings/presets") return settingsHref("pipelines");
  if (role === UserRole.VIEWER && value === "new") return "#/jobs";
  const route = routeFromHash(hash, role);
  if (route.view === "settings" && route.page && hash !== settingsHref(route.page)) return settingsHref(route.page);
  return "";
}

// galleryHash is the primitives gallery. Nothing links to it.
export const galleryHash = "#/gallery";

export function jobHref(id: string): string {
  return `#/jobs/${encodeURIComponent(id)}`;
}

export function settingsHref(page: string): string {
  return `#/settings/${page}`;
}

// navHref is where a nav item goes. Settings opens the first page the role may see.
export function navHref(page: string, role: UserRole = UserRole.ADMIN): string {
  return page === "settings" ? settingsHref(defaultSettingsPage(role)) : `#/${page}`;
}

// navPage is the nav item a route lights up: a job and the new job form are
// part of Jobs.
export function navPage(route: Route): string {
  return route.view === "job" || route.view === "new" ? "jobs" : route.view;
}
