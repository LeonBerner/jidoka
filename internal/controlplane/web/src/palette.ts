import { UserRole } from "@/gen/jidoka/v1/identity_pb";
import type { Job } from "@/gen/jidoka/v1/jobs_pb";
import type { InboxItem } from "./inbox";
import { jobHref, navHref, navigation, settingsHref } from "./routes";
import { visibleSettingsPages } from "./settings";
import { shortcutKeys } from "./shortcuts";

// The command palette's commands, as data. Every command goes somewhere
// (href); none of them decides a gate. group names the heading it sits under;
// keys is its keyboard shortcut, if it has one.

export type PaletteCommand = {
  id: string;
  group: string;
  label: string;
  detail?: string;
  keywords?: string;
  keys?: string[];
  href: string;
  job?: boolean;
};

// jobResultLimit caps the jobs a search lists, so pages and gates stay in view.
export const jobResultLimit = 8;

const jobIDPattern = /^j_[\w-]+$/;

// paletteCommands is every command the palette can run for this person, before
// any search. inbox is the inbox's items; jobs, the jobs to search.
export function paletteCommands({ role = UserRole.ADMIN, inbox = [], jobs = [], apple }: { role?: UserRole; inbox?: InboxItem[]; jobs?: Job[]; apple?: boolean } = {}): PaletteCommand[] {
  // A gate opens its job, where the gate panel shows the question, the details
  // and the reason before anyone approves or denies it.
  const gates = inbox.filter(item => item.kind === "gate").map(({ job }): PaletteCommand => ({
    id: `gate:${job.id}`,
    group: "Waiting on you",
    label: job.title || job.id,
    detail: ["Gate", job.gate?.step, job.repository && `in ${job.repository}`].filter(Boolean).join(" "),
    keywords: `gate approve deny ${job.id}`,
    href: jobHref(job.id),
  }));
  const actions: PaletteCommand[] = role === UserRole.VIEWER ? [] : [{ id: "new-job", group: "Actions", label: "Start a new job", keywords: "create run", keys: shortcutKeys("new-job", apple), href: "#/new" }];
  const pages = navigation.filter(item => item.page !== "settings").map(item => ({ id: `page:${item.page}`, group: "Pages", label: item.label, href: navHref(item.page, role) }));
  const settings = visibleSettingsPages(role).map(([page, label]) => ({ id: `settings:${page}`, group: "Settings", label, keywords: "settings", href: settingsHref(page) }));
  const found = jobs.map(job => ({ id: `job:${job.id}`, group: "Jobs", label: job.title || job.id, detail: `${job.id} in ${job.repository}`, href: jobHref(job.id), job: true }));
  return [...gates, ...actions, ...pages, ...settings, ...found];
}

// filterCommands is what a search shows: every command whose words hold each
// word of the query, in group order, the best match first in each group. With
// no query it lists all but the jobs. A query shaped like a job ID that no
// listed job has still offers to open that job.
export function filterCommands(commands: PaletteCommand[], query = ""): PaletteCommand[] {
  const terms = query.toLowerCase().split(/\s+/).filter(Boolean);
  if (!terms.length) return commands.filter(command => !command.job);
  const phrase = terms.join(" ");
  const rank = (command: PaletteCommand) => {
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
