// The Jobs list's model: which group each job falls in and in what order, what
// each view and filter keeps, what each tab counts, what is kept between visits,
// and what a job's latest attempt says about each of its steps.
import { expect, test } from "vitest";
import { facetOptions, freshList, groupJobs, matchesFilters, parseKept, parseSavedViews, stateOfTab, suggestedLabel, tabsOf, currentTab, views, type SavedView } from "@/jobs/list";
import { latestSteps } from "@/jobs/steps";
import { getJob, job, JobState, pipelineStep, run, RunState, runnerJob, StepState } from "./test-fixtures";

const at = (minutesAgo: number) => new Date(Date.UTC(2026, 10, 24, 12, 0) - minutesAgo * 60_000).toISOString();

const jobs = [
  job({ id: "j_review", state: JobState.PR_READY, pullRequest: { number: 7 }, repository: "acme/web", pipeline: "default", source: "linear", createdBy: "priya", updatedAt: at(60) }),
  job({ id: "j_gate", state: JobState.WAITING, gate: { step: "deploy", waitingSince: at(90) }, repository: "acme/api", pipeline: "deploy", source: "api", createdBy: "deploy-bot", updatedAt: at(5) }),
  job({ id: "j_failed_old", state: JobState.FAILED, repository: "acme/api", pipeline: "default", source: "web", createdBy: "maya", updatedAt: at(300) }),
  job({ id: "j_failed_new", state: JobState.FAILED, repository: "acme/web", pipeline: "nightly", source: "schedule", createdBy: "nightly", updatedAt: at(30) }),
  job({ id: "j_queued", state: JobState.QUEUED, repository: "acme/web", pipeline: "default", source: "web", createdBy: "maya", harness: "codex", createdAt: at(50), updatedAt: at(50) }),
  job({ id: "j_ci", state: JobState.PR_READY, pullRequest: { number: 8, waitsForChecks: true }, repository: "acme/api", pipeline: "default", source: "linear", createdBy: "priya", createdAt: at(40), updatedAt: at(2) }),
  job({ id: "j_running_new", state: JobState.RUNNING, repository: "acme/api", pipeline: "default", source: "web", createdBy: "maya", createdAt: at(10), updatedAt: at(1) }),
  job({ id: "j_running_old", state: JobState.RUNNING, repository: "acme/api", pipeline: "default", source: "api", createdBy: "deploy-bot", harness: "claude", createdAt: at(20), updatedAt: at(1) }),
  job({ id: "j_done", state: JobState.DONE, repository: "acme/web", pipeline: "default", source: "schedule", createdBy: "weekly-deps", updatedAt: at(120) }),
  job({ id: "j_cancelled", state: JobState.CANCELLED, repository: "acme/api", pipeline: "default", source: "api", createdBy: "maya", updatedAt: at(20) }),
];

const ids = (list: { id: string }[]) => list.map(item => item.id);

test("jobs fall in their groups in reading order, what waits on a person first, each group in the order it is worked", () => {
  expect(groupJobs(jobs).map(group => [group.label, ids(group.jobs)])).toStrictEqual([
    ["Needs a person", ["j_gate", "j_review"]],
    ["Failed", ["j_failed_new", "j_failed_old"]],
    ["On the line", ["j_running_old", "j_running_new", "j_ci", "j_queued"]],
    ["Finished", ["j_cancelled", "j_done"]],
  ]);
  expect(groupJobs(jobs.filter(item => item.state === JobState.FAILED)).map(group => group.id), "a group with no job is left out").toStrictEqual(["failed"]);
});

test("each view keeps its jobs", () => {
  const kept = Object.fromEntries(views.map(view => [view.id, ids(jobs.filter(item => view.matches(item, { me: "maya" })))]));
  expect(kept).toStrictEqual({
    all: ids(jobs),
    mine: ["j_failed_old", "j_queued", "j_running_new", "j_cancelled"],
    needs_person: ["j_review", "j_gate"],
    on_the_line: ["j_queued", "j_ci", "j_running_new", "j_running_old"],
    failed: ["j_failed_old", "j_failed_new"],
    automations: ["j_failed_new", "j_done"],
  });
  expect(jobs.filter(item => views[1].matches(item, { me: "" })), "no one signed in started nothing").toStrictEqual([]);
});

test("each filter keeps the jobs with its value, and every filter set must hold", () => {
  const keep = (filters: Parameters<typeof matchesFilters>[1]) => ids(jobs.filter(item => matchesFilters(item, filters)));
  expect(keep({ project: "acme/web" })).toStrictEqual(["j_review", "j_failed_new", "j_queued", "j_done"]);
  expect(keep({ pipeline: "deploy" })).toStrictEqual(["j_gate"]);
  expect(keep({ source: "linear" })).toStrictEqual(["j_review", "j_ci"]);
  expect(keep({ harness: "codex" })).toStrictEqual(["j_queued"]);
  expect(keep({ startedBy: "priya" })).toStrictEqual(["j_review", "j_ci"]);
  expect(keep({ state: "waiting_for_ci" })).toStrictEqual(["j_ci"]);
  expect(keep({ project: "acme/api", source: "api", state: "running" })).toStrictEqual(["j_running_old"]);
  expect(keep({})).toStrictEqual(ids(jobs));
});

test("a filter offers the values the jobs have, in an order that does not move about, and keeps the chosen one", () => {
  expect(facetOptions(jobs, "project")).toStrictEqual([{ value: "acme/api", label: "acme/api" }, { value: "acme/web", label: "acme/web" }]);
  expect(facetOptions(jobs, "source").map(option => option.label), "known sources first, in a fixed order").toStrictEqual(["Web", "API", "Schedule", "Linear"]);
  expect(facetOptions(jobs, "harness").map(option => option.value), "a job that asked for no harness offers none").toStrictEqual(["claude", "codex"]);
  expect(facetOptions(jobs, "state").map(option => option.label)).toStrictEqual(["Needs approval", "Needs you", "Failed", "Running", "Waiting for CI", "Queued", "Done", "Cancelled"]);
  expect(facetOptions(jobs, "pipeline", "retired").map(option => option.value), "a chosen value no job has any more stays").toContain("retired");
  expect(facetOptions([], "harness")).toStrictEqual([]);
});

const saved: SavedView[] = [{ id: "v1", label: "Web failures", view: "failed", filters: { project: "acme/web" } }];

test("each tab counts the jobs choosing it shows: a view within the filters set, a saved view within its own", () => {
  const state = { view: "all" as const, filters: { source: "api" } };
  const tabs = tabsOf(jobs, state, saved, { me: "maya" });
  expect(tabs.map(tab => [tab.label, tab.count])).toStrictEqual([
    ["All", 3], ["Started by me", 1], ["Needs a person", 1], ["On the line", 1], ["Failed", 0], ["From automations", 0], ["Web failures", 1],
  ]);
  expect(tabs.map(tab => tab.saved)).toStrictEqual([false, false, false, false, false, false, true]);
});

test("choosing a view keeps the filters; choosing a saved view brings its own, and the saved view is the tab shown", () => {
  const state = { view: "all" as const, filters: { source: "api" } };
  expect(stateOfTab("failed", state, saved)).toStrictEqual({ view: "failed", filters: { source: "api" } });
  const chosen = stateOfTab("v1", state, saved);
  expect(chosen).toStrictEqual({ view: "failed", filters: { project: "acme/web" } });
  expect(currentTab(chosen, saved)).toBe("v1");
  expect(currentTab({ view: "failed", filters: { project: "acme/web", source: "web" } }, saved), "a narrower list is the view, not the saved view").toBe("failed");
  expect(stateOfTab("gone", state, saved), "a tab that is gone changes nothing").toBe(state);
});

test("a saved view is offered a name from its view and its filters", () => {
  expect(suggestedLabel({ view: "failed", filters: { project: "acme/web", source: "linear" } })).toBe("Failed, acme/web, Linear");
  expect(suggestedLabel({ view: "all", filters: { state: "waiting" } })).toBe("Needs approval");
});

test("the list a person left is read back from storage, and what is not well formed starts afresh", () => {
  const kept = { view: "failed", filters: { project: "acme/web", colour: "red", source: 3 }, selected: "j_1", ended: 100 };
  expect(parseKept(JSON.stringify(kept))).toStrictEqual({ view: "failed", filters: { project: "acme/web" }, selected: "j_1", ended: 100 });
  expect(parseKept(JSON.stringify({ view: "board", ended: 5000 }))).toStrictEqual({ ...freshList, ended: 200 });
  expect(parseKept(JSON.stringify({ ended: 1 })).ended).toBe(50);
  for (const text of [null, "", "{", "[]", "7"]) expect(parseKept(text), String(text)).toStrictEqual(freshList);
});

test("saved views are read back from storage, and one without a name or a filter is dropped", () => {
  const stored = [
    { id: "v1", label: " Web failures ", view: "failed", filters: { project: "acme/web" } },
    { id: "v2", label: "Nothing", view: "all", filters: {} },
    { id: "v3", label: "", view: "all", filters: { project: "acme/web" } },
    { label: "No id", filters: { project: "acme/web" } },
    "v4",
  ];
  expect(parseSavedViews(JSON.stringify(stored))).toStrictEqual([{ id: "v1", label: "Web failures", view: "failed", filters: { project: "acme/web" } }]);
  expect(parseSavedViews("not json")).toStrictEqual([]);
});

const planned = ["checkout", "implement", "review", "merge"].map(name => pipelineStep({ name }));
const states = (steps: ReturnType<typeof latestSteps>) => steps.map(step => [step.name, step.state]);

test("a job no runner has taken plans every step of its pipeline", () => {
  const detail = getJob({ job: job({ id: "j_1", state: JobState.QUEUED }), steps: planned });
  expect(states(latestSteps(detail))).toStrictEqual([["checkout", "pending"], ["implement", "pending"], ["review", "pending"], ["merge", "pending"]]);
});

test("while a run goes, the step its runner is on runs and the steps before it have passed", () => {
  const detail = getJob({ job: job({ id: "j_1", state: JobState.RUNNING }), steps: planned, runs: [run({ id: "run_1", state: RunState.RUNNING })] });
  const steps = latestSteps(detail, runnerJob({ step: "implement", stepStartedAt: at(3) }));
  expect(states(steps)).toStrictEqual([["checkout", "succeeded"], ["implement", "running"], ["review", "pending"], ["merge", "pending"]]);
  expect(steps[1].startedAt).toBe(Date.parse(at(3)));
  expect(states(latestSteps(detail)), "before the runner names a step, none has started").toStrictEqual([["checkout", "pending"], ["implement", "pending"], ["review", "pending"], ["merge", "pending"]]);
});

test("a run that ended says what each step did, of the latest attempt only", () => {
  const failed = run({ id: "run_1", state: RunState.FAILED, steps: [{ name: "checkout" }, { name: "implement", state: StepState.FAILED }] });
  const passed = run({ id: "run_2", state: RunState.SUCCEEDED, steps: [{ name: "checkout" }, { name: "implement" }, { name: "review" }, { name: "merge" }] });
  expect(states(latestSteps(getJob({ job: job({ id: "j_1", state: JobState.FAILED }), steps: planned, runs: [failed] })))).toStrictEqual([["checkout", "succeeded"], ["implement", "failed"], ["review", "skipped"], ["merge", "skipped"]]);
  expect(states(latestSteps(getJob({ job: job({ id: "j_1", state: JobState.DONE }), steps: planned, runs: [failed, passed] })))).toStrictEqual([["checkout", "succeeded"], ["implement", "succeeded"], ["review", "succeeded"], ["merge", "succeeded"]]);
});

test("a merge a person still has to make is held, and one that waits for checks has passed", () => {
  const passed = run({ id: "run_1", state: RunState.SUCCEEDED, steps: [{ name: "checkout" }, { name: "implement" }, { name: "review" }, { name: "merge" }] });
  const held = getJob({ job: job({ id: "j_1", state: JobState.PR_READY, pullRequest: { number: 4 } }), steps: planned, runs: [passed] });
  expect(latestSteps(held).at(-1)?.state).toBe("held");
  const checks = getJob({ job: job({ id: "j_1", state: JobState.PR_READY, pullRequest: { number: 4, waitsForChecks: true } }), steps: planned, runs: [passed] });
  expect(latestSteps(checks).at(-1)?.state).toBe("succeeded");
});
