// The Jobs list as data: the views across its top, the filters under them and
// the groups its rows fall into. Each is a table, so a new view, filter or
// group is a row here and not a branch in the screen.
import { JobState, type Job } from "@/gen/jidoka/v1/jobs_pb";
import { timestampMillis } from "@/lib/timestamp";
import { jobState, orderSources, sourceLabel, stateLabels, type JobStateName } from "../jobs";

// GroupId is the part of the list a job sits in, by what it needs.
export type GroupId = "needs_person" | "failed" | "on_the_line" | "finished";

const groupOfState: Record<JobStateName, GroupId> = {
  waiting: "needs_person",
  needs_you: "needs_person",
  failed: "failed",
  running: "on_the_line",
  waiting_for_ci: "on_the_line",
  queued: "on_the_line",
  done: "finished",
  cancelled: "finished",
};

export function groupOf(job: Job): GroupId {
  return groupOfState[jobState(job)];
}

type Order = (a: Job, b: Job) => number;

// since is when a job began to be as it is: the wait at its gate, or its last change.
const since = (job: Job) => timestampMillis(job.state === JobState.WAITING ? job.gate?.waitingSince ?? job.updatedAt : job.updatedAt) || 0;
const created = (job: Job) => timestampMillis(job.createdAt) || 0;
const byId: Order = (a, b) => (a.id < b.id ? -1 : a.id > b.id ? 1 : 0);
const lineRank: Partial<Record<JobStateName, number>> = { running: 0, waiting_for_ci: 1, queued: 2 };

const longestWaiting: Order = (a, b) => since(a) - since(b) || byId(a, b);
const latest: Order = (a, b) => since(b) - since(a) || byId(a, b);
const nextOnTheLine: Order = (a, b) => (lineRank[jobState(a)] ?? 0) - (lineRank[jobState(b)] ?? 0) || created(a) - created(b) || byId(a, b);

// groups are the list's parts in the order they read. What waits on a person
// leads, the longest wait first. Work on the line runs first, then waits for
// CI, then for a runner, each the oldest first.
export const groups: readonly { id: GroupId; label: string; order: Order }[] = [
  { id: "needs_person", label: "Needs a person", order: longestWaiting },
  { id: "failed", label: "Failed", order: latest },
  { id: "on_the_line", label: "On the line", order: nextOnTheLine },
  { id: "finished", label: "Finished", order: latest },
];

export type Group = { id: GroupId; label: string; jobs: Job[] };

// groupJobs puts jobs in their groups, in reading order, and leaves out a
// group with no job.
export function groupJobs(jobs: Job[]): Group[] {
  return groups
    .map(({ id, label, order }) => ({ id, label, jobs: jobs.filter(job => groupOf(job) === id).sort(order) }))
    .filter(group => group.jobs.length > 0);
}

// ViewContext is what a view needs to know besides the job: who is looking.
export type ViewContext = { me: string };

type View = { id: string; label: string; matches: (job: Job, context: ViewContext) => boolean };

// views are the tabs across the top of the list.
export const views = [
  { id: "all", label: "All", matches: () => true },
  { id: "mine", label: "Started by me", matches: (job, { me }) => me !== "" && job.createdBy === me },
  { id: "needs_person", label: "Needs a person", matches: job => groupOf(job) === "needs_person" },
  { id: "on_the_line", label: "On the line", matches: job => groupOf(job) === "on_the_line" },
  { id: "failed", label: "Failed", matches: job => groupOf(job) === "failed" },
  { id: "automations", label: "From automations", matches: job => job.source === "schedule" },
] as const satisfies readonly View[];

export type ViewId = (typeof views)[number]["id"];

const viewIds = new Set<string>(views.map(view => view.id));

function viewOf(id: ViewId): View {
  return views.find(view => view.id === id) ?? views[0];
}

// The order states are offered in: the order of the groups they fall in.
const stateOrder: JobStateName[] = ["waiting", "needs_you", "failed", "running", "waiting_for_ci", "queued", "done", "cancelled"];

type Facet = {
  id: string;
  label: string;
  // any is the choice that filters nothing.
  any: string;
  valueOf: (job: Job) => string;
  // name is what a value reads as, when it is not the value itself.
  name?: (value: string) => string;
  // order puts the values in the order they are offered, when it is not alphabetical.
  order?: (values: string[]) => string[];
};

// facets are the filters under the views. Each keeps the jobs with one value.
export const facets = [
  { id: "project", label: "Project", any: "Any project", valueOf: job => job.repository },
  { id: "pipeline", label: "Pipeline", any: "Any pipeline", valueOf: job => job.pipeline },
  { id: "source", label: "Source", any: "Any source", valueOf: job => job.source, name: sourceLabel, order: orderSources },
  { id: "harness", label: "Harness", any: "Any harness", valueOf: job => job.harness },
  { id: "startedBy", label: "Started by", any: "Anyone", valueOf: job => job.createdBy },
  { id: "state", label: "State", any: "Any state", valueOf: job => jobState(job), name: value => stateLabels[value as JobStateName] ?? value, order: values => stateOrder.filter(state => values.includes(state)) },
] as const satisfies readonly Facet[];

export type FacetId = (typeof facets)[number]["id"];

// Filters are the value each facet keeps. A facet left out keeps every job.
export type Filters = Partial<Record<FacetId, string>>;

export function matchesFilters(job: Job, filters: Filters): boolean {
  return facets.every(facet => !filters[facet.id] || facet.valueOf(job) === filters[facet.id]);
}

export function hasFilters(filters: Filters): boolean {
  return facets.some(facet => Boolean(filters[facet.id]));
}

function sameFilters(a: Filters, b: Filters): boolean {
  return facets.every(facet => (a[facet.id] ?? "") === (b[facet.id] ?? ""));
}

export type Option = { value: string; label: string };

// facetOptions is what a facet offers: every value the jobs have for it, and
// the chosen one even when no job has it any more.
export function facetOptions(jobs: Job[], id: FacetId, chosen = ""): Option[] {
  const facet: Facet = facets.find(item => item.id === id) ?? facets[0];
  const values = [...new Set([...jobs.map(facet.valueOf), chosen].filter(Boolean))];
  const ordered = facet.order ? facet.order(values) : values.sort((a, b) => a.localeCompare(b));
  return ordered.map(value => ({ value, label: facet.name?.(value) ?? value }));
}

// ListState is what the list shows: a view, narrowed by filters.
export type ListState = { view: ViewId; filters: Filters };

// A SavedView is a view and its filters kept under a name.
export type SavedView = ListState & { id: string; label: string };

export function matchesState(job: Job, { view, filters }: ListState, context: ViewContext): boolean {
  return viewOf(view).matches(job, context) && matchesFilters(job, filters);
}

// Tab is one tab across the top: a view or a saved view, and how many jobs
// choosing it shows.
export type Tab = { id: string; label: string; count: number; saved: boolean };

// stateOfTab is what choosing a tab shows. A view keeps the filters that are
// set; a saved view brings its own.
export function stateOfTab(id: string, state: ListState, saved: SavedView[]): ListState {
  const view = saved.find(item => item.id === id);
  if (view) return { view: view.view, filters: view.filters };
  return viewIds.has(id) ? { view: id as ViewId, filters: state.filters } : state;
}

// tabsOf are the views, then the saved views, each counting the jobs choosing it would show.
export function tabsOf(jobs: Job[], state: ListState, saved: SavedView[], context: ViewContext): Tab[] {
  const count = (shown: ListState) => jobs.filter(job => matchesState(job, shown, context)).length;
  return [
    ...views.map(view => ({ id: view.id, label: view.label, count: count(stateOfTab(view.id, state, saved)), saved: false })),
    ...saved.map(view => ({ id: view.id, label: view.label, count: count(view), saved: true })),
  ];
}

// currentTab is the tab that names what the list shows: the saved view with
// this view and these filters, or else the view.
export function currentTab(state: ListState, saved: SavedView[]): string {
  return saved.find(view => view.view === state.view && sameFilters(view.filters, state.filters))?.id ?? state.view;
}

// suggestedLabel is a name for the list as it stands: the view, unless it is
// All, and the value of each filter.
export function suggestedLabel({ view, filters }: ListState): string {
  const values = facets.flatMap(facet => {
    const value = filters[facet.id];
    if (!value) return [];
    const named: Facet = facet;
    return [named.name?.(value) ?? value];
  });
  return [...(view === "all" ? [] : [viewOf(view).label]), ...values].join(", ");
}

// How many jobs that ended the list shows at first, how many more each Show
// older jobs adds, and the most the API sends.
export const endedPage = 50;
export const endedMost = 200;

// Kept is the list as a person left it during a visit: the view, the filters,
// the job they had selected and how many jobs that ended they asked to see.
export type Kept = ListState & { selected: string; ended: number };

export const freshList: Kept = { view: "all", filters: {}, selected: "", ended: endedPage };

const isRecord = (value: unknown): value is Record<string, unknown> => typeof value === "object" && value !== null && !Array.isArray(value);

function readJson(text: string | null): unknown {
  if (!text) return undefined;
  try {
    return JSON.parse(text);
  } catch {
    return undefined;
  }
}

function filtersOf(value: unknown): Filters {
  if (!isRecord(value)) return {};
  const filters: Filters = {};
  for (const facet of facets) {
    const chosen = value[facet.id];
    if (typeof chosen === "string" && chosen) filters[facet.id] = chosen;
  }
  return filters;
}

const viewIdOf = (value: unknown): ViewId => (typeof value === "string" && viewIds.has(value) ? value as ViewId : "all");

// parseKept reads the list a person left from storage, keeping what is
// well formed and starting afresh on the rest.
export function parseKept(text: string | null): Kept {
  const value = readJson(text);
  if (!isRecord(value)) return freshList;
  const ended = typeof value.ended === "number" && Number.isInteger(value.ended) ? Math.min(endedMost, Math.max(endedPage, value.ended)) : endedPage;
  return {
    view: viewIdOf(value.view),
    filters: filtersOf(value.filters),
    selected: typeof value.selected === "string" ? value.selected : "",
    ended,
  };
}

// parseSavedViews reads the saved views from storage. One that is not well
// formed, or has no filter, is dropped.
export function parseSavedViews(text: string | null): SavedView[] {
  const value = readJson(text);
  if (!Array.isArray(value)) return [];
  return value.flatMap(item => {
    if (!isRecord(item) || typeof item.id !== "string" || !item.id || typeof item.label !== "string" || !item.label.trim()) return [];
    const filters = filtersOf(item.filters);
    if (!hasFilters(filters)) return [];
    return [{ id: item.id, label: item.label.trim(), view: viewIdOf(item.view), filters }];
  });
}
