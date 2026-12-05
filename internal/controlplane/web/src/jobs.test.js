import assert from "node:assert/strict";
import test from "node:test";
import { testVite } from "./test-vite.js";
import { contract } from "./test-fixtures.js";

async function load() {
  const server = await testVite();
  const [jobs, api] = await Promise.all([server.ssrLoadModule("/src/jobs.ts"), contract()]);
  return { ...jobs, ...api };
}

test("job states read as the UI's job states, keeping waiting and pr_ready distinct from done", async () => {
  const { jobState, stateLabels, isFinished, job, JobState } = await load();
  assert.equal(jobState(job({ state: JobState.QUEUED })), "queued");
  assert.equal(jobState(job({ state: JobState.RUNNING })), "running");
  assert.equal(jobState(job({ state: JobState.WAITING })), "waiting");
  assert.equal(jobState(job({ state: JobState.PR_READY, pullRequest: { number: 4 } })), "needs_you");
  assert.equal(jobState(job({ state: JobState.PR_READY, pullRequest: { number: 4, waitsForChecks: true } })), "waiting_for_ci");
  assert.equal(jobState(job({ state: JobState.DONE })), "done");
  assert.equal(jobState(job({ state: JobState.CANCELLED })), "cancelled");
  assert.equal(jobState(job({ state: JobState.FAILED })), "failed");
  assert.equal(jobState(job({ state: JobState.UNSPECIFIED })), "failed");
  assert.equal(stateLabels.waiting, "Waiting");
  assert.equal(stateLabels.waiting_for_ci, "Waiting for CI");
  assert.equal(stateLabels.needs_you, "Needs you");
  assert.equal(isFinished("waiting"), false);
  assert.equal(isFinished("waiting_for_ci"), false);
  assert.equal(isFinished("needs_you"), true);
  assert.equal(isFinished("queued"), false);
  assert.equal(isFinished("running"), false);
});

test("a job another job started reads its state the same way", async () => {
  const { childState, child, JobState } = await load();
  assert.equal(childState(child({ state: JobState.PR_READY })), "needs_you");
  assert.equal(childState(child({ state: JobState.PR_READY, waitsForChecks: true })), "waiting_for_ci");
  assert.equal(childState(child({ state: JobState.RUNNING })), "running");
});

test("jobs list newest first", async () => {
  const { newestFirst, job } = await load();
  const jobs = [job({ id: "a", createdAt: "2026-11-17T10:00:00Z" }), job({ id: "b", createdAt: "2026-11-17T12:00:00Z" })];
  assert.deepEqual(newestFirst(jobs).map(job => job.id), ["b", "a"]);
});

test("helpers", async () => {
  const { prLink, formatDuration, job } = await load();
  assert.equal(prLink(job({ pullRequest: { number: 4, url: "https://github.com/owner/repo/pull/4" } })), "https://github.com/owner/repo/pull/4");
  assert.equal(prLink(job({ pullRequest: { number: 4, url: "https://codeberg.org/o/n/pulls/4" } })), "https://codeberg.org/o/n/pulls/4");
  assert.equal(prLink(job({ pullRequest: { number: 4 } })), "");
  assert.equal(prLink(job()), "");
  assert.equal(formatDuration(5088), "5s");
  assert.equal(formatDuration(125000), "2m 5s");
  assert.equal(formatDuration(undefined), "");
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
  assert.deepEqual(board.queued.map(entry => entry.job.id), ["q_old", "q_new"], "the next to run is on top");
  assert.deepEqual(board.running.map(entry => [entry.job.id, entry.state]), [["ci", "waiting_for_ci"], ["r", "running"]]);
  assert.deepEqual(board.needs_you.map(entry => [entry.job.id, entry.state]), [["held", "needs_you"], ["gate", "waiting"], ["review", "needs_you"]]);
  assert.deepEqual(board.done.map(entry => [entry.job.id, entry.state]), [["bad", "failed"], ["ok", "done"], ["stop", "cancelled"]]);
});

test("each running job carries the step it is on and its last action", async () => {
  const { runningJobs } = await load();
  const job = { jobId: "t_1", step: "work", action: "Run go test ./..." };
  const found = runningJobs([{ jobs: [job] }, { jobs: [{ jobId: "t_2" }] }, { jobs: [] }]);
  assert.equal(found.get("t_1"), job);
  assert.deepEqual([...found.keys()], ["t_1", "t_2"]);
});

test("a job's pull request says whether it is open, merged or closed", async () => {
  const { prState, prSummary, job, PullRequestState } = await load();
  const pr = state => job({ pullRequest: { number: 4, state } });
  assert.equal(prState(pr(PullRequestState.OPEN)), "Open");
  assert.equal(prState(pr(PullRequestState.MERGED)), "Merged");
  assert.equal(prState(pr(PullRequestState.CLOSED)), "Closed");
  assert.equal(prState(pr(PullRequestState.UNSPECIFIED)), "");
  assert.equal(prState(job()), "");
  assert.equal(prSummary(pr(PullRequestState.MERGED)), "#4 · Merged");
  assert.equal(prSummary(pr(PullRequestState.UNSPECIFIED)), "#4");
  assert.equal(prSummary(job()), "");
});

test("a job that ended without a pull request has none, not none yet", async () => {
  const { noPullRequest } = await load();
  assert.equal(noPullRequest("queued"), "None yet");
  assert.equal(noPullRequest("running"), "None yet");
  assert.equal(noPullRequest("waiting"), "None yet");
  assert.equal(noPullRequest("needs_you"), "None");
  assert.equal(noPullRequest("done"), "None");
  assert.equal(noPullRequest("failed"), "None");
  assert.equal(noPullRequest("cancelled"), "None");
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
  assert.equal(failureReason(history), "Pipeline \"gone\" is not in the factory.");
  assert.equal(failureReason([historyEntry({ kind: HistoryKind.REQUEST, body: "Fix it" })]), "");
  assert.equal(failureReason(), "");
});

test("links in text are split out so they can be clicked", async () => {
  const { linkParts } = await load();
  assert.deepEqual(linkParts("Merged: https://github.com/owner/repo/pull/642"), [{ text: "Merged: " }, { href: "https://github.com/owner/repo/pull/642" }]);
  assert.deepEqual(linkParts("See https://example.com/a. Then http://example.com/b, and done"), [
    { text: "See " }, { href: "https://example.com/a" }, { text: ". Then " }, { href: "http://example.com/b" }, { text: ", and done" },
  ]);
  assert.deepEqual(linkParts("(https://example.com/x)"), [{ text: "(" }, { href: "https://example.com/x" }, { text: ")" }]);
  assert.deepEqual(linkParts("no links here, javascript:alert(1)"), [{ text: "no links here, javascript:alert(1)" }]);
  assert.deepEqual(linkParts(""), []);
});

test("a job's source has a label, and a link only when it is a web link", async () => {
  const { sourceLabel, sourceLink, job } = await load();
  assert.equal(sourceLabel("linear"), "Linear");
  assert.equal(sourceLabel("api"), "API");
  assert.equal(sourceLabel("web"), "Web");
  assert.equal(sourceLabel("schedule"), "Schedule");
  assert.equal(sourceLabel("trigger"), "Trigger");
  assert.equal(sourceLabel("asana"), "Asana", "a tracker added later shows its name");
  assert.equal(sourceLabel(""), "Unknown");
  assert.equal(sourceLink(job({ source: "linear", sourceUrl: "https://linear.app/x/issue/ENG-1" })), "https://linear.app/x/issue/ENG-1");
  assert.equal(sourceLink(job({ source: "api" })), "");
  assert.equal(sourceLink(job({ source: "linear", sourceUrl: "javascript:alert(1)" })), "");
});

test("the source filter offers the sources the jobs came from, in a fixed order", async () => {
  const { sourcesOf, job } = await load();
  assert.deepEqual(sourcesOf(["linear", "api", "zendesk", "web", "linear", ""].map(source => job({ source }))), ["web", "api", "linear", "zendesk"]);
});

test("filtering by source shows only that source's jobs", async () => {
  const { filterJobs, job, JobState } = await load();
  const jobs = [
    job({ id: "a", source: "linear", state: JobState.RUNNING }),
    job({ id: "b", source: "api", state: JobState.DONE }),
    job({ id: "c", source: "linear", state: JobState.FAILED }),
  ];
  assert.deepEqual(filterJobs(jobs, { source: "linear" }).map(job => job.id), ["a", "c"]);
  assert.deepEqual(filterJobs(jobs, {}).map(job => job.id), ["a", "b", "c"]);
  assert.deepEqual(filterJobs(jobs, { source: "jira" }), []);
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
  assert.deepEqual(pick("running"), ["run"]);
  assert.deepEqual(pick("done"), ["review", "merged"]);
  assert.deepEqual(pick("failed"), ["bad"]);
  assert.deepEqual(pick("needs_person"), ["gate", "review"]);
  assert.deepEqual(pick("cancelled"), ["stop"]);
  assert.deepEqual(filterJobs(jobs, { source: "linear", quick: "done" }).map(job => job.id), ["review"]);
  assert.deepEqual(quickCounts(jobs), { running: 1, done: 2, failed: 1, needs_person: 2, cancelled: 1 });
  assert.deepEqual(quickCounts(jobs, "linear"), { running: 1, done: 1, failed: 0, needs_person: 2, cancelled: 0 });
});

test("a job's pull request chip has its number, state and link", async () => {
  const { prChip, job, PullRequestState } = await load();
  assert.deepEqual(prChip(job({ pullRequest: { number: 4, state: PullRequestState.MERGED, url: "https://github.com/owner/repo/pull/4" } })), { number: 4, state: "merged", label: "Merged", href: "https://github.com/owner/repo/pull/4" });
  assert.deepEqual(prChip(job({ pullRequest: { number: 4, url: "https://github.com/owner/repo/pull/4" } })), { number: 4, state: "", label: "", href: "https://github.com/owner/repo/pull/4" });
  assert.equal(prChip(job()), null);
});

test("a job's original is named by the site it is on", async () => {
  const { sourceLinkText } = await load();
  assert.equal(sourceLinkText("https://linear.app/team/issue/ENG-1/fix"), "Open in Linear");
  assert.equal(sourceLinkText("https://github.com/owner/repo/issues/7"), "Open in GitHub");
  assert.equal(sourceLinkText("https://acme.atlassian.net/browse/OPS-1"), "Open in Jira");
  assert.equal(sourceLinkText("https://tracker.example.com/1"), "Open in tracker.example.com");
  assert.equal(sourceLinkText("not a link"), "Open the original");
});

test("boardOf caps Done to the 20 most recent finished jobs while keeping Queued and Running uncapped", async () => {
  const { boardOf, boardDoneLimit, job, JobState } = await load();
  const at = minutes => new Date(Date.UTC(2026, 10, 19, 12, minutes)).toISOString();
  const jobs = [];
  for (let i = 0; i < 24; i++) jobs.push(job({ id: `q_${i}`, state: JobState.QUEUED, createdAt: at(i), updatedAt: at(i) }));
  for (let i = 0; i < 22; i++) jobs.push(job({ id: `r_${i}`, state: JobState.RUNNING, createdAt: at(i), updatedAt: at(i) }));
  for (let i = 0; i < 30; i++) jobs.push(job({ id: `d_${i}`, state: i % 2 === 0 ? JobState.DONE : JobState.FAILED, createdAt: at(i), updatedAt: at(i) }));
  const board = boardOf(jobs);
  assert.equal(boardDoneLimit, 20);
  assert.equal(board.queued.length, 24, "Queued stays uncapped");
  assert.equal(board.running.length, 22, "Running stays uncapped");
  assert.equal(board.done.length, 20, "Done is capped to 20 cards");
  assert.equal(board.doneTotal, 30, "doneTotal keeps the full finished count");
  assert.equal(board.done[0].job.id, "d_29", "most recently updated finished job is first");
  assert.equal(board.done[19].job.id, "d_10", "20th most recently updated finished job is last");
});

test("listJobsRequest builds board and paginated list requests with filters", async () => {
  const { listJobsRequest, listPageSize, JobListView, JobState } = await load();
  assert.deepEqual(listJobsRequest({ view: "board" }), { source: "", states: [], view: JobListView.BOARD, doneLimit: 20 });
  assert.deepEqual(listJobsRequest({ view: "board", source: "linear", quick: "failed" }), { source: "linear", states: [JobState.FAILED], view: JobListView.BOARD, doneLimit: 20 });
  assert.deepEqual(listJobsRequest({ view: "list", page: 0 }), { source: "", states: [], view: JobListView.LIST, limit: listPageSize, offset: 0 });
  assert.deepEqual(listJobsRequest({ view: "list", page: 4, pageSize: 50 }), { source: "", states: [], view: JobListView.LIST, limit: 50, offset: 200 });
  assert.deepEqual(listJobsRequest({ view: "list", page: 1, pageSize: 25, source: "api", quick: "done" }), { source: "api", states: [JobState.DONE, JobState.PR_READY], view: JobListView.LIST, limit: 25, offset: 25 });
  assert.deepEqual(listJobsRequest({ view: "list", page: 0, quick: "needs_person" }).states, [JobState.PR_READY, JobState.WAITING]);
  assert.deepEqual(listJobsRequest({ view: "list", page: 0, quick: "running" }).states, [JobState.RUNNING]);
});

test("paginationOf computes page bounds and navigation flags beyond 200 jobs", async () => {
  const { paginationOf, orderSources } = await load();
  assert.deepEqual(paginationOf({ total: 230, offset: 0, count: 50, pageSize: 50 }), { page: 1, totalPages: 5, start: 1, end: 50, total: 230, hasPrev: false, hasNext: true });
  assert.deepEqual(paginationOf({ total: 230, offset: 200, count: 30, pageSize: 50 }), { page: 5, totalPages: 5, start: 201, end: 230, total: 230, hasPrev: true, hasNext: false });
  assert.deepEqual(paginationOf({ total: 0, offset: 0, count: 0, pageSize: 50 }), { page: 1, totalPages: 1, start: 0, end: 0, total: 0, hasPrev: false, hasNext: false });
  assert.deepEqual(orderSources(["linear", "web", "", "api", "linear"]), ["web", "api", "linear"]);
});

test("merge gate helpers name risk levels, decisions, and absent verdicts", async () => {
  const { mergeGate, mergeGateDecision, mergeGateRisk, job, MergeDecision, MergeRisk } = await load();
  assert.deepEqual(mergeGateRisk(job({ mergeGate: { risk: MergeRisk.LOW } })), { level: "low", label: "Low" });
  assert.deepEqual(mergeGateRisk(job({ mergeGate: { risk: MergeRisk.MEDIUM } })), { level: "medium", label: "Medium" });
  assert.deepEqual(mergeGateRisk(job({ mergeGate: { risk: MergeRisk.HIGH } })), { level: "high", label: "High" });
  assert.equal(mergeGateRisk(job({ mergeGate: { risk: MergeRisk.UNSPECIFIED } })), null);
  assert.equal(mergeGateRisk(job()), null);

  assert.deepEqual(mergeGateDecision(job({ mergeGate: { decision: MergeDecision.APPROVE } })), { value: "approve", label: "Approved" });
  assert.deepEqual(mergeGateDecision(job({ mergeGate: { decision: MergeDecision.HUMAN_REVIEW } })), { value: "human_review", label: "Human review" });
  assert.equal(mergeGateDecision(job({ mergeGate: { decision: MergeDecision.UNSPECIFIED } })), null);
  assert.equal(mergeGateDecision(job()), null);

  assert.deepEqual(mergeGate(job({ mergeGate: { decision: MergeDecision.HUMAN_REVIEW, risk: MergeRisk.HIGH, reason: "  Touches auth middleware. " } })), {
    decision: { value: "human_review", label: "Human review" },
    risk: { level: "high", label: "High" },
    reason: "Touches auth middleware.",
  });
  assert.deepEqual(mergeGate(job({ mergeGate: { risk: MergeRisk.MEDIUM } })), { decision: null, risk: { level: "medium", label: "Medium" }, reason: "" });
  assert.deepEqual(mergeGate(job({ mergeGate: { reason: "Held by policy." } })), { decision: null, risk: null, reason: "Held by policy." });
  assert.equal(mergeGate(job()), null);
  assert.equal(mergeGate(job({ mergeGate: { reason: "  " } })), null);
});
