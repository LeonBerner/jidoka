import { jobHref, navHref, navigation, settingsHref } from "./routes.js";
import { visibleSettingsPages } from "./settings.js";
import { shortcutKeys } from "./shortcuts.js";

// The command palette's commands, as data. A command either goes somewhere
// (href) or approves a gate (approve, the job's ID). group names the heading
// it sits under; keys is its keyboard shortcut, if it has one.

// paletteJobsPath is the jobs the palette searches: the most recently changed.
export const paletteJobsPath = "/api/v1/tickets?sort=updated&limit=100";

// jobResultLimit caps the jobs a search lists, so pages and gates stay in view.
export const jobResultLimit = 8;

const jobIDPattern = /^t_[\w-]+$/;

// paletteCommands is every command the palette can run for this person, before
// any search. inbox is the inbox's items; jobs, the jobs to search.
export function paletteCommands({ role = "admin", inbox = [], jobs = [], apple } = {}) {
  const gates = inbox.filter(item => item.kind === "gate").map(({ ticket }) => ({
    id: `approve:${ticket.id}`,
    group: "Waiting on you",
    label: `Approve “${ticket.title}”`,
    detail: [ticket.gate?.step, ticket.repo].filter(Boolean).join(" in "),
    keywords: `gate ${ticket.id}`,
    approve: ticket.id,
  }));
  const actions = role === "viewer" ? [] : [{ id: "new-job", group: "Actions", label: "Start a new job", keywords: "create run", keys: shortcutKeys("new-job", apple), href: "#/new" }];
  const pages = navigation.filter(item => item.page !== "settings").map(item => ({ id: `page:${item.page}`, group: "Pages", label: item.label, href: navHref(item.page, role) }));
  const settings = visibleSettingsPages(role).map(([page, label]) => ({ id: `settings:${page}`, group: "Settings", label, keywords: "settings", href: settingsHref(page) }));
  const found = jobs.map(job => ({ id: `job:${job.id}`, group: "Jobs", label: job.title || job.id, detail: `${job.id} in ${job.repo}`, href: jobHref(job.id), job: true }));
  return [...gates, ...actions, ...pages, ...settings, ...found];
}

// filterCommands is what a search shows: every command whose words hold each
// word of the query, in group order, the best match first in each group. With
// no query it lists all but the jobs. A query shaped like a job ID that no
// listed job has still offers to open that job.
export function filterCommands(commands, query = "") {
  const terms = query.toLowerCase().split(/\s+/).filter(Boolean);
  if (!terms.length) return commands.filter(command => !command.job);
  const phrase = terms.join(" ");
  const rank = command => {
    const label = command.label.toLowerCase();
    return label.startsWith(phrase) ? 0 : label.includes(phrase) ? 1 : 2;
  };
  const groups = [...new Set(commands.map(command => command.group))];
  const matched = commands.filter(command => {
    const words = `${command.label} ${command.detail || ""} ${command.keywords || ""}`.toLowerCase();
    return terms.every(term => words.includes(term));
  });
  const results = groups.flatMap(group => {
    const inGroup = matched.filter(command => command.group === group).sort((a, b) => rank(a) - rank(b));
    return group === "Jobs" ? inGroup.slice(0, jobResultLimit) : inGroup;
  });
  const id = query.trim();
  if (jobIDPattern.test(id) && !results.some(command => command.href === jobHref(id))) {
    results.push({ id: `job:${id}`, group: "Jobs", label: `Open job ${id}`, href: jobHref(id), job: true });
  }
  return results;
}
