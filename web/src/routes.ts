import { UserRole } from "@/gen/jidoka/v1/identity_pb";
import { defaultSettingsPage, openSettingsPages, resolveSettingsPage, settingsTopic } from "@/shared/settings-pages";

// docs/design-system.md (Information architecture) says why the nav has this order.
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

export type NavPage = (typeof navigation)[number]["page"];

export type NavGroup = (typeof navigation)[number]["group"];

export const groupHeadings: Partial<Record<NavGroup, string>> = { factory: "Factory", operate: "Operate" };

export const phoneBarPages: NavPage[] = ["home", "jobs", "pipelines", "runners", "insights"];

export type View = NavPage | "job" | "pipeline" | "eval" | "new";

export type Route = { view: View; jobID: string; page?: string; pipeline?: string; eval?: string; from?: string };

const views = new Set<string>([...navigation.map(item => item.page), "new"]);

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

export function redirectFor(hash: string, role: UserRole = UserRole.ADMIN): string {
  const value = hash.replace(/^#\/?/, "");
  if (role === UserRole.VIEWER && (value === "new" || value.startsWith("new?"))) return "#/jobs";
  const route = routeFromHash(hash, role);
  if (route.view === "settings" && route.page && hash !== settingsHref(route.page)) return settingsHref(route.page);
  return "";
}

export const galleryHash = "#/gallery";

export function jobHref(id: string): string {
  return `#/jobs/${encodeURIComponent(id)}`;
}

export function newJobHref(from = ""): string {
  return from ? `#/new?from=${encodeURIComponent(from)}` : "#/new";
}

export function startOnPipelineHref(name: string): string {
  return `#/new?pipeline=${encodeURIComponent(name)}`;
}

export function pipelineHref(name: string): string {
  return `#/pipelines/${encodeURIComponent(name)}`;
}

export function evalHref(name: string): string {
  return `#/evals/${encodeURIComponent(name)}`;
}

export function shortEvalName(name: string): string {
  return name.slice(0, 7);
}

export function settingsHref(page: string): string {
  return `#/settings/${page}`;
}

export function navHref(page: NavPage, role: UserRole = UserRole.ADMIN): string {
  return page === "settings" ? settingsHref(defaultSettingsPage(role)) : `#/${page}`;
}

export function navPage(route: Route): NavPage {
  if (route.view === "pipeline") return "pipelines";
  if (route.view === "eval") return "evals";
  return route.view === "job" || route.view === "new" ? "jobs" : route.view;
}

export type Crumb = { label: string; href?: string };

const settingsLabels = new Map(openSettingsPages().map(entry => [entry.page, entry.label]));

function settingsTrail(page = ""): Crumb[] {
  const label = settingsLabels.get(page);
  if (!label) return [];
  const topic = settingsTopic(page);
  return topic === page ? [{ label }] : [{ label: settingsLabels.get(topic) ?? topic, href: settingsHref(topic) }, { label }];
}

const subpages: Partial<Record<View, (route: Route) => Crumb[]>> = {
  job: route => route.jobID ? [{ label: route.jobID }] : [],
  pipeline: route => route.pipeline ? [{ label: route.pipeline }] : [],
  eval: route => route.eval ? [{ label: shortEvalName(route.eval) }] : [],
  new: () => [{ label: "New job" }],
  settings: route => settingsTrail(route.page),
};

export function breadcrumbs(route: Route, role: UserRole = UserRole.ADMIN): Crumb[] {
  const page = navPage(route);
  const item = navigation.find(entry => entry.page === page) ?? navigation[0];
  const heading = groupHeadings[item.group];
  const trail: Crumb[] = heading ? [{ label: heading }] : [];
  const under = subpages[route.view]?.(route) ?? [];
  if (!under.length) return [...trail, { label: item.label }];
  return [...trail, { label: item.label, href: navHref(item.page, role) }, ...under];
}
