import { expect, test } from "vitest";
import * as api from "./test-fixtures.js";

import * as jobs from "@/jobs";

const load = async () => ({ ...jobs, ...api });

test("job states read as the UI's job states, keeping waiting and pr_ready distinct from done", async () => {
  const { jobState, stateLabels, isFinished, job, JobState } = await load();
  expect(jobState(job({ state: JobState.QUEUED }))).toBe("queued");
  expect(jobState(job({ state: JobState.RUNNING }))).toBe("running");
  expect(jobState(job({ state: JobState.WAITING }))).toBe("waiting");
  expect(jobState(job({ state: JobState.PR_READY, pullRequest: { number: 4 } }))).toBe("needs_you");
  expect(jobState(job({ state: JobState.PR_READY, pullRequest: { number: 4, waitsForChecks: true } }))).toBe("waiting_for_ci");
  expect(jobState(job({ state: JobState.DONE }))).toBe("done");
  expect(jobState(job({ state: JobState.CANCELLED }))).toBe("cancelled");
  expect(jobState(job({ state: JobState.FAILED }))).toBe("failed");
  expect(jobState(job({ state: JobState.UNSPECIFIED }))).toBe("failed");
  expect(stateLabels.waiting).toBe("Waiting");
  expect(stateLabels.waiting_for_ci).toBe("Waiting for CI");
  expect(stateLabels.needs_you).toBe("Needs you");
  expect(isFinished("waiting")).toBe(false);
  expect(isFinished("waiting_for_ci")).toBe(false);
  expect(isFinished("needs_you")).toBe(true);
  expect(isFinished("queued")).toBe(false);
  expect(isFinished("running")).toBe(false);
});

test("a job another job started reads its state the same way", async () => {
  const { childState, child, JobState } = await load();
  expect(childState(child({ state: JobState.PR_READY }))).toBe("needs_you");
  expect(childState(child({ state: JobState.PR_READY, waitsForChecks: true }))).toBe("waiting_for_ci");
  expect(childState(child({ state: JobState.RUNNING }))).toBe("running");
});

test("jobs list newest first", async () => {
  const { newestFirst, job } = await load();
  const jobs = [job({ id: "a", createdAt: "2026-11-17T10:00:00Z" }), job({ id: "b", createdAt: "2026-11-17T12:00:00Z" })];
  expect(newestFirst(jobs).map(job => job.id)).toStrictEqual(["b", "a"]);
});

test("helpers", async () => {
  const { prLink, formatDuration, job } = await load();
  expect(prLink(job({ pullRequest: { number: 4, url: "https://github.com/owner/repo/pull/4" } }))).toBe("https://github.com/owner/repo/pull/4");
  expect(prLink(job({ pullRequest: { number: 4, url: "https://codeberg.org/o/n/pulls/4" } }))).toBe("https://codeberg.org/o/n/pulls/4");
  expect(prLink(job({ pullRequest: { number: 4 } }))).toBe("");
  expect(prLink(job())).toBe("");
  expect(formatDuration(5088)).toBe("5s");
  expect(formatDuration(125000)).toBe("2m 5s");
  expect(formatDuration(undefined)).toBe("");
});

test("the board puts each job in Queued, Running, Review or Done", async () => {
  const { boardOf, job, JobState } = await load();
  const at = minutes => new Date(Date.UTC(2026, 10, 19, 12, minutes)).toISOString();
  const jobs = [
    job({ id: "q_new", state: JobState.QUEUED, createdAt: at(5), updatedAt: at(5) }),
    job({ id: "q_old", state: JobState.QUEUED, createdAt: at(1), updatedAt: at(1) }),
    job({ id: "r", state: JobState.RUNNING, createdAt: at(2), updatedAt: at(2) }),
    job({ id: "ci", state: JobState.PR_READY, pullRequest: { number: 1, waitsForChecks: true }, createdAt: at(1), updatedAt: at(3) }),
    job({ id: "ok", state: JobState.DONE, createdAt: at(0), updatedAt: at(3) }),
    job({ id: "review", state: JobState.PR_READY, pullRequest: { number: 2 }, createdAt: at(0), updatedAt: at(2) }),
    job({ id: "gate", state: JobState.WAITING, createdAt: at(0), updatedAt: at(3) }),
    job({ id: "held", state: JobState.PR_READY, pullRequest: { number: 3 }, createdAt: at(0), updatedAt: at(4) }),
    job({ id: "bad", state: JobState.FAILED, createdAt: at(0), updatedAt: at(4) }),
    job({ id: "stop", state: JobState.CANCELLED, createdAt: at(0), updatedAt: at(1) }),
  ];
  const board = boardOf(jobs);
  expect(board.queued.map(entry => entry.job.id), "the next to run is on top").toStrictEqual(["q_old", "q_new"]);
  expect(board.running.map(entry => [entry.job.id, entry.state])).toStrictEqual([["ci", "waiting_for_ci"], ["r", "running"]]);
  expect(board.needs_you.map(entry => [entry.job.id, entry.state])).toStrictEqual([["held", "needs_you"], ["gate", "waiting"], ["review", "needs_you"]]);
  expect(board.done.map(entry => [entry.job.id, entry.state])).toStrictEqual([["bad", "failed"], ["ok", "done"], ["stop", "cancelled"]]);
});

test("each running job carries the step it is on and its last action", async () => {
  const { runningJobs } = await load();
  const job = { jobId: "t_1", step: "work", action: "Run go test ./..." };
  const found = runningJobs([{ jobs: [job] }, { jobs: [{ jobId: "t_2" }] }, { jobs: [] }]);
  expect(found.get("t_1")).toBe(job);
  expect([...found.keys()]).toStrictEqual(["t_1", "t_2"]);
});

test("a job's pull request says whether it is open, merged or closed", async () => {
  const { prState, prSummary, job, PullRequestState } = await load();
  const pr = state => job({ pullRequest: { number: 4, state } });
  expect(prState(pr(PullRequestState.OPEN))).toBe("Open");
  expect(prState(pr(PullRequestState.MERGED))).toBe("Merged");
  expect(prState(pr(PullRequestState.CLOSED))).toBe("Closed");
  expect(prState(pr(PullRequestState.UNSPECIFIED))).toBe("");
  expect(prState(job())).toBe("");
  expect(prSummary(pr(PullRequestState.MERGED))).toBe("#4 · Merged");
  expect(prSummary(pr(PullRequestState.UNSPECIFIED))).toBe("#4");
  expect(prSummary(job())).toBe("");
});

test("a job that ended without a pull request has none, not none yet", async () => {
  const { noPullRequest } = await load();
  expect(noPullRequest("queued")).toBe("None yet");
  expect(noPullRequest("running")).toBe("None yet");
  expect(noPullRequest("waiting")).toBe("None yet");
  expect(noPullRequest("needs_you")).toBe("None");
  expect(noPullRequest("done")).toBe("None");
  expect(noPullRequest("failed")).toBe("None");
  expect(noPullRequest("cancelled")).toBe("None");
});

test("a failed job's reason is the last thing Jidoka said", async () => {
  const { failureReason, historyEntry, HistoryKind } = await load();
  const history = [
    historyEntry({ kind: HistoryKind.REQUEST, body: "Fix it" }),
    historyEntry({ kind: HistoryKind.MESSAGE, body: "https://github.com/owner/repo/pull/4" }),
    historyEntry({ kind: HistoryKind.COMMENT, body: "Try again" }),
    historyEntry({ kind: HistoryKind.MESSAGE, body: "Pipeline \"gone\" is not in the factory." }),
    historyEntry({ kind: HistoryKind.COMMENT, body: "Hm" }),
  ];
  expect(failureReason(history)).toBe("Pipeline \"gone\" is not in the factory.");
  expect(failureReason([historyEntry({ kind: HistoryKind.REQUEST, body: "Fix it" })])).toBe("");
  expect(failureReason()).toBe("");
});

test("links in text are split out so they can be clicked", async () => {
  const { linkParts } = await load();
  expect(linkParts("Merged: https://github.com/owner/repo/pull/642")).toStrictEqual([{ text: "Merged: " }, { href: "https://github.com/owner/repo/pull/642" }]);
  expect(linkParts("See https://example.com/a. Then http://example.com/b, and done")).toStrictEqual([
    { text: "See " }, { href: "https://example.com/a" }, { text: ". Then " }, { href: "http://example.com/b" }, { text: ", and done" },
  ]);
  expect(linkParts("(https://example.com/x)")).toStrictEqual([{ text: "(" }, { href: "https://example.com/x" }, { text: ")" }]);
  expect(linkParts("no links here, javascript:alert(1)")).toStrictEqual([{ text: "no links here, javascript:alert(1)" }]);
  expect(linkParts("")).toStrictEqual([]);
});

test("a job's source has a label, and a link only when it is a web link", async () => {
  const { sourceLabel, sourceLink, job } = await load();
  expect(sourceLabel("linear")).toBe("Linear");
  expect(sourceLabel("api")).toBe("API");
  expect(sourceLabel("web")).toBe("Web");
  expect(sourceLabel("schedule")).toBe("Schedule");
  expect(sourceLabel("trigger")).toBe("Trigger");
  expect(sourceLabel("asana"), "a tracker added later shows its name").toBe("Asana");
  expect(sourceLabel("")).toBe("Unknown");
  expect(sourceLink(job({ source: "linear", sourceUrl: "https://linear.app/x/issue/ENG-1" }))).toBe("https://linear.app/x/issue/ENG-1");
  expect(sourceLink(job({ source: "api" }))).toBe("");
  expect(sourceLink(job({ source: "linear", sourceUrl: "javascript:alert(1)" }))).toBe("");
});

test("the source filter offers the sources the jobs came from, in a fixed order", async () => {
  const { sourcesOf, job } = await load();
  expect(sourcesOf(["linear", "api", "zendesk", "web", "linear", ""].map(source => job({ source })))).toStrictEqual(["web", "api", "linear", "zendesk"]);
});

test("filtering by source shows only that source's jobs", async () => {
  const { filterJobs, job, JobState } = await load();
  const jobs = [
    job({ id: "a", source: "linear", state: JobState.RUNNING }),
    job({ id: "b", source: "api", state: JobState.DONE }),
    job({ id: "c", source: "linear", state: JobState.FAILED }),
  ];
  expect(filterJobs(jobs, { source: "linear" }).map(job => job.id)).toStrictEqual(["a", "c"]);
  expect(filterJobs(jobs, {}).map(job => job.id)).toStrictEqual(["a", "b", "c"]);
  expect(filterJobs(jobs, { source: "jira" })).toStrictEqual([]);
});

test("quick filters pick jobs by state, and count within the source", async () => {
  const { filterJobs, quickCounts, job, JobState } = await load();
  const jobs = [
    job({ id: "run", source: "linear", state: JobState.RUNNING }),
    job({ id: "queue", source: "linear", state: JobState.QUEUED }),
    job({ id: "gate", source: "linear", state: JobState.WAITING }),
    job({ id: "review", source: "linear", state: JobState.PR_READY, pullRequest: { number: 3 } }),
    job({ id: "merged", source: "api", state: JobState.DONE }),
    job({ id: "bad", source: "api", state: JobState.FAILED }),
    job({ id: "stop", source: "web", state: JobState.CANCELLED }),
  ];
  const pick = quick => filterJobs(jobs, { quick }).map(job => job.id);
  expect(pick("running")).toStrictEqual(["run"]);
  expect(pick("done")).toStrictEqual(["review", "merged"]);
  expect(pick("failed")).toStrictEqual(["bad"]);
  expect(pick("needs_person")).toStrictEqual(["gate", "review"]);
  expect(pick("cancelled")).toStrictEqual(["stop"]);
  expect(filterJobs(jobs, { source: "linear", quick: "done" }).map(job => job.id)).toStrictEqual(["review"]);
  expect(quickCounts(jobs)).toStrictEqual({ running: 1, done: 2, failed: 1, needs_person: 2, cancelled: 1 });
  expect(quickCounts(jobs, "linear")).toStrictEqual({ running: 1, done: 1, failed: 0, needs_person: 2, cancelled: 0 });
});

test("a job's pull request chip has its number, state and link", async () => {
  const { prChip, job, PullRequestState } = await load();
  expect(prChip(job({ pullRequest: { number: 4, state: PullRequestState.MERGED, url: "https://github.com/owner/repo/pull/4" } }))).toStrictEqual({ number: 4, state: "merged", label: "Merged", href: "https://github.com/owner/repo/pull/4" });
  expect(prChip(job({ pullRequest: { number: 4, url: "https://github.com/owner/repo/pull/4" } }))).toStrictEqual({ number: 4, state: "", label: "", href: "https://github.com/owner/repo/pull/4" });
  expect(prChip(job())).toBe(null);
});

test("a job's original is named by the site it is on", async () => {
  const { sourceLinkText } = await load();
  expect(sourceLinkText("https://linear.app/team/issue/ENG-1/fix")).toBe("Open in Linear");
  expect(sourceLinkText("https://github.com/owner/repo/issues/7")).toBe("Open in GitHub");
  expect(sourceLinkText("https://acme.atlassian.net/browse/OPS-1")).toBe("Open in Jira");
  expect(sourceLinkText("https://tracker.example.com/1")).toBe("Open in tracker.example.com");
  expect(sourceLinkText("not a link")).toBe("Open the original");
});

test("boardOf caps Done to the 20 most recent finished jobs while keeping Queued and Running uncapped", async () => {
  const { boardOf, boardDoneLimit, job, JobState } = await load();
  const at = minutes => new Date(Date.UTC(2026, 10, 19, 12, minutes)).toISOString();
  const jobs = [];
  for (let i = 0; i < 24; i++) jobs.push(job({ id: `q_${i}`, state: JobState.QUEUED, createdAt: at(i), updatedAt: at(i) }));
  for (let i = 0; i < 22; i++) jobs.push(job({ id: `r_${i}`, state: JobState.RUNNING, createdAt: at(i), updatedAt: at(i) }));
  for (let i = 0; i < 30; i++) jobs.push(job({ id: `d_${i}`, state: i % 2 === 0 ? JobState.DONE : JobState.FAILED, createdAt: at(i), updatedAt: at(i) }));
  const board = boardOf(jobs);
  expect(boardDoneLimit).toBe(20);
  expect(board.queued.length, "Queued stays uncapped").toBe(24);
  expect(board.running.length, "Running stays uncapped").toBe(22);
  expect(board.done.length, "Done is capped to 20 cards").toBe(20);
  expect(board.doneTotal, "doneTotal keeps the full finished count").toBe(30);
  expect(board.done[0].job.id, "most recently updated finished job is first").toBe("d_29");
  expect(board.done[19].job.id, "20th most recently updated finished job is last").toBe("d_10");
});

test("listJobsRequest builds board and paginated list requests with filters", async () => {
  const { listJobsRequest, listPageSize, JobListView, JobState } = await load();
  expect(listJobsRequest({ view: "board" })).toStrictEqual({ source: "", states: [], view: JobListView.BOARD, doneLimit: 20 });
  expect(listJobsRequest({ view: "board", source: "linear", quick: "failed" })).toStrictEqual({ source: "linear", states: [JobState.FAILED], view: JobListView.BOARD, doneLimit: 20 });
  expect(listJobsRequest({ view: "list", page: 0 })).toStrictEqual({ source: "", states: [], view: JobListView.LIST, limit: listPageSize, offset: 0 });
  expect(listJobsRequest({ view: "list", page: 4, pageSize: 50 })).toStrictEqual({ source: "", states: [], view: JobListView.LIST, limit: 50, offset: 200 });
  expect(listJobsRequest({ view: "list", page: 1, pageSize: 25, source: "api", quick: "done" })).toStrictEqual({ source: "api", states: [JobState.DONE, JobState.PR_READY], view: JobListView.LIST, limit: 25, offset: 25 });
  expect(listJobsRequest({ view: "list", page: 0, quick: "needs_person" }).states).toStrictEqual([JobState.PR_READY, JobState.WAITING]);
  expect(listJobsRequest({ view: "list", page: 0, quick: "running" }).states).toStrictEqual([JobState.RUNNING]);
});

test("paginationOf computes page bounds and navigation flags beyond 200 jobs", async () => {
  const { paginationOf, orderSources } = await load();
  expect(paginationOf({ total: 230, offset: 0, count: 50, pageSize: 50 })).toStrictEqual({ page: 1, totalPages: 5, start: 1, end: 50, total: 230, hasPrev: false, hasNext: true });
  expect(paginationOf({ total: 230, offset: 200, count: 30, pageSize: 50 })).toStrictEqual({ page: 5, totalPages: 5, start: 201, end: 230, total: 230, hasPrev: true, hasNext: false });
  expect(paginationOf({ total: 0, offset: 0, count: 0, pageSize: 50 })).toStrictEqual({ page: 1, totalPages: 1, start: 0, end: 0, total: 0, hasPrev: false, hasNext: false });
  expect(orderSources(["linear", "web", "", "api", "linear"])).toStrictEqual(["web", "api", "linear"]);
});

test("merge gate helpers name risk levels, decisions, and absent verdicts", async () => {
  const { mergeGate, mergeGateDecision, mergeGateRisk, job, MergeDecision, MergeRisk } = await load();
  expect(mergeGateRisk(job({ mergeGate: { risk: MergeRisk.LOW } }))).toStrictEqual({ level: "low", label: "Low" });
  expect(mergeGateRisk(job({ mergeGate: { risk: MergeRisk.MEDIUM } }))).toStrictEqual({ level: "medium", label: "Medium" });
  expect(mergeGateRisk(job({ mergeGate: { risk: MergeRisk.HIGH } }))).toStrictEqual({ level: "high", label: "High" });
  expect(mergeGateRisk(job({ mergeGate: { risk: MergeRisk.UNSPECIFIED } }))).toBe(null);
  expect(mergeGateRisk(job())).toBe(null);

  expect(mergeGateDecision(job({ mergeGate: { decision: MergeDecision.APPROVE } }))).toStrictEqual({ value: "approve", label: "Approved" });
  expect(mergeGateDecision(job({ mergeGate: { decision: MergeDecision.HUMAN_REVIEW } }))).toStrictEqual({ value: "human_review", label: "Human review" });
  expect(mergeGateDecision(job({ mergeGate: { decision: MergeDecision.UNSPECIFIED } }))).toBe(null);
  expect(mergeGateDecision(job())).toBe(null);

  expect(mergeGate(job({ mergeGate: { decision: MergeDecision.HUMAN_REVIEW, risk: MergeRisk.HIGH, reason: "  Touches auth middleware. " } }))).toStrictEqual({
    decision: { value: "human_review", label: "Human review" },
    risk: { level: "high", label: "High" },
    reason: "Touches auth middleware.",
  });
  expect(mergeGate(job({ mergeGate: { risk: MergeRisk.MEDIUM } }))).toStrictEqual({ decision: null, risk: { level: "medium", label: "Medium" }, reason: "" });
  expect(mergeGate(job({ mergeGate: { reason: "Held by policy." } }))).toStrictEqual({ decision: null, risk: null, reason: "Held by policy." });
  expect(mergeGate(job())).toBe(null);
  expect(mergeGate(job({ mergeGate: { reason: "  " } }))).toBe(null);
});
