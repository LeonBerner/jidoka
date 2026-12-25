import { UserRole } from "@/gen/jidoka/v1/identity_pb";
import { JobSort, type Job, type ListJobsRequestSchema } from "@/gen/jidoka/v1/jobs_pb";
import type { InboxItem } from "@/shared/inbox";
import { jobHref, navHref, navigation, settingsHref } from "@/routes";
import { openSettingsPages } from "@/shared/settings-pages";
import { shortcutKeys } from "@/components/shortcuts";
import type { MessageInitShape } from "@bufbuild/protobuf";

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

export const jobResultLimit = 8;

const jobIDPattern = /^j_[\w-]+$/;

export function paletteCommands({ role = UserRole.ADMIN, inbox = [], jobs = [], apple }: { role?: UserRole; inbox?: InboxItem[]; jobs?: Job[]; apple?: boolean } = {}): PaletteCommand[] {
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
  const settings = openSettingsPages(role).map(({ page, label }) => ({ id: `settings:${page}`, group: "Settings", label, keywords: "settings", href: settingsHref(page) }));
  const found = jobs.map(job => ({ id: `job:${job.id}`, group: "Jobs", label: job.title || job.id, detail: `${job.id} in ${job.repository}`, href: jobHref(job.id), job: true }));
  return [...gates, ...actions, ...pages, ...settings, ...found];
}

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

export function recentJobsRequest(limit: number): MessageInitShape<typeof ListJobsRequestSchema> {
  return { sort: JobSort.UPDATED, limit };
}
